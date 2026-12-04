package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tinycloud/backend/internal/deployments"
)

// handleDeploymentEvents streams deployment events as Server-Sent Events.
// Clients reconnect with Last-Event-ID and receive every event after it.
func (s *Server) handleDeploymentEvents(w http.ResponseWriter, r *http.Request) {
	deployment, _, _, ok := s.loadDeploymentAccess(w, r)
	if !ok {
		return
	}
	after := int64(0)
	if raw := strings.TrimSpace(r.Header.Get("Last-Event-ID")); raw != "" {
		after, _ = strconv.ParseInt(raw, 10, 64)
	}
	if raw := r.URL.Query().Get("after"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil {
			after = parsed
		}
	}

	flusher, canStream := w.(http.Flusher)
	if !canStream {
		events, err := s.deployments.Events(r.Context(), deployment.ID, after, 200)
		if err != nil {
			s.logger.Error("list deployment events failed", "error", err, "deployment_id", deployment.ID)
			writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": events})
		return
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

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	for {
		events, err := s.deployments.Events(r.Context(), deployment.ID, after, 200)
		if err != nil {
			return
		}
		for _, event := range events {
			raw, err := json.Marshal(event)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", event.ID, raw); err != nil {
				return
			}
			after = event.ID
		}
		if len(events) > 0 {
			flusher.Flush()
		}

		current, err := s.deployments.Get(r.Context(), deployment.ID)
		if err == nil && terminalDeployment(current.Status) && len(events) == 0 {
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

func terminalDeployment(status deployments.Status) bool {
	switch status {
	case deployments.StatusSucceeded, deployments.StatusFailed, deployments.StatusCancelled:
		return true
	default:
		return false
	}
}
