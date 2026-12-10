package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func logCursor(r *http.Request) int64 {
	after := int64(0)
	if raw := strings.TrimSpace(r.Header.Get("Last-Event-ID")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
			after = parsed
		}
	}
	if raw := r.URL.Query().Get("after"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
			after = parsed
		}
	}
	return after
}

func logLimit(r *http.Request) int {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	return limit
}

func startEventStream(w http.ResponseWriter) (http.Flusher, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	return flusher, true
}

// handleDeploymentLogs streams raw build output. The deployment event stream
// still carries the compact phase audit; this stream can be much larger.
func (s *Server) handleDeploymentLogs(w http.ResponseWriter, r *http.Request) {
	deployment, _, _, ok := s.loadDeploymentAccess(w, r)
	if !ok {
		return
	}
	after := logCursor(r)
	limit := logLimit(r)

	flusher, canStream := startEventStream(w)
	if !canStream {
		logs, err := s.deployments.DeploymentLogs(r.Context(), deployment.ID, after, limit)
		if err != nil {
			s.logger.Error("list deployment logs failed", "error", err, "deployment_id", deployment.ID)
			writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
		return
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	for {
		logs, err := s.deployments.DeploymentLogs(r.Context(), deployment.ID, after, limit)
		if err != nil {
			return
		}
		for _, entry := range logs {
			raw, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", entry.ID, raw); err != nil {
				return
			}
			after = entry.ID
		}
		if len(logs) > 0 {
			flusher.Flush()
		}
		// Drain a backlog without sleeping a full tick per page; a deployment
		// can produce thousands of build lines.
		if len(logs) == limit {
			continue
		}

		current, err := s.deployments.Get(r.Context(), deployment.ID)
		if err == nil && terminalDeployment(current.Status) && len(logs) == 0 {
			_, _ = fmt.Fprint(w, "event: done\ndata: {}\n\n")
			flusher.Flush()
			return
		}

		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) projectLogs(w http.ResponseWriter, r *http.Request) (string, string, int64, int, bool) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return "", "", 0, 0, false
	}
	return project.ID, strings.TrimSpace(r.URL.Query().Get("container_id")), logCursor(r), logLimit(r), true
}

func (s *Server) handleProjectLogs(w http.ResponseWriter, r *http.Request) {
	projectID, containerID, after, limit, ok := s.projectLogs(w, r)
	if !ok {
		return
	}
	logs, err := s.deployments.ContainerLogs(r.Context(), projectID, containerID, after, limit)
	if err != nil {
		s.logger.Error("list project logs failed", "error", err, "project_id", projectID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

// handleProjectLogStream follows all logs of a project or one container. The
// deployer writes Docker output to Postgres, so the API never needs the Docker
// socket and any API replica can serve the stream.
func (s *Server) handleProjectLogStream(w http.ResponseWriter, r *http.Request) {
	projectID, containerID, after, limit, ok := s.projectLogs(w, r)
	if !ok {
		return
	}

	flusher, canStream := startEventStream(w)
	if !canStream {
		logs, err := s.deployments.ContainerLogs(r.Context(), projectID, containerID, after, limit)
		if err != nil {
			s.logger.Error("list project logs failed", "error", err, "project_id", projectID)
			writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
		return
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	for {
		logs, err := s.deployments.ContainerLogs(r.Context(), projectID, containerID, after, limit)
		if err != nil {
			return
		}
		for _, entry := range logs {
			raw, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", entry.ID, raw); err != nil {
				return
			}
			after = entry.ID
		}
		if len(logs) > 0 {
			flusher.Flush()
		}
		if len(logs) == limit {
			continue
		}

		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
