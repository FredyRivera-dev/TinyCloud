package api

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"tinycloud/backend/internal/users"
)

type contextKey string

const userContextKey contextKey = "user"

func contextWithTimeout(r *http.Request, seconds int) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), time.Duration(seconds)*time.Second)
}

func (s *Server) currentUser(r *http.Request) *users.User {
	u, _ := r.Context().Value(userContextKey).(*users.User)
	return u
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Missing bearer token")
			return
		}
		token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		if token == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Missing bearer token")
			return
		}
		claims, err := s.auth.Verify(token)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
			return
		}
		user, err := s.users.ByID(r.Context(), claims.Subject)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
			return
		}
		// A disabled account loses its open sessions immediately: every
		// request reloads the user from the database.
		if user.DisabledAt != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, &user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := s.currentUser(r)
		if u == nil || u.Role != "admin" {
			writeError(w, http.StatusForbidden, "forbidden", "Admin access required")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

// requireDeployer authenticates the private control channel used by the
// deployer container. The token is never accepted from a browser.
func (s *Server) requireDeployer(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		expected := strings.TrimSpace(s.cfg.DeployerToken)
		if expected == "" {
			writeError(w, http.StatusServiceUnavailable, "deployer_disabled", "The deployer control channel is not configured")
			return
		}
		header := r.Header.Get("Authorization")
		token := ""
		if strings.HasPrefix(header, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		}
		if token == "" {
			token = strings.TrimSpace(r.Header.Get("X-Deployer-Token"))
		}
		if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid deployer token")
			return
		}
		next(w, r)
	}
}

// timeout bounds every request. Database calls use the request context, so a
// slow query is cancelled and its pooled connection is returned promptly.
func (s *Server) timeout(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isEventStreamRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/internal/") {
			// Route reconciliation talks to Cloudflare and can legitimately
			// exceed the browser request budget. The deployer client times out
			// at 60s, so allow this internal call to finish.
			ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
			defer cancel()
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(100 * time.Second))
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// eventStreamRoutes mirrors the Server-Sent Events registrations in routes().
// They stay open until the client disconnects or the handler's lifetime ends,
// so they must not inherit the normal request timeout.
var eventStreamRoutes = map[string]bool{
	"GET /deployments/{id}/events":     true,
	"GET /deployments/{id}/build-logs": true,
	"GET /projects/{id}/logs/stream":   true,
}

// isEventStreamRequest matches the request against the actual ServeMux
// pattern instead of a loose path suffix, so only the streaming routes are
// exempt (a path that merely ends in /events is not).
func (s *Server) isEventStreamRequest(r *http.Request) bool {
	if s.mux == nil {
		return false
	}
	_, pattern := s.mux.Handler(r)
	return eventStreamRoutes[pattern]
}

func (s *Server) cors(next http.Handler) http.Handler {
	allowed := make(map[string]bool, len(s.cfg.CORSOrigins))
	for _, origin := range s.cfg.CORSOrigins {
		allowed[strings.TrimRight(origin, "/")] = true
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimRight(r.Header.Get("Origin"), "/")
		if origin != "" && allowed[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Max-Age", "86400")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, err
}

// Flush keeps streaming handlers working through the logging wrapper: they
// assert http.Flusher on the ResponseWriter they receive.
func (w *statusWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// routePattern returns the canonical ServeMux pattern for r so HTTP metrics
// never label series with project ids, usernames or other unbounded values.
func (s *Server) routePattern(r *http.Request) string {
	if s.mux == nil {
		return "unmatched"
	}
	_, pattern := s.mux.Handler(r)
	if pattern == "" {
		return "unmatched"
	}
	if i := strings.IndexByte(pattern, ' '); i >= 0 {
		pattern = pattern[i+1:]
	}
	if pattern == "" {
		return "unmatched"
	}
	return pattern
}

func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		route := s.routePattern(r)
		s.metrics.HTTPInFlightInc()
		defer s.metrics.HTTPInFlightDec()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		duration := time.Since(start)
		s.metrics.ObserveHTTP(r.Method, route, status, duration)
		s.logger.Info("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"bytes", sw.bytes,
			"duration_ms", duration.Milliseconds(),
		)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("panic recovered",
					"error", rec,
					"method", r.Method,
					"path", r.URL.Path,
				)
				writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
