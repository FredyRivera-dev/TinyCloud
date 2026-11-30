package api

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"tinycloud/backend/internal/auth"
	"tinycloud/backend/internal/config"
	"tinycloud/backend/internal/domains"
	"tinycloud/backend/internal/github"
	"tinycloud/backend/internal/hoststats"
	"tinycloud/backend/internal/projects"
	"tinycloud/backend/internal/users"
)

type Server struct {
	cfg      config.Config
	db       *pgxpool.Pool
	users    *users.Store
	projects *projects.Store
	stats    *hoststats.Store
	domains  *domains.Service
	github   *github.Service
	auth     *auth.Manager
	logger   *slog.Logger
	mux      *http.ServeMux
}

func New(
	cfg config.Config,
	db *pgxpool.Pool,
	userStore *users.Store,
	projectStore *projects.Store,
	statsStore *hoststats.Store,
	domainService *domains.Service,
	githubService *github.Service,
	authManager *auth.Manager,
	logger *slog.Logger,
) *Server {
	s := &Server{
		cfg:      cfg,
		db:       db,
		users:    userStore,
		projects: projectStore,
		stats:    statsStore,
		domains:  domainService,
		github:   githubService,
		auth:     authManager,
		logger:   logger,
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealth)

	mux.HandleFunc("POST /auth/login", s.handleLogin)
	mux.HandleFunc("GET /setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /setup", s.handleSetup)
	mux.Handle("GET /auth/me", s.requireAuth(http.HandlerFunc(s.handleMe)))
	mux.Handle("PATCH /auth/me", s.requireAuth(http.HandlerFunc(s.handleUpdateMe)))

	mux.Handle("GET /users", s.requireAuth(http.HandlerFunc(s.handleSearchUsers)))
	mux.Handle("GET /users/{username}", s.requireAuth(http.HandlerFunc(s.handleGetUser)))

	mux.Handle("GET /admin/users", s.requireAdmin(http.HandlerFunc(s.handleAdminListUsers)))
	mux.Handle("POST /admin/users", s.requireAdmin(http.HandlerFunc(s.handleAdminCreateUser)))
	mux.Handle("DELETE /admin/users/{id}", s.requireAdmin(http.HandlerFunc(s.handleAdminDeleteUser)))

	mux.Handle("GET /projects", s.requireAuth(http.HandlerFunc(s.handleListProjects)))
	mux.Handle("POST /projects", s.requireAdmin(http.HandlerFunc(s.handleCreateProject)))
	mux.Handle("GET /projects/{id}", s.requireAuth(http.HandlerFunc(s.handleGetProject)))
	mux.Handle("PATCH /projects/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateProject)))
	mux.Handle("DELETE /projects/{id}", s.requireAdmin(http.HandlerFunc(s.handleDeleteProject)))

	mux.Handle("GET /projects/{id}/members", s.requireAuth(http.HandlerFunc(s.handleListMembers)))
	mux.Handle("POST /projects/{id}/members", s.requireAuth(http.HandlerFunc(s.handleAddMember)))
	mux.Handle("PATCH /projects/{id}/members/{userId}", s.requireAuth(http.HandlerFunc(s.handleUpdateMemberRole)))
	mux.Handle("DELETE /projects/{id}/members/{userId}", s.requireAuth(http.HandlerFunc(s.handleRemoveMember)))

	mux.Handle("GET /admin/stats/overview", s.requireAdmin(http.HandlerFunc(s.handleStatsOverview)))
	mux.Handle("GET /admin/stats/history", s.requireAdmin(http.HandlerFunc(s.handleStatsHistory)))

	mux.Handle("GET /admin/domains", s.requireAdmin(http.HandlerFunc(s.handleListDomains)))
	mux.Handle("POST /admin/domains", s.requireAdmin(http.HandlerFunc(s.handleLinkDomain)))
	mux.Handle("GET /admin/domains/usage", s.requireAdmin(http.HandlerFunc(s.handleDomainUsage)))
	mux.Handle("POST /admin/domains/{id}/sync", s.requireAdmin(http.HandlerFunc(s.handleSyncDomain)))
	mux.Handle("DELETE /admin/domains/{id}", s.requireAdmin(http.HandlerFunc(s.handleUnlinkDomain)))

	mux.Handle("GET /admin/github", s.requireAdmin(http.HandlerFunc(s.handleAdminGitHub)))
	mux.Handle("POST /admin/github/manifest", s.requireAdmin(http.HandlerFunc(s.handleCreateGitHubManifest)))
	mux.Handle("POST /admin/github/sync", s.requireAdmin(http.HandlerFunc(s.handleSyncGitHub)))
	mux.Handle("DELETE /admin/github", s.requireAdmin(http.HandlerFunc(s.handleDeleteGitHubApp)))

	mux.Handle("GET /profile/github", s.requireAuth(http.HandlerFunc(s.handleProfileGitHub)))
	mux.Handle("GET /profile/github/connect-url", s.requireAuth(http.HandlerFunc(s.handleGitHubConnectURL)))

	mux.HandleFunc("GET /github/manifest/callback", s.handleGitHubManifestCallback)
	mux.HandleFunc("GET /github/callback", s.handleGitHubCallback)
	mux.HandleFunc("POST /webhooks/github", s.handleGitHubWebhook)

	mux.Handle("GET /projects/{id}/source", s.requireAuth(http.HandlerFunc(s.handleGetProjectSource)))
	mux.Handle("GET /projects/{id}/source/repos", s.requireAuth(http.HandlerFunc(s.handleProjectSourceRepos)))
	mux.Handle("GET /projects/{id}/source/branches", s.requireAuth(http.HandlerFunc(s.handleProjectSourceBranches)))
	mux.Handle("POST /projects/{id}/source", s.requireAuth(http.HandlerFunc(s.handleLinkProjectSource)))
	mux.Handle("DELETE /projects/{id}/source", s.requireAuth(http.HandlerFunc(s.handleUnlinkProjectSource)))
	mux.Handle("GET /projects/{id}/checks", s.requireAuth(http.HandlerFunc(s.handleProjectChecks)))
	mux.Handle("POST /projects/{id}/source/check", s.requireAuth(http.HandlerFunc(s.handleProjectSourceCheck)))

	s.mux = mux
}

func (s *Server) Handler() http.Handler {
	return s.recoverer(s.cors(s.requestLogger(s.timeout(s.mux))))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := contextWithTimeout(r, 2)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
