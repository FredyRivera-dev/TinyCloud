package api

import "net/http"

// handleSystemVersion reports the running release and, when the installer
// Worker is reachable, the latest published one. It is informational only:
// updates are never applied from the API.
func (s *Server) handleSystemVersion(w http.ResponseWriter, r *http.Request) {
	info, err := s.updates.Info(r.Context())
	if err != nil {
		s.logger.Warn("update check failed", "error", err)
	}
	writeJSON(w, http.StatusOK, info)
}
