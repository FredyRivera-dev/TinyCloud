package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"tinycloud/backend/internal/domains"
)

func (s *Server) handleProjectAnalytics(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	days, err := parseQueryInt(r, "days", 7, 1, 30)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	analytics, err := s.domains.ProjectAnalytics(r.Context(), project.ID, days)
	if err != nil {
		s.logger.Error("project analytics failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load project analytics")
		return
	}
	writeJSON(w, http.StatusOK, analytics)
}

func (s *Server) handleProjectRequests(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	days, err := parseQueryInt(r, "days", 1, 1, 30)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	limit, err := parseQueryInt(r, "limit", 100, 1, 200)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	params := domains.ProjectRequestParams{
		Days:   days,
		Limit:  limit,
		Host:   strings.TrimSpace(r.URL.Query().Get("host")),
		Method: strings.TrimSpace(r.URL.Query().Get("method")),
		Status: strings.TrimSpace(r.URL.Query().Get("status")),
		Path:   strings.TrimSpace(r.URL.Query().Get("path")),
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("before")); raw != "" {
		before, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "before must be an RFC 3339 timestamp")
			return
		}
		params.Before = before
	}
	requests, err := s.domains.ProjectRequests(r.Context(), project.ID, params)
	if err != nil {
		if errors.Is(err, domains.ErrInvalidRequestFilter) {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		s.logger.Error("project requests failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load project requests")
		return
	}
	writeJSON(w, http.StatusOK, requests)
}
