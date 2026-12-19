package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/domains"
	"tinycloud/backend/internal/github"
)

func (s *Server) loadInternalDeploymentRecord(w http.ResponseWriter, r *http.Request) (deployments.Deployment, bool) {
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return deployments.Deployment{}, false
	}
	deployment, err := s.deployments.Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, deployments.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "Deployment not found")
			return deployments.Deployment{}, false
		}
		s.logger.Error("internal load deployment failed", "error", err, "deployment_id", id)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return deployments.Deployment{}, false
	}
	return deployment, true
}

func (s *Server) loadInternalDeployment(w http.ResponseWriter, r *http.Request) (deployments.Deployment, bool) {
	deployment, ok := s.loadInternalDeploymentRecord(w, r)
	if !ok {
		return deployments.Deployment{}, false
	}
	if deployment.Status != deployments.StatusRunning {
		writeError(w, http.StatusConflict, "conflict", "Deployment is not running")
		return deployments.Deployment{}, false
	}
	return deployment, true
}

func (s *Server) handleInternalDeploymentSource(w http.ResponseWriter, r *http.Request) {
	deployment, ok := s.loadInternalDeployment(w, r)
	if !ok {
		return
	}
	source, err := s.github.DeploymentSourceFor(r.Context(), deployment.ProjectID, deployment.CommitSHA)
	if err != nil {
		s.writeDeploymentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, source)
}

func (s *Server) handleInternalDeploymentEnv(w http.ResponseWriter, r *http.Request) {
	deployment, ok := s.loadInternalDeploymentRecord(w, r)
	if !ok {
		return
	}
	// A deployment whose lease expired is already failed but the deployer
	// still needs its environment to restore the previous containers.
	if deployment.Status != deployments.StatusRunning && deployment.Phase != "lease" {
		writeError(w, http.StatusConflict, "conflict", "Deployment is not running")
		return
	}
	bundle, err := s.deploymentEnv(r, deployment)
	if err != nil {
		s.logger.Error("build deployment environment failed", "error", err, "deployment_id", deployment.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Could not build the deployment environment")
		return
	}
	writeJSON(w, http.StatusOK, bundle)
	// Keep no plaintext in memory longer than this request.
	bundle.Values = nil
}

func (s *Server) deploymentEnv(r *http.Request, deployment deployments.Deployment) (deployments.EnvBundle, error) {
	ctx := r.Context()
	if deployment.RollbackOf != nil {
		target, err := s.deployments.Get(ctx, *deployment.RollbackOf)
		if err != nil {
			return deployments.EnvBundle{}, fmt.Errorf("load rollback target: %w", err)
		}
		snapshot, err := s.deployments.EnvSnapshot(ctx, deployment.ID)
		if err != nil || len(snapshot) == 0 {
			snapshot, err = s.deployments.EnvSnapshot(ctx, target.ID)
			if err != nil && !errors.Is(err, deployments.ErrNotFound) {
				return deployments.EnvBundle{}, err
			}
			if len(snapshot) > 0 {
				if err := s.deployments.CopyEnvSnapshot(ctx, target.ID, deployment.ID); err != nil {
					s.logger.Warn("could not copy rollback environment snapshot", "error", err, "deployment_id", deployment.ID)
				}
			}
		}
		if len(snapshot) > 0 {
			plaintext, err := s.cipher.Decrypt(snapshot)
			if err != nil {
				return deployments.EnvBundle{}, fmt.Errorf("decrypt rollback environment snapshot: %w", err)
			}
			values := map[string]string{}
			if err := json.Unmarshal([]byte(plaintext), &values); err != nil {
				return deployments.EnvBundle{}, fmt.Errorf("decode rollback environment snapshot: %w", err)
			}
			return deployments.EnvBundle{ProjectID: deployment.ProjectID, Revision: target.EnvRevision, Values: values}, nil
		}
	}

	encrypted, revision, err := s.deployments.EncryptedEnv(ctx, deployment.ProjectID)
	if err != nil {
		return deployments.EnvBundle{}, err
	}
	values := make(map[string]string, len(encrypted))
	for name, ciphertext := range encrypted {
		plaintext, err := s.cipher.Decrypt(ciphertext)
		if err != nil {
			return deployments.EnvBundle{}, fmt.Errorf("decrypt %s: %w", name, err)
		}
		values[name] = plaintext
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return deployments.EnvBundle{}, err
	}
	snapshot, err := s.cipher.Encrypt(string(raw))
	if err != nil {
		return deployments.EnvBundle{}, err
	}
	if err := s.deployments.SetEnvSnapshot(ctx, deployment.ID, snapshot); err != nil {
		return deployments.EnvBundle{}, err
	}
	return deployments.EnvBundle{ProjectID: deployment.ProjectID, Revision: revision, Values: values}, nil
}

func (s *Server) handleInternalDeploymentRoutes(w http.ResponseWriter, r *http.Request) {
	deployment, ok := s.loadInternalDeployment(w, r)
	if !ok {
		return
	}
	var req struct {
		Routes []struct {
			Hostname string `json:"hostname"`
			Service  string `json:"service"`
			Port     int    `json:"port"`
		} `json:"routes"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	routes := make([]domains.ProjectRoute, 0, len(req.Routes))
	for _, route := range req.Routes {
		routes = append(routes, domains.ProjectRoute{
			Hostname: strings.TrimSpace(route.Hostname),
			Service:  strings.TrimSpace(route.Service),
			Port:     route.Port,
		})
	}
	applied, err := s.domains.ApplyProjectRoutes(r.Context(), deployment.ProjectID, deployment.ID, deployment.ProjectSlug, routes)
	if err != nil {
		switch {
		case errors.Is(err, domains.ErrInvalidRoute):
			writeError(w, http.StatusBadRequest, "invalid_route", err.Error())
		case errors.Is(err, domains.ErrDomainNotLinked):
			writeError(w, http.StatusUnprocessableEntity, "domain_not_linked", err.Error())
		case errors.Is(err, domains.ErrRouteConflict):
			writeError(w, http.StatusConflict, "route_conflict", err.Error())
		default:
			s.logger.Error("apply deployment routes failed", "error", err, "deployment_id", deployment.ID)
			writeError(w, http.StatusInternalServerError, "internal", "Could not apply routes")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": applied})
}

func (s *Server) handleInternalConnectors(w http.ResponseWriter, r *http.Request) {
	bundles, err := s.domains.ConnectorBundles(r.Context())
	if err != nil {
		s.logger.Error("load connector bundles failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load connectors")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connectors": bundles})
}

func (s *Server) handleInternalGitHubStatus(w http.ResponseWriter, r *http.Request) {
	// Commit status updates are also sent for terminal states (success,
	// failure, cancellation) and while a plan awaits confirmation.
	deployment, ok := s.loadInternalDeploymentRecord(w, r)
	if !ok {
		return
	}
	var req struct {
		State       string `json:"state"`
		Description string `json:"description"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	switch req.State {
	case "error", "failure", "pending", "success":
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid commit status")
		return
	}
	if err := s.github.CommitStatus(r.Context(), deployment.ProjectID, deployment.ID, deployment.CommitSHA, req.State, req.Description); err != nil {
		if errors.Is(err, github.ErrNoApp) || errors.Is(err, github.ErrNotFound) ||
			errors.Is(err, github.ErrSourceMissing) || errors.Is(err, github.ErrSourceInactive) ||
			errors.Is(err, github.ErrInstallationUnavailable) || errors.Is(err, github.ErrRateLimited) {
			s.logger.Warn("github commit status not updated", "error", err, "deployment_id", deployment.ID)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.logger.Error("github commit status failed", "error", err, "deployment_id", deployment.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Could not update the commit status")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
