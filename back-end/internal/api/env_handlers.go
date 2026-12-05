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
	var current *deployments.DeploymentBrief
	if brief, err := s.deployments.CurrentBrief(r.Context(), project.ID); err == nil {
		current = &brief
	}
	_, pending := s.envState(r, project.ID, current)
	online, _ := s.deployments.DeployerOnline(r.Context(), deployerOnlineWindow)
	writeJSON(w, http.StatusOK, map[string]any{
		"variables":        names,
		"pending_redeploy": pending,
		"deployer_online":  online,
	})
}

const (
	maxEnvValueBytes = 64 * 1024
	maxBulkEnvItems  = 200
)

// validateEnvValue returns an HTTP status and message when a value cannot be
// stored, and a zero status when it is fine.
func validateEnvValue(value string) (int, string) {
	if len(value) > maxEnvValueBytes {
		return http.StatusRequestEntityTooLarge, "Environment values must be 64 KiB or smaller"
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return http.StatusBadRequest, "Environment values cannot contain newlines or NUL bytes"
	}
	return 0, ""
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
	if status, message := validateEnvValue(value); status != 0 {
		code := "bad_request"
		if status == http.StatusRequestEntityTooLarge {
			code = "value_too_large"
		}
		writeError(w, status, code, message)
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

// handleRevealEnv returns the plaintext of one variable. It is limited to the
// people who can already change it, never cached, and logged.
func (s *Server) handleRevealEnv(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can reveal environment variables")
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if !envNamePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid environment variable name")
		return
	}
	encrypted, err := s.deployments.EncryptedEnvValue(r.Context(), project.ID, name)
	if err != nil {
		if errors.Is(err, deployments.ErrEnvNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "Environment variable not found")
			return
		}
		s.logger.Error("load environment variable failed", "error", err, "project_id", project.ID, "name", name)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	value, err := s.cipher.Decrypt(encrypted)
	if err != nil {
		s.logger.Error("decrypt environment variable failed", "error", err, "project_id", project.ID, "name", name)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	s.logger.Info("environment variable revealed", "project_id", project.ID, "name", name, "user_id", current.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "value": value})
}

// handleBulkSetEnv stores several variables at once, for pasted .env files.
// Every entry is validated first and the write is atomic.
func (s *Server) handleBulkSetEnv(w http.ResponseWriter, r *http.Request) {
	project, current, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canManageProjectSource(project, current.Role) {
		writeError(w, http.StatusForbidden, "forbidden", "Only admins and project owners can change environment variables")
		return
	}
	var req struct {
		Variables []struct {
			Name  string  `json:"name"`
			Value *string `json:"value"`
		} `json:"variables"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	if len(req.Variables) == 0 || len(req.Variables) > maxBulkEnvItems {
		writeError(w, http.StatusBadRequest, "bad_request", "Send between 1 and 200 variables")
		return
	}
	seen := make(map[string]bool, len(req.Variables))
	items := make([]deployments.EnvItem, 0, len(req.Variables))
	for _, variable := range req.Variables {
		name := strings.TrimSpace(variable.Name)
		if !envNamePattern.MatchString(name) {
			writeError(w, http.StatusBadRequest, "bad_request", "Invalid environment variable name: "+name)
			return
		}
		if seen[name] {
			writeError(w, http.StatusBadRequest, "bad_request", "Duplicate environment variable: "+name)
			return
		}
		seen[name] = true
		if variable.Value == nil {
			writeError(w, http.StatusBadRequest, "bad_request", "value is required for "+name)
			return
		}
		if status, message := validateEnvValue(*variable.Value); status != 0 {
			writeError(w, status, "bad_request", name+": "+message)
			return
		}
		encrypted, err := s.cipher.Encrypt(*variable.Value)
		if err != nil {
			s.logger.Error("encrypt environment value failed", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
			return
		}
		items = append(items, deployments.EnvItem{Name: name, ValueEnc: encrypted})
	}
	saved, err := s.deployments.SetEnvMany(r.Context(), project.ID, items, &current.ID)
	if err != nil {
		s.logger.Error("bulk set environment failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"variables": saved})
}
