package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// maxConcurrentEventStreams bounds how many SSE responses one Server keeps
	// open at once; beyond it new streams are rejected with 503.
	maxConcurrentEventStreams = 100
	// maxEventStreamLifetime forces a stream to end so a stuck client cannot
	// hold a slot forever. Clients reconnect with Last-Event-ID / after.
	maxEventStreamLifetime = 30 * time.Minute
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

func startEventStream(w http.ResponseWriter, flusher http.Flusher) {
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
}

// beginEventStream reserves one of the bounded stream slots and bounds the
// stream lifetime. The returned release function must be deferred. When no
// slot is free the request is answered with 503 and ok is false.
func (s *Server) beginEventStream(w http.ResponseWriter, r *http.Request) (context.Context, func(), bool) {
	select {
	case s.sseSlots <- struct{}{}:
	default:
		s.metrics.SSEStreamRejected()
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Too many active streams, try again later")
		return r.Context(), func() {}, false
	}
	s.metrics.SSEStreamStarted()
	ctx, cancel := context.WithTimeout(r.Context(), maxEventStreamLifetime)
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			cancel()
			<-s.sseSlots
			s.metrics.SSEStreamFinished()
		})
	}, true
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

	flusher, canStream := w.(http.Flusher)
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

	ctx, release, ok := s.beginEventStream(w, r)
	if !ok {
		return
	}
	defer release()
	r = r.WithContext(ctx)

	startEventStream(w, flusher)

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

	flusher, canStream := w.(http.Flusher)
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

	ctx, release, ok := s.beginEventStream(w, r)
	if !ok {
		return
	}
	defer release()
	r = r.WithContext(ctx)

	startEventStream(w, flusher)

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
