package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/github"
	"tinycloud/backend/internal/projects"
)

type profileGitHubStatus struct {
	AppConfigured bool                  `json:"app_configured"`
	Connected     bool                  `json:"connected"`
	User          *github.GitHubUser    `json:"user,omitempty"`
	Accounts      []github.UserAccount  `json:"accounts"`
	Installations []github.Installation `json:"installations"`
}

func (s *Server) handleAdminGitHub(w http.ResponseWriter, r *http.Request) {
	overview, err := s.github.AdminOverview(r.Context())
	if err != nil {
		s.logger.Error("github overview failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load GitHub settings")
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleCreateGitHubManifest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DomainID   string `json:"domain_id"`
		OwnerType  string `json:"owner_type"`
		OwnerLogin string `json:"owner_login"`
		AppName    string `json:"app_name"`
		Public     bool   `json:"public"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	domains, err := s.github.DomainOptions(r.Context())
	if err != nil {
		s.logger.Error("list github domains failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load linked domains")
		return
	}
	var selected *github.DomainOption
	for i := range domains {
		if domains[i].ID == req.DomainID {
			selected = &domains[i]
			break
		}
	}
	if selected == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Select a linked domain with a main route")
		return
	}

	manifest, err := s.github.CreateManifest(r.Context(), github.ManifestParams{
		UserID:     s.currentUser(r).ID,
		DomainID:   selected.ID,
		PublicURL:  "https://" + selected.Hostname,
		OwnerType:  req.OwnerType,
		OwnerLogin: req.OwnerLogin,
		AppName:    req.AppName,
		Public:     req.Public,
	})
	if err != nil {
		if errors.Is(err, github.ErrAppExists) {
			writeError(w, http.StatusConflict, "conflict", "A GitHub App is already configured")
			return
		}
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, manifest)
}

func (s *Server) handleSyncGitHub(w http.ResponseWriter, r *http.Request) {
	if _, err := s.github.SyncInstallations(r.Context()); err != nil {
		s.writeGitHubError(w, err)
		return
	}
	overview, err := s.github.AdminOverview(r.Context())
	if err != nil {
		s.logger.Error("github overview failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load GitHub settings")
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleDeleteGitHubApp(w http.ResponseWriter, r *http.Request) {
	if err := s.github.DeleteApp(r.Context()); err != nil {
		s.writeGitHubError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleProfileGitHub(w http.ResponseWriter, r *http.Request) {
	current := s.currentUser(r)
	if current == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return
	}
	status := profileGitHubStatus{
		AppConfigured: s.github.Configured(r.Context()),
		Accounts:      make([]github.UserAccount, 0),
		Installations: make([]github.Installation, 0),
	}
	if !status.AppConfigured {
		writeJSON(w, http.StatusOK, status)
		return
	}
	user, err := s.github.User(r.Context(), current.ID)
	if err == nil {
		status.Connected = true
		status.User = &user
	} else if !errors.Is(err, github.ErrNotFound) {
		s.logger.Error("load github user failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load GitHub account")
		return
	}
	accounts, err := s.github.AccountsForUser(r.Context(), current.ID)
	if err != nil {
		s.logger.Error("load github accounts failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load GitHub accounts")
		return
	}
	installations, err := s.github.ListUserInstallations(r.Context(), current.ID)
	if err != nil {
		s.logger.Error("load github installations failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load GitHub installations")
		return
	}
	status.Accounts = accounts
	status.Installations = installations
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleGitHubConnectURL(w http.ResponseWriter, r *http.Request) {
	current := s.currentUser(r)
	if current == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return
	}
	url, err := s.github.ConnectURL(r.Context(), current.ID)
	if err != nil {
		s.writeGitHubError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": url})
}

func (s *Server) handleGitHubManifestCallback(w http.ResponseWriter, r *http.Request) {
	base := requestBaseURL(r)
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		http.Redirect(w, r, base+"/admin/github?github=manifest_failed", http.StatusFound)
		return
	}
	app, err := s.github.CompleteManifest(r.Context(), code, state)
	if err != nil {
		s.logger.Error("github manifest callback failed", "error", err)
		http.Redirect(w, r, base+"/admin/github?github=manifest_failed", http.StatusFound)
		return
	}
	http.Redirect(w, r, app.PublicURL+"/admin/github?github=created", http.StatusFound)
}

func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	base := requestBaseURL(r)
	q := r.URL.Query()
	if q.Get("error") != "" {
		http.Redirect(w, r, base+"/profile?github=cancelled", http.StatusFound)
		return
	}
	installationID, _ := strconv.ParseInt(q.Get("installation_id"), 10, 64)
	result, err := s.github.CompleteConnect(r.Context(), github.ConnectParams{
		Code:           q.Get("code"),
		State:          q.Get("state"),
		InstallationID: installationID,
		SetupAction:    q.Get("setup_action"),
		Error:          q.Get("error"),
	})
	if err != nil {
		s.logger.Error("github callback failed", "error", err)
		http.Redirect(w, r, base+"/profile?github=error", http.StatusFound)
		return
	}
	target := base + "/profile?github=connected"
	if result.Status == "request-pending" {
		target = base + "/profile?github=request-pending"
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) handleGitHubWebhook(w http.ResponseWriter, r *http.Request) {
	event := strings.TrimSpace(r.Header.Get("X-GitHub-Event"))
	delivery := strings.TrimSpace(r.Header.Get("X-GitHub-Delivery"))
	signature := strings.TrimSpace(r.Header.Get("X-Hub-Signature-256"))
	if event == "" || delivery == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "Missing GitHub webhook headers")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Could not read webhook body")
		return
	}
	result, err := s.github.HandleWebhook(r.Context(), event, delivery, signature, body)
	if err != nil {
		if errors.Is(err, github.ErrInvalidSignature) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid webhook signature")
			return
		}
		if errors.Is(err, github.ErrNoApp) {
			writeError(w, http.StatusServiceUnavailable, "github_not_configured", "GitHub App is not configured")
			return
		}
		s.logger.Error("github webhook failed", "error", err, "event", event, "delivery", delivery)
		writeError(w, http.StatusInternalServerError, "internal", "Could not process webhook")
		return
	}
	if result.Pending {
		// The delivery stays received until the deployment is queued. If the
		// enqueue fails it is removed so GitHub's retry can try again.
		if err := s.enqueuePushDeployment(r, result.DeliveryID, body); err != nil {
			s.logger.Error("enqueue push deployment failed", "error", err, "delivery", result.DeliveryID)
			abandonCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
			if abandonErr := s.github.AbandonDelivery(abandonCtx, result.DeliveryID); abandonErr != nil {
				s.logger.Error("could not release github delivery for retry", "error", abandonErr, "delivery", result.DeliveryID)
			}
			cancel()
			writeError(w, http.StatusInternalServerError, "internal", "Could not process webhook")
			return
		}
		if err := s.github.CompleteDelivery(r.Context(), result.DeliveryID); err != nil {
			// A retry is safe: the delivery id deduplicates the enqueue.
			s.logger.Error("could not mark github delivery processed", "error", err, "delivery", result.DeliveryID)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// enqueuePushDeployment turns a verified push into a queued deployment. The
// deployer still fetches and re-validates the exact commit.
type pushHeadCommit struct {
	Message  string   `json:"message"`
	Added    []string `json:"added"`
	Modified []string `json:"modified"`
	Removed  []string `json:"removed"`
}

// isGeneratedConfigCommit reports whether a push only added the tinycloud.json
// created by the UI config generator. Linking that file must not queue a
// deployment automatically.
func isGeneratedConfigCommit(commit *pushHeadCommit) bool {
	if commit == nil || strings.TrimSpace(commit.Message) != github.CommitConfigMessage {
		return false
	}
	return len(commit.Added) == 1 && commit.Added[0] == "tinycloud.json" &&
		len(commit.Modified) == 0 && len(commit.Removed) == 0
}

func (s *Server) enqueuePushDeployment(r *http.Request, deliveryID string, body []byte) error {
	var payload struct {
		Ref        string          `json:"ref"`
		After      string          `json:"after"`
		HeadCommit *pushHeadCommit `json:"head_commit"`
		Repository *struct {
			ID int64 `json:"id"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		// Nothing can be deployed from a malformed payload.
		return nil
	}
	if payload.Repository == nil || !strings.HasPrefix(payload.Ref, "refs/heads/") || payload.After == "" {
		return nil
	}
	branch := strings.TrimPrefix(payload.Ref, "refs/heads/")
	message := ""
	if payload.HeadCommit != nil {
		message = payload.HeadCommit.Message
	}
	if isGeneratedConfigCommit(payload.HeadCommit) {
		s.logger.Info("push ignored because TinyCloud created tinycloud.json while linking", "repo_id", payload.Repository.ID, "branch", branch, "sha", payload.After)
		return nil
	}
	deployment, ok, err := s.deployments.EnqueuePush(r.Context(), payload.Repository.ID, branch, payload.After, message, deliveryID)
	if errors.Is(err, deployments.ErrProjectPaused) {
		s.logger.Info("push ignored because the project is paused", "repo_id", payload.Repository.ID, "branch", branch, "sha", payload.After)
		return nil
	}
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if err := s.github.CommitStatus(r.Context(), deployment.ProjectID, deployment.ID, deployment.CommitSHA, "pending", "TinyCloud deployment queued"); err != nil {
		s.logger.Warn("could not publish commit status", "error", err, "deployment_id", deployment.ID)
	}
	s.logger.Info("push deployment queued", "deployment_id", deployment.ID, "project_id", deployment.ProjectID, "sha", payload.After)
	return nil
}

func (s *Server) handleGetProjectSource(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	source, err := s.github.ProjectSource(r.Context(), project.ID)
	if err != nil {
		if errors.Is(err, github.ErrNotFound) || errors.Is(err, github.ErrSourceMissing) {
			writeJSON(w, http.StatusOK, map[string]any{"source": nil})
			return
		}
		s.writeGitHubError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": source})
}

func (s *Server) handleProjectSourceRepos(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can link a repository")
		return
	}
	installationID, err := strconv.ParseInt(r.URL.Query().Get("installation_id"), 10, 64)
	if err != nil || installationID <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "installation_id is required")
		return
	}
	repos, err := s.github.ListRepos(r.Context(), current.ID, installationID)
	if err != nil {
		s.writeGitHubError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, repos)
}

type projectConfigRequest struct {
	InstallationID int64           `json:"installation_id"`
	Repo           string          `json:"repo"`
	Branch         string          `json:"branch"`
	Config         json.RawMessage `json:"config"`
}

func validSourceRepo(repo string) bool {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	for _, part := range parts {
		for _, r := range part {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
				r == '.' || r == '_' || r == '-' {
				continue
			}
			return false
		}
	}
	return true
}

func decodeProjectConfigRequest(w http.ResponseWriter, r *http.Request) (projectConfigRequest, bool) {
	var req projectConfigRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return projectConfigRequest{}, false
	}
	req.Repo = strings.TrimSpace(req.Repo)
	req.Branch = strings.TrimSpace(req.Branch)
	if req.InstallationID <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "installation_id is required")
		return projectConfigRequest{}, false
	}
	if !validSourceRepo(req.Repo) {
		writeError(w, http.StatusBadRequest, "bad_request", "repo must be owner/name")
		return projectConfigRequest{}, false
	}
	if req.Branch == "" || len(req.Branch) > 255 {
		writeError(w, http.StatusBadRequest, "bad_request", "branch is required")
		return projectConfigRequest{}, false
	}
	return req, true
}

func (s *Server) handleProjectSourceComposePreview(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can configure a repository")
		return
	}
	installationID, err := strconv.ParseInt(r.URL.Query().Get("installation_id"), 10, 64)
	if err != nil || installationID <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "installation_id is required")
		return
	}
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	branch := strings.TrimSpace(r.URL.Query().Get("branch"))
	if !validSourceRepo(repo) {
		writeError(w, http.StatusBadRequest, "bad_request", "repo must be owner/name")
		return
	}
	if branch == "" || len(branch) > 255 {
		writeError(w, http.StatusBadRequest, "bad_request", "branch is required")
		return
	}
	preview, err := s.github.ComposePreview(r.Context(), current.ID, installationID, repo, branch)
	if err != nil {
		s.writeGitHubError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleValidateProjectConfig(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can configure a repository")
		return
	}
	req, ok := decodeProjectConfigRequest(w, r)
	if !ok {
		return
	}
	result, err := s.github.ValidateProjectConfig(r.Context(), current.ID, req.InstallationID, req.Repo, req.Branch, req.Config)
	if err != nil {
		s.writeGitHubError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleCommitProjectConfig(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can configure a repository")
		return
	}
	req, ok := decodeProjectConfigRequest(w, r)
	if !ok {
		return
	}
	result, err := s.github.CommitProjectConfig(
		r.Context(), project.ID, current.ID, req.InstallationID, req.Repo, req.Branch, req.Config,
	)
	if err != nil {
		var validationErr *github.ConfigValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error":    "config_invalid",
				"message":  validationErr.Error(),
				"errors":   validationErr.Result.Errors,
				"warnings": validationErr.Result.Warnings,
			})
			return
		}
		s.writeGitHubError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) handleProjectSourceBranches(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can link a repository")
		return
	}
	installationID, _ := strconv.ParseInt(r.URL.Query().Get("installation_id"), 10, 64)
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	parts := strings.SplitN(repo, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "repo must be owner/name")
		return
	}
	branches, err := s.github.ListBranches(r.Context(), current.ID, installationID, parts[0], parts[1])
	if err != nil {
		s.writeGitHubError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"branches": branches})
}

func (s *Server) handleLinkProjectSource(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can link a repository")
		return
	}
	var req struct {
		InstallationID int64  `json:"installation_id"`
		Repo           string `json:"repo"`
		Branch         string `json:"branch"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	source, err := s.github.LinkProject(r.Context(), project.ID, current.ID, req.InstallationID, req.Repo, req.Branch)
	if err != nil {
		if errors.Is(err, github.ErrConfigMissing) {
			writeError(w, http.StatusUnprocessableEntity, "config_missing", "The selected branch must contain a valid tinycloud.json")
			return
		}
		s.writeGitHubError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, source)
}

func (s *Server) handleUnlinkProjectSource(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can unlink a repository")
		return
	}
	if err := s.github.UnlinkProject(r.Context(), project.ID); err != nil {
		s.writeGitHubError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleProjectChecks(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	current, currentErr := s.deployments.CurrentForProject(r.Context(), project.ID)
	if currentErr != nil && !errors.Is(currentErr, deployments.ErrNotFound) {
		s.logger.Error("load current deployment failed", "error", currentErr, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	list, err := s.deployments.ListProject(r.Context(), project.ID, 20)
	if err != nil {
		s.logger.Error("list project deployments failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	response := map[string]any{
		"available":   true,
		"deployments": s.deploymentViews(list),
	}
	if currentErr == nil {
		response["current"] = s.deploymentView(current)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleProjectSourceCheck(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can request deployments")
		return
	}
	head, err := s.github.BranchHead(r.Context(), project.ID)
	if err != nil {
		s.writeGitHubError(w, err)
		return
	}
	deployment, err := s.deployments.Enqueue(r.Context(), deployments.EnqueueParams{
		ProjectID:     project.ID,
		CommitSHA:     head.SHA,
		CommitMessage: head.Message,
		Trigger:       "manual",
		RequestedBy:   &current.ID,
	})
	if err != nil {
		s.writeDeploymentError(w, err)
		return
	}
	_ = s.github.CommitStatus(r.Context(), project.ID, deployment.ID, head.SHA, "pending", "TinyCloud deployment queued")
	writeJSON(w, http.StatusAccepted, s.deploymentView(deployment))
}

func canManageProjectSource(project projects.Project, role string) bool {
	return role == "admin" || (project.MyRole != nil && *project.MyRole == "owner")
}

func (s *Server) writeGitHubError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, github.ErrNoApp):
		writeError(w, http.StatusServiceUnavailable, "github_not_configured", "GitHub App is not configured")
	case errors.Is(err, github.ErrSourceMissing):
		writeError(w, http.StatusConflict, "source_unavailable", "Link a repository branch before deploying")
	case errors.Is(err, github.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Not found")
	case errors.Is(err, github.ErrInstallationUnavailable):
		writeError(w, http.StatusConflict, "installation_unavailable", "The GitHub App installation is suspended or removed")
	case errors.Is(err, github.ErrConfigMissing):
		writeError(w, http.StatusUnprocessableEntity, "config_missing", "The repository must contain a valid tinycloud.json")
	case errors.Is(err, github.ErrComposeMissing):
		writeError(w, http.StatusUnprocessableEntity, "compose_missing", err.Error())
	case errors.Is(err, github.ErrComposeInvalid):
		writeError(w, http.StatusUnprocessableEntity, "compose_invalid", err.Error())
	case errors.Is(err, github.ErrConfigInvalid):
		writeError(w, http.StatusUnprocessableEntity, "config_invalid", err.Error())
	case errors.Is(err, github.ErrConfigExists):
		writeError(w, http.StatusConflict, "config_exists", "tinycloud.json already exists on this branch. Copy or download the generated file and merge it manually.")
	case errors.Is(err, github.ErrContentsWriteRequired):
		writeError(w, http.StatusForbidden, "github_contents_write_required", "The GitHub App needs Contents: Read and write permission. Update the app permission in GitHub or use Copy JSON or Download tinycloud.json.")
	case errors.Is(err, github.ErrCommitRejected):
		message := "GitHub rejected the commit. The branch may be protected; copy or download the generated file instead."
		var commitErr *github.CommitRejectedError
		if errors.As(err, &commitErr) && commitErr.Message != "" {
			message = "GitHub rejected the commit: " + commitErr.Message + " You can copy or download the generated file instead."
		}
		writeError(w, http.StatusUnprocessableEntity, "github_commit_failed", message)
	case errors.Is(err, github.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "That repository and branch are already linked")
	case errors.Is(err, github.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, "rate_limited", "GitHub rate limit reached, try again later")
	case errors.Is(err, github.ErrInvalidState):
		writeError(w, http.StatusBadRequest, "invalid_state", "The connection request expired, try again")
	default:
		s.logger.Error("github request failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "GitHub request failed")
	}
}

func requestBaseURL(r *http.Request) string {
	scheme := "https"
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		scheme = strings.TrimSpace(strings.Split(proto, ",")[0])
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}
