package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"tinycloud/backend/internal/projectconfig"
)

const CommitConfigMessage = "Add tinycloud.json for TinyCloud"

func (s *Service) resolveSourceRepo(
	ctx context.Context,
	userID string,
	installationID int64,
	repoFullName string,
	branch string,
) (App, repoPayload, string, string, string, error) {
	owner, repoName, ok := splitRepo(repoFullName)
	if !ok {
		return App{}, repoPayload{}, "", "", "", fmt.Errorf("invalid repository")
	}
	branch = strings.TrimSpace(branch)
	if branch == "" || len(branch) > 255 {
		return App{}, repoPayload{}, "", "", "", fmt.Errorf("invalid branch")
	}
	owned, err := s.store.UserOwnsInstallation(ctx, userID, installationID)
	if err != nil {
		return App{}, repoPayload{}, "", "", "", err
	}
	if !owned {
		return App{}, repoPayload{}, "", "", "", ErrNotFound
	}
	inst, err := s.store.GetInstallation(ctx, installationID)
	if err != nil {
		return App{}, repoPayload{}, "", "", "", err
	}
	if !inst.Available() {
		return App{}, repoPayload{}, "", "", "", ErrInstallationUnavailable
	}
	app, err := s.app(ctx)
	if err != nil {
		return App{}, repoPayload{}, "", "", "", err
	}
	meta, err := s.getRepo(ctx, app, installationID, owner, repoName)
	if err != nil {
		return App{}, repoPayload{}, "", "", "", err
	}
	if meta.ID == 0 || meta.FullName == "" {
		return App{}, repoPayload{}, "", "", "", ErrNotFound
	}
	return app, meta, owner, repoName, branch, nil
}

func (s *Service) loadCompose(
	ctx context.Context,
	app App,
	installationID int64,
	owner, repoName, branch string,
) (*projectconfig.Document, []string, error) {
	zones, err := s.store.ListZoneNames(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, candidate := range projectconfig.ComposeCandidates {
		file, err := s.getRepoFile(ctx, app, installationID, owner, repoName, candidate, branch, projectconfig.MaxComposeBytes)
		if err != nil {
			return nil, nil, err
		}
		if !file.Found || !file.IsFile {
			continue
		}
		if file.TooLarge {
			return nil, nil, fmt.Errorf("%w: %s is larger than 256 KiB", ErrComposeInvalid, candidate)
		}
		doc, err := projectconfig.Parse(candidate, file.Raw)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %s: %v", ErrComposeInvalid, candidate, err)
		}
		return doc, zones, nil
	}
	return nil, nil, ErrComposeMissing
}

// ComposePreview downloads and statically analyzes the Compose file for a
// selected repository branch and returns suggested TinyCloud policies.
func (s *Service) ComposePreview(
	ctx context.Context,
	userID string,
	installationID int64,
	repoFullName string,
	branch string,
) (projectconfig.Preview, error) {
	app, meta, owner, repoName, branch, err := s.resolveSourceRepo(ctx, userID, installationID, repoFullName, branch)
	if err != nil {
		return projectconfig.Preview{}, err
	}
	doc, zones, err := s.loadCompose(ctx, app, installationID, owner, repoName, branch)
	if err != nil {
		return projectconfig.Preview{}, err
	}
	repo := meta.FullName
	if repo == "" {
		repo = strings.TrimSpace(repoFullName)
	}
	return projectconfig.BuildPreview(doc, repo, branch, zones), nil
}

// ValidateProjectConfig validates tinycloud.json against the deployer schema,
// the detected Compose file and the linked Cloudflare zones.
func (s *Service) ValidateProjectConfig(
	ctx context.Context,
	userID string,
	installationID int64,
	repoFullName string,
	branch string,
	rawConfig json.RawMessage,
) (projectconfig.ValidationResult, error) {
	app, _, owner, repoName, branch, err := s.resolveSourceRepo(ctx, userID, installationID, repoFullName, branch)
	if err != nil {
		return projectconfig.ValidationResult{}, err
	}
	doc, zones, err := s.loadCompose(ctx, app, installationID, owner, repoName, branch)
	if err != nil {
		return projectconfig.ValidationResult{}, err
	}
	return projectconfig.ValidateConfig([]byte(rawConfig), doc, zones), nil
}

// CommitProjectConfig creates tinycloud.json on the selected branch without
// overwriting an existing file, updates the repository cache and links the
// project to the repository.
func (s *Service) CommitProjectConfig(
	ctx context.Context,
	projectID, userID string,
	installationID int64,
	repoFullName string,
	branch string,
	rawConfig json.RawMessage,
) (ConfigCommitResult, error) {
	app, meta, owner, repoName, branch, err := s.resolveSourceRepo(ctx, userID, installationID, repoFullName, branch)
	if err != nil {
		return ConfigCommitResult{}, err
	}
	if !canWriteContents(app) {
		return ConfigCommitResult{}, ErrContentsWriteRequired
	}
	doc, zones, err := s.loadCompose(ctx, app, installationID, owner, repoName, branch)
	if err != nil {
		return ConfigCommitResult{}, err
	}
	validation := projectconfig.ValidateConfig([]byte(rawConfig), doc, zones)
	if !validation.Valid {
		return ConfigCommitResult{}, &ConfigValidationError{Result: validation}
	}

	duplicate, err := s.store.SourceExistsForRepoBranch(ctx, meta.ID, branch, projectID)
	if err != nil {
		return ConfigCommitResult{}, err
	}
	if duplicate {
		return ConfigCommitResult{}, ErrConflict
	}
	existing, err := s.getRepoConfig(ctx, app, installationID, owner, repoName, branch)
	if err != nil {
		return ConfigCommitResult{}, err
	}
	if existing.Found {
		return ConfigCommitResult{}, ErrConfigExists
	}

	fileBytes := formatCommittedConfig([]byte(rawConfig))
	created, err := s.createRepoFile(
		ctx, app, installationID, owner, repoName,
		"tinycloud.json", branch, fileBytes, CommitConfigMessage,
	)
	if err != nil {
		return ConfigCommitResult{}, s.mapCommitError(ctx, app, installationID, owner, repoName, branch, err)
	}

	contentSHA := created.ContentSHA
	if contentSHA == "" {
		sum := sha256.Sum256(fileBytes)
		contentSHA = hex.EncodeToString(sum[:])
	}
	cache := RepoCache{
		InstallationID: installationID,
		RepoID:         meta.ID,
		FullName:       meta.FullName,
		DefaultBranch:  meta.DefaultBranch,
		Private:        meta.Private,
		HasJSON:        true,
		Config:         append(json.RawMessage(nil), fileBytes...),
		ConfigSHA:      contentSHA,
		CheckedAt:      time.Now(),
	}
	if cache.FullName == "" {
		cache.FullName = strings.TrimSpace(repoFullName)
	}
	if cache.DefaultBranch == "" {
		cache.DefaultBranch = branch
	}
	if err := s.store.UpsertRepoCache(ctx, cache); err != nil && s.logger != nil {
		s.logger.Warn("update repository cache after config commit failed", "error", err, "repo", cache.FullName)
	}

	sourceRepo := meta.FullName
	if sourceRepo == "" {
		sourceRepo = strings.TrimSpace(repoFullName)
	}
	source, err := s.LinkProject(ctx, projectID, userID, installationID, sourceRepo, branch)
	if err != nil {
		return ConfigCommitResult{}, err
	}
	return ConfigCommitResult{Source: source, CommitSHA: created.CommitSHA}, nil
}

func formatCommittedConfig(raw []byte) []byte {
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, raw, "", "  "); err != nil {
		return append([]byte(nil), raw...)
	}
	formatted.WriteByte('\n')
	if formatted.Len() > projectconfig.MaxConfigBytes {
		return append([]byte(nil), raw...)
	}
	return formatted.Bytes()
}

func (s *Service) mapCommitError(
	ctx context.Context,
	app App,
	installationID int64,
	owner, repoName, branch string,
	err error,
) error {
	var apiErr *apiError
	if !errors.As(err, &apiErr) {
		return &CommitRejectedError{Message: err.Error()}
	}
	message := strings.TrimSpace(apiErr.Message)
	lower := strings.ToLower(message)
	switch {
	case apiErr.Status == 429 || (apiErr.Status == 403 && strings.Contains(lower, "rate limit")):
		return ErrRateLimited
	case apiErr.Status == 403 && strings.Contains(lower, "resource not accessible"):
		return ErrContentsWriteRequired
	case apiErr.Status == 422 || apiErr.Status == 409:
		if existing, checkErr := s.getRepoConfig(ctx, app, installationID, owner, repoName, branch); checkErr == nil && existing.Found {
			return ErrConfigExists
		}
		if strings.Contains(lower, "sha") && strings.Contains(lower, "supplied") {
			return ErrConfigExists
		}
		return &CommitRejectedError{Message: message}
	case apiErr.Status == 404:
		return &CommitRejectedError{Message: "branch or repository not found: " + message}
	default:
		if message == "" {
			message = fmt.Sprintf("GitHub API returned status %d", apiErr.Status)
		}
		return &CommitRejectedError{Message: message}
	}
}
