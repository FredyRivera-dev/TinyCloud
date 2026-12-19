package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/github"
	"tinycloud/backend/internal/projects"
	"tinycloud/backend/internal/users"
)

type deploymentView struct {
	deployments.Deployment
	ConfirmationToken string `json:"confirmation_token,omitempty"`
}

func (s *Server) deploymentView(d deployments.Deployment) deploymentView {
	view := deploymentView{Deployment: d}
	if d.Status == deployments.StatusAwaitingConfirmation && d.ConfirmationHash != "" {
		view.ConfirmationToken = d.ConfirmationHash
	}
	return view
}

func (s *Server) deploymentViews(list []deployments.Deployment) []deploymentView {
	out := make([]deploymentView, 0, len(list))
	for _, item := range list {
		out = append(out, s.deploymentView(item))
	}
	return out
}

func (s *Server) loadDeploymentAccess(w http.ResponseWriter, r *http.Request) (deployments.Deployment, projects.Project, *users.User, bool) {
	current := s.currentUser(r)
	if current == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return deployments.Deployment{}, projects.Project{}, nil, false
	}
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return deployments.Deployment{}, projects.Project{}, nil, false
	}
	deployment, err := s.deployments.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, deployments.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "Deployment not found")
			return deployments.Deployment{}, projects.Project{}, nil, false
		}
		s.logger.Error("load deployment failed", "error", err, "deployment_id", id)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return deployments.Deployment{}, projects.Project{}, nil, false
	}
	project, err := s.projects.GetForUser(r.Context(), deployment.ProjectID, current.ID, current.Role)
	if err != nil {
		if errors.Is(err, projects.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "Deployment not found")
			return deployments.Deployment{}, projects.Project{}, nil, false
		}
		s.logger.Error("load deployment project failed", "error", err, "deployment_id", id)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return deployments.Deployment{}, projects.Project{}, nil, false
	}
	return deployment, project, current, true
}

func (s *Server) handleCreateDeployment(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can deploy")
		return
	}
	if project.RuntimeState == projects.RuntimePaused {
		s.writeDeploymentError(w, deployments.ErrProjectPaused)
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
	s.logger.Info("deployment queued", "deployment_id", deployment.ID, "project_id", project.ID, "sha", head.SHA)
	writeJSON(w, http.StatusAccepted, s.deploymentView(deployment))
}

func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.deployments.ListProject(r.Context(), project.ID, limit)
	if err != nil {
		s.logger.Error("list deployments failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	current, currentErr := s.deployments.CurrentForProject(r.Context(), project.ID)
	if currentErr != nil && !errors.Is(currentErr, deployments.ErrNotFound) {
		s.logger.Error("load current deployment failed", "error", currentErr, "project_id", project.ID)
	}
	online, onlineErr := s.deployments.DeployerOnline(r.Context(), deployerOnlineWindow)
	if onlineErr != nil {
		s.logger.Warn("could not read deployer heartbeat", "error", onlineErr)
	}
	response := map[string]any{
		"deployments":     s.deploymentViews(list),
		"deployer_online": online,
	}
	if currentErr == nil {
		response["current"] = s.deploymentView(current)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleProjectChanges(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	deployment, err := s.deployments.CurrentForProject(r.Context(), project.ID)
	if errors.Is(err, deployments.ErrNotFound) {
		list, listErr := s.deployments.ListProject(r.Context(), project.ID, 1)
		if listErr == nil && len(list) > 0 {
			deployment = list[0]
			err = nil
		}
	}
	if err != nil {
		if errors.Is(err, deployments.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{
				"deployment_id": "",
				"change_plan":   nil,
				"notes":         []string{"No deployment has been planned for this project yet."},
			})
			return
		}
		s.logger.Error("load project changes failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deployment_id": deployment.ID,
		"commit_sha":    deployment.CommitSHA,
		"status":        deployment.Status,
		"change_plan":   deployment.ChangePlan,
	})
}

func (s *Server) handleGetDeployment(w http.ResponseWriter, r *http.Request) {
	deployment, _, _, ok := s.loadDeploymentAccess(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.deploymentView(deployment))
}

func (s *Server) handleCancelDeployment(w http.ResponseWriter, r *http.Request) {
	deployment, project, current, ok := s.loadDeploymentAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can cancel deployments")
		return
	}
	updated, err := s.deployments.Cancel(r.Context(), deployment.ID)
	if err != nil {
		if errors.Is(err, deployments.ErrNotPending) {
			writeError(w, http.StatusConflict, "conflict", "This deployment can no longer be cancelled")
			return
		}
		s.writeDeploymentError(w, err)
		return
	}
	_ = s.github.CommitStatus(r.Context(), deployment.ProjectID, deployment.ID, deployment.CommitSHA, "error", "TinyCloud deployment cancelled")
	writeJSON(w, http.StatusAccepted, s.deploymentView(updated))
}

func (s *Server) handleConfirmDeployment(w http.ResponseWriter, r *http.Request) {
	deployment, project, current, ok := s.loadDeploymentAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can confirm destructive changes")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	_ = decodeJSON(w, r, &req)
	token := strings.TrimSpace(req.Token)
	if token == "" {
		token = deployment.ConfirmationHash
	}
	updated, err := s.deployments.Confirm(r.Context(), deployment.ID, token, current.ID)
	if err != nil {
		switch {
		case errors.Is(err, deployments.ErrNotAwaiting):
			writeError(w, http.StatusConflict, "conflict", "This deployment is not waiting for confirmation")
		case errors.Is(err, deployments.ErrConfirmation):
			writeError(w, http.StatusForbidden, "invalid_confirmation", "The confirmation token does not match this deployment plan")
		case errors.Is(err, deployments.ErrCancelRequested):
			writeError(w, http.StatusConflict, "conflict", "This deployment was cancelled")
		default:
			s.writeDeploymentError(w, err)
		}
		return
	}
	_ = s.github.CommitStatus(r.Context(), deployment.ProjectID, updated.ID, deployment.CommitSHA, "pending", "TinyCloud changes confirmed, deploying")
	writeJSON(w, http.StatusAccepted, s.deploymentView(updated))
}

func (s *Server) handleRollbackDeployment(w http.ResponseWriter, r *http.Request) {
	target, project, current, ok := s.loadDeploymentAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can roll back")
		return
	}
	deployment, err := s.deployments.EnqueueRollback(r.Context(), project.ID, target.ID, &current.ID)
	if err != nil {
		s.writeDeploymentError(w, err)
		return
	}
	_ = s.github.CommitStatus(r.Context(), project.ID, deployment.ID, target.CommitSHA, "pending", "TinyCloud rollback queued")
	writeJSON(w, http.StatusAccepted, s.deploymentView(deployment))
}

func (s *Server) handleProjectStats(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours < 1 {
		hours = 24
	}
	latest, err := s.deployments.LatestProjectContainers(r.Context(), project.ID)
	if err != nil {
		s.logger.Error("load project containers failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	history, err := s.deployments.ProjectContainerHistory(r.Context(), project.ID, hours)
	if err != nil {
		s.logger.Error("load project container history failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	volumes, err := s.deployments.ProjectVolumeHistory(r.Context(), project.ID, hours)
	if err != nil {
		s.logger.Error("load project volume history failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	online, _ := s.deployments.DeployerOnline(r.Context(), deployerOnlineWindow)
	writeJSON(w, http.StatusOK, map[string]any{
		"project_id":      project.ID,
		"deployer_online": online,
		"hours":           hours,
		"containers":      latest,
		"history":         history,
		"volumes":         volumes,
	})
}

func (s *Server) writeDeploymentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, deployments.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Deployment not found")
	case errors.Is(err, deployments.ErrSourceMissing), errors.Is(err, deployments.ErrSourceInactive):
		writeError(w, http.StatusConflict, "source_unavailable", "Link an active repository branch before deploying")
	case errors.Is(err, github.ErrNoApp):
		writeError(w, http.StatusServiceUnavailable, "github_not_configured", "GitHub App is not configured")
	case errors.Is(err, github.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "The linked branch was not found")
	case errors.Is(err, github.ErrInstallationUnavailable):
		writeError(w, http.StatusConflict, "installation_unavailable", "The GitHub App installation is suspended or removed")
	case errors.Is(err, github.ErrSourceInactive):
		writeError(w, http.StatusConflict, "source_unavailable", "The repository link needs attention")
	case errors.Is(err, github.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, "rate_limited", "GitHub rate limit reached, try again later")
	case errors.Is(err, deployments.ErrProjectPaused):
		writeError(w, http.StatusConflict, "project_paused", "The project is paused. Resume it before deploying")
	case errors.Is(err, deployments.ErrProjectNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Project not found")
	case errors.Is(err, deployments.ErrAlreadyPaused), errors.Is(err, deployments.ErrNotPaused),
		errors.Is(err, deployments.ErrCommandInProgress):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, deployments.ErrConflict), errors.Is(err, deployments.ErrDeploymentRunning):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, deployments.ErrNotPending):
		writeError(w, http.StatusConflict, "conflict", "Only queued deployments can be changed")
	default:
		s.logger.Error("deployment request failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Deployment request failed")
	}
}

func (s *Server) writeGitHubOrDeploymentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, github.ErrNoApp), errors.Is(err, github.ErrNotFound), errors.Is(err, github.ErrInstallationUnavailable),
		errors.Is(err, github.ErrRateLimited), errors.Is(err, github.ErrSourceInactive):
		s.writeGitHubError(w, err)
	default:
		s.writeDeploymentError(w, err)
	}
}
