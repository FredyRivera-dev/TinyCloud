package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DeploymentSource is the private checkout description handed to a leased
// deployer. The token is short-lived and scoped to the linked installation.
type DeploymentSource struct {
	RepoFullName   string `json:"repo_full_name"`
	Branch         string `json:"branch"`
	SHA            string `json:"sha"`
	Token          string `json:"token"`
	CloneURL       string `json:"clone_url"`
	APIBaseURL     string `json:"api_base_url"`
	InstallationID int64  `json:"installation_id"`
}

func (s *Service) sourceContext(ctx context.Context, projectID string) (*ProjectSource, App, *Installation, error) {
	source, err := s.store.ProjectSource(ctx, projectID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, App{}, nil, ErrSourceMissing
		}
		return nil, App{}, nil, err
	}
	if source.Status != "active" {
		return nil, App{}, nil, fmt.Errorf("%w: %s", ErrSourceInactive, source.Status)
	}
	app, err := s.app(ctx)
	if err != nil {
		return nil, App{}, nil, err
	}
	inst, err := s.store.GetInstallation(ctx, source.InstallationID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, App{}, nil, ErrInstallationUnavailable
		}
		return nil, App{}, nil, err
	}
	if !inst.Available() {
		return nil, App{}, nil, ErrInstallationUnavailable
	}
	return &source, app, &inst, nil
}

// BranchCommit is the commit currently at the top of the linked branch.
type BranchCommit struct {
	SHA     string
	Message string
}

// BranchHead returns the current commit at the linked branch. Deployment
// creation stores this SHA and message; the deployer re-verifies that the SHA
// is still reachable from the branch before using it.
func (s *Service) BranchHead(ctx context.Context, projectID string) (BranchCommit, error) {
	source, app, _, err := s.sourceContext(ctx, projectID)
	if err != nil {
		return BranchCommit{}, err
	}
	owner, repoName, ok := splitRepo(source.Repo)
	if !ok {
		return BranchCommit{}, ErrNotFound
	}
	token, err := s.installationToken(ctx, app, source.InstallationID)
	if err != nil {
		return BranchCommit{}, err
	}
	var payload struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	_, err = s.apiRequest(ctx, http.MethodGet,
		"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repoName)+"/commits/"+url.PathEscape(source.Branch),
		token, nil, &payload)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			if apiErr.Status == 404 {
				return BranchCommit{}, ErrNotFound
			}
			if apiErr.Status == 403 || apiErr.Status == 429 {
				return BranchCommit{}, ErrRateLimited
			}
		}
		return BranchCommit{}, err
	}
	if payload.SHA == "" {
		return BranchCommit{}, fmt.Errorf("github returned an empty branch head")
	}
	return BranchCommit{SHA: payload.SHA, Message: payload.Commit.Message}, nil
}

// DeploymentSourceFor returns a fresh clone token for a deployment. The SHA
// is the deployment's exact target commit.
func (s *Service) DeploymentSourceFor(ctx context.Context, projectID, sha string) (DeploymentSource, error) {
	source, app, _, err := s.sourceContext(ctx, projectID)
	if err != nil {
		return DeploymentSource{}, err
	}
	if strings.TrimSpace(sha) == "" {
		return DeploymentSource{}, fmt.Errorf("deployment commit is empty")
	}
	token, err := s.installationToken(ctx, app, source.InstallationID)
	if err != nil {
		return DeploymentSource{}, err
	}
	return DeploymentSource{
		RepoFullName:   source.Repo,
		Branch:         source.Branch,
		SHA:            sha,
		Token:          token,
		CloneURL:       s.webBase + "/" + source.Repo + ".git",
		APIBaseURL:     s.apiBase,
		InstallationID: source.InstallationID,
	}, nil
}

// CommitStatus publishes a deployment status to the commit. It is best effort:
// a repository that was unlinked while a deployment was running must not make
// the deployment fail.
func (s *Service) CommitStatus(ctx context.Context, projectID, deploymentID, sha, state, description string) error {
	if sha == "" {
		return nil
	}
	source, app, _, err := s.sourceContext(ctx, projectID)
	if err != nil {
		return err
	}
	owner, repoName, ok := splitRepo(source.Repo)
	if !ok {
		return ErrNotFound
	}
	token, err := s.installationToken(ctx, app, source.InstallationID)
	if err != nil {
		return err
	}
	payload := map[string]string{
		"state":       state,
		"description": truncate(description, 140),
		"context":     "tinycloud/deploy",
	}
	if target := commitStatusTarget(app.PublicURL, projectID, deploymentID); target != "" {
		payload["target_url"] = target
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = s.apiRequest(ctx, http.MethodPost,
		"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repoName)+"/statuses/"+url.PathEscape(sha),
		token, bytes.NewReader(body), nil)
	if err != nil {
		var apiErr *apiError
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func commitStatusTarget(publicURL, projectID, deploymentID string) string {
	if publicURL == "" || deploymentID == "" {
		return ""
	}
	return trimSlash(publicURL) + "/projects/" + url.PathEscape(projectID) + "/deployments/" + url.PathEscape(deploymentID)
}

func (s *Service) CurrentDeploymentSHA(ctx context.Context, projectID string) (string, time.Time, error) {
	var sha string
	var updated time.Time
	err := s.store.db.QueryRow(ctx, `
		SELECT d.commit_sha, d.created_at
		FROM projects p
		JOIN deployments d ON d.id = p.current_deployment_id
		WHERE p.id = $1 AND p.deleted_at IS NULL`, projectID,
	).Scan(&sha, &updated)
	if err != nil {
		return "", time.Time{}, err
	}
	return sha, updated, nil
}

func truncate(value string, size int) string {
	if len(value) <= size {
		return value
	}
	return value[:size-3] + "..."
}
