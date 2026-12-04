package api

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"tinycloud/backend/internal/deployments"
)

const deployerOnlineWindow = 60 * time.Second

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (s *Server) handleListEnv(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	names, err := s.deployments.ListEnv(r.Context(), project.ID)
	if err != nil {
		s.logger.Error("list project env failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	online, _ := s.deployments.DeployerOnline(r.Context(), deployerOnlineWindow)
	writeJSON(w, http.StatusOK, map[string]any{
		"variables":       names,
		"deployer_online": online,
	})
}

func (s *Server) handleSetEnv(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can change environment variables")
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if !envNamePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid environment variable name")
		return
	}
	var req struct {
		Value *string `json:"value"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	if req.Value == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "value is required")
		return
	}
	value := *req.Value
	if len(value) > 64*1024 {
		writeError(w, http.StatusRequestEntityTooLarge, "value_too_large", "Environment values must be 64 KiB or smaller")
		return
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		writeError(w, http.StatusBadRequest, "bad_request", "Environment values cannot contain newlines or NUL bytes")
		return
	}
	encrypted, err := s.cipher.Encrypt(value)
	if err != nil {
		s.logger.Error("encrypt environment value failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	entry, err := s.deployments.SetEnv(r.Context(), project.ID, name, encrypted, &current.ID)
	if err != nil {
		s.logger.Error("set environment variable failed", "error", err, "project_id", project.ID, "name", name)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleDeleteEnv(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can change environment variables")
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if !envNamePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid environment variable name")
		return
	}
	if err := s.deployments.DeleteEnv(r.Context(), project.ID, name); err != nil {
		if errors.Is(err, deployments.ErrEnvNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "Environment variable not found")
			return
		}
		s.logger.Error("delete environment variable failed", "error", err, "project_id", project.ID, "name", name)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
