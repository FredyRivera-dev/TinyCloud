package api

import (
	"errors"
	"net/http"

	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/domains"
)

type runtimeResponse struct {
	ProjectID    string              `json:"project_id"`
	RuntimeState string              `json:"runtime_state"`
	Command      deployments.Command `json:"command"`
}

func (s *Server) handlePauseProject(w http.ResponseWriter, r *http.Request) {
	s.runtimeCommand(w, r, deployments.CommandPause, "paused")
}

func (s *Server) handleResumeProject(w http.ResponseWriter, r *http.Request) {
	s.runtimeCommand(w, r, deployments.CommandResume, "running")
}

func (s *Server) handleRestartProject(w http.ResponseWriter, r *http.Request) {
	s.runtimeCommand(w, r, deployments.CommandRestart, "")
}

// runtimeCommand queues a pause, resume or restart. The response is 202: the
// desired state is already applied, the containers follow when the deployer
// picks the command up.
func (s *Server) runtimeCommand(w http.ResponseWriter, r *http.Request, action deployments.CommandAction, state string) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can control a project")
		return
	}
	command, err := s.deployments.EnqueueCommand(r.Context(), project.ID, action, &current.ID)
	if err != nil {
		s.writeDeploymentError(w, err)
		return
	}
	if state == "" {
		state = project.RuntimeState
	}
	s.logger.Info("runtime command queued",
		"command_id", command.ID, "project_id", project.ID, "action", string(action), "user_id", current.ID)
	writeJSON(w, http.StatusAccepted, runtimeResponse{
		ProjectID:    project.ID,
		RuntimeState: state,
		Command:      command,
	})
}

// handleInternalProjectTeardown is called by the deployer while it tears down
// a deleted project. It removes what only the API can: public routes and DNS
// records on Cloudflare, and every stored secret. It refuses live projects.
func (s *Server) handleInternalProjectTeardown(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	slug, err := s.deployments.DeletedProjectSlug(r.Context(), id)
	if err != nil {
		if errors.Is(err, deployments.ErrProjectNotFound) {
			writeError(w, http.StatusConflict, "conflict", "Project is not deleted")
			return
		}
		s.logger.Error("internal teardown lookup failed", "error", err, "project_id", id)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if _, err := s.domains.ApplyProjectRoutes(r.Context(), id, "", slug, []domains.ProjectRoute{}); err != nil {
		s.logger.Error("teardown routes failed", "error", err, "project_id", id)
		writeError(w, http.StatusBadGateway, "routes_failed", "Could not remove the project routes")
		return
	}
	if err := s.deployments.PurgeProjectSecrets(r.Context(), id); err != nil {
		s.logger.Error("teardown secrets failed", "error", err, "project_id", id)
		writeError(w, http.StatusInternalServerError, "internal", "Could not remove the project secrets")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
