package deploy

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Source struct {
	RepoFullName string `json:"repo_full_name"`
	Branch       string `json:"branch"`
	SHA          string `json:"sha"`
	Token        string `json:"token"`
	CloneURL     string `json:"clone_url"`
	APIBaseURL   string `json:"api_base_url"`
	Installation int64  `json:"installation_id"`
}

type GitClient struct {
	Runner  CommandRunner
	BaseDir string
	HTTP    *http.Client
}

func (g *GitClient) Checkout(ctx context.Context, source Source, workDir string) (func(), error) {
	if g.Runner == nil {
		g.Runner = ExecRunner{Env: append(os.Environ(), "GIT_TERMINAL_PROMPT=0")}
	}
	if g.HTTP == nil {
		g.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if workDir == "" {
		var err error
		workDir, err = os.MkdirTemp(g.BaseDir, "tinycloud-deploy-*")
		if err != nil {
			return nil, err
		}
	} else if err := os.MkdirAll(workDir, 0o700); err != nil {
		return nil, err
	}
	cleanup := func() { _ = os.RemoveAll(workDir) }

	if err := g.verifyReachable(ctx, source); err != nil {
		cleanup()
		return nil, err
	}

	if _, err := g.Runner.Run(ctx, workDir, "git", "init", "-q"); err != nil {
		cleanup()
		return nil, err
	}
	cloneURL := source.CloneURL
	if cloneURL == "" && source.RepoFullName != "" {
		cloneURL = "https://github.com/" + source.RepoFullName + ".git"
	}
	if cloneURL == "" {
		cleanup()
		return nil, fmt.Errorf("repository clone URL is missing")
	}
	if _, err := g.Runner.Run(ctx, workDir, "git", "remote", "add", "origin", cloneURL); err != nil {
		cleanup()
		return nil, err
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + source.Token))
	auth := []string{"-c", "http.extraHeader=Authorization: Basic " + basic}
	fetchBranch := append(append([]string{}, auth...),
		"fetch", "--depth=1", "origin", "refs/heads/"+source.Branch)
	if _, err := g.Runner.Run(ctx, workDir, "git", fetchBranch...); err != nil {
		cleanup()
		return nil, err
	}
	fetchSHA := append(append([]string{}, auth...), "fetch", "--depth=1", "origin", source.SHA)
	if _, err := g.Runner.Run(ctx, workDir, "git", fetchSHA...); err != nil {
		cleanup()
		return nil, fmt.Errorf("commit %s is not fetchable: %w", source.SHA, err)
	}
	if _, err := g.Runner.Run(ctx, workDir, "git", "cat-file", "-e", source.SHA+"^{commit}"); err != nil {
		cleanup()
		return nil, fmt.Errorf("commit %s does not exist", source.SHA)
	}
	archive, err := g.Runner.Run(ctx, workDir, "git", "archive", "--format=tar", source.SHA)
	if err != nil {
		cleanup()
		return nil, err
	}
	if err := extractArchive(archive, workDir); err != nil {
		cleanup()
		return nil, err
	}
	if err := rejectExternalSymlinks(workDir); err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}

func (g *GitClient) verifyReachable(ctx context.Context, source Source) error {
	if source.Token == "" || source.SHA == "" || source.Branch == "" || source.RepoFullName == "" {
		return fmt.Errorf("deployment source is incomplete")
	}
	base := strings.TrimRight(source.APIBaseURL, "/")
	if base == "" {
		base = "https://api.github.com"
	}
	url := fmt.Sprintf("%s/repos/%s/compare/%s...%s", base, source.RepoFullName, source.SHA, source.Branch)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+source.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "tinycloud-deployer")
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("verify commit reachability: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("commit %s or branch %s was not found", source.SHA, source.Branch)
	}
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("verify commit reachability: github returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return fmt.Errorf("decode commit comparison: %w", err)
	}
	switch payload.Status {
	case "ahead", "identical":
		return nil
	default:
		return fmt.Errorf("commit %s is not reachable from branch %s (comparison: %s)", source.SHA, source.Branch, payload.Status)
	}
}

func extractArchive(data []byte, destination string) error {
	reader := tar.NewReader(bytes.NewReader(data))
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read git archive: %w", err)
		}
		// `git archive` writes the commit id as a PAX global header. It is
		// metadata, not a filesystem entry, and must not be extracted.
		if header.Typeflag == tar.TypeXGlobalHeader || header.Typeflag == tar.TypeXHeader {
			continue
		}
		name := filepath.Clean(filepath.FromSlash(header.Name))
		if name == "." {
			continue
		}
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return fmt.Errorf("git archive contains an unsafe path %q", header.Name)
		}
		target := filepath.Join(destination, name)
		if !isInside(destination, target) {
			return fmt.Errorf("git archive escapes the work directory")
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(header.Mode) & 0o777
			file, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(file, io.LimitReader(reader, 1<<30)); err != nil {
				file.Close()
				return err
			}
			if err := file.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if filepath.IsAbs(header.Linkname) {
				return fmt.Errorf("repository symlink %q points outside the repository", header.Name)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(target), filepath.FromSlash(header.Linkname)))
			if !isInside(destination, resolved) {
				return fmt.Errorf("repository symlink %q points outside the repository", header.Name)
			}
			if err := os.Symlink(header.Linkname, target); err != nil {
				return err
			}
		default:
			return fmt.Errorf("git archive contains unsupported entry %q", header.Name)
		}
	}
}

func rejectExternalSymlinks(root string) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return nil
		}
		link, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if filepath.IsAbs(link) {
			return fmt.Errorf("repository symlink %s is absolute", path)
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			resolved = filepath.Clean(filepath.Join(filepath.Dir(path), link))
		}
		if !isInside(realRoot, resolved) {
			return fmt.Errorf("repository symlink %s points outside the repository", path)
		}
		return nil
	})
}
