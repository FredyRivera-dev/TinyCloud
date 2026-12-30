package api

import (
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"tinycloud/backend/internal/auth"
	"tinycloud/backend/internal/config"
	"tinycloud/backend/internal/dbstudio"
	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/domains"
	"tinycloud/backend/internal/email"
	"tinycloud/backend/internal/github"
	"tinycloud/backend/internal/hoststats"
	"tinycloud/backend/internal/metrics"
	"tinycloud/backend/internal/projects"
	"tinycloud/backend/internal/secrets"
	"tinycloud/backend/internal/updates"
	"tinycloud/backend/internal/users"
)

type Server struct {
	cfg         config.Config
	db          *pgxpool.Pool
	users       *users.Store
	projects    *projects.Store
	stats       *hoststats.Store
	domains     *domains.Service
	github      *github.Service
	email       *email.Service
	deployments *deployments.Store
	dbJobs      *dbstudio.Store
	cipher      *secrets.Cipher
	auth        *auth.Manager
	authLimiter *rateLimiter
	updates     *updates.Service
	metrics     *metrics.Metrics
	sseSlots    chan struct{}
	logger      *slog.Logger
	mux         *http.ServeMux
}

func New(
	cfg config.Config,
	db *pgxpool.Pool,
	userStore *users.Store,
	projectStore *projects.Store,
	statsStore *hoststats.Store,
	domainService *domains.Service,
	githubService *github.Service,
	deploymentStore *deployments.Store,
	dbJobStore *dbstudio.Store,
	cipher *secrets.Cipher,
	authManager *auth.Manager,
	emailService *email.Service,
	metricsRegistry *metrics.Metrics,
	logger *slog.Logger,
) *Server {
	if metricsRegistry == nil {
		metricsRegistry = metrics.New("api", cfg.Version)
	}
	s := &Server{
		cfg:         cfg,
		db:          db,
		users:       userStore,
		projects:    projectStore,
		stats:       statsStore,
		domains:     domainService,
		github:      githubService,
		email:       emailService,
		deployments: deploymentStore,
		dbJobs:      dbJobStore,
		cipher:      cipher,
		auth:        authManager,
		authLimiter: newRateLimiter(),
		updates:     updates.New(cfg.Version, cfg.InstallerURL),
		metrics:     metricsRegistry,
		sseSlots:    make(chan struct{}, maxConcurrentEventStreams),
		logger:      logger,
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealth)
	// The metrics endpoint is unauthenticated by design: the API and its web
	// proxy are loopback-only, and the Next.js proxy only forwards /api/*.
	mux.Handle("GET /metrics", s.metrics.Handler())
	mux.Handle("GET /system/version", s.requireAuth(http.HandlerFunc(s.handleSystemVersion)))

	mux.HandleFunc("POST /auth/login", s.handleLogin)
	mux.HandleFunc("GET /setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /setup", s.handleSetup)
	mux.Handle("GET /auth/me", s.requireAuth(http.HandlerFunc(s.handleMe)))
	mux.Handle("PATCH /auth/me", s.requireAuth(http.HandlerFunc(s.handleUpdateMe)))

	mux.Handle("GET /users", s.requireAuth(http.HandlerFunc(s.handleSearchUsers)))
	mux.Handle("GET /users/{username}", s.requireAuth(http.HandlerFunc(s.handleGetUser)))

	mux.Handle("GET /admin/email", s.requireAdmin(http.HandlerFunc(s.handleGetEmailSettings)))
	mux.Handle("PUT /admin/email", s.requireAdmin(http.HandlerFunc(s.handleSaveEmailSettings)))
	mux.Handle("POST /admin/email/domain", s.requireAdmin(http.HandlerFunc(s.handleSetupEmailDomain)))
	mux.Handle("POST /admin/email/domain/verify", s.requireAdmin(http.HandlerFunc(s.handleVerifyEmailDomain)))
	mux.Handle("POST /admin/email/test", s.requireAdmin(http.HandlerFunc(s.handleSendTestEmail)))

	mux.Handle("GET /admin/users", s.requireAdmin(http.HandlerFunc(s.handleAdminListUsers)))
	mux.Handle("POST /admin/users", s.requireAdmin(http.HandlerFunc(s.handleAdminCreateUser)))
	mux.Handle("PATCH /admin/users/{id}", s.requireAdmin(http.HandlerFunc(s.handleAdminUpdateUser)))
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
	mux.Handle("GET /admin/stats/metrics", s.requireAdmin(http.HandlerFunc(s.handleStatsMetrics)))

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
	mux.Handle("GET /projects/{id}/source/compose-preview", s.requireAuth(http.HandlerFunc(s.handleProjectSourceComposePreview)))
	mux.Handle("POST /projects/{id}/source/config/validate", s.requireAuth(http.HandlerFunc(s.handleValidateProjectConfig)))
	mux.Handle("POST /projects/{id}/source/config/commit", s.requireAuth(http.HandlerFunc(s.handleCommitProjectConfig)))
	mux.Handle("POST /projects/{id}/source", s.requireAuth(http.HandlerFunc(s.handleLinkProjectSource)))
	mux.Handle("DELETE /projects/{id}/source", s.requireAuth(http.HandlerFunc(s.handleUnlinkProjectSource)))
	mux.Handle("GET /projects/{id}/checks", s.requireAuth(http.HandlerFunc(s.handleProjectChecks)))
	mux.Handle("POST /projects/{id}/source/check", s.requireAuth(http.HandlerFunc(s.handleProjectSourceCheck)))

	mux.Handle("POST /projects/{id}/deployments", s.requireAuth(http.HandlerFunc(s.handleCreateDeployment)))
	mux.Handle("GET /projects/{id}/deployments", s.requireAuth(http.HandlerFunc(s.handleListDeployments)))
	mux.Handle("GET /projects/{id}/changes", s.requireAuth(http.HandlerFunc(s.handleProjectChanges)))
	mux.Handle("GET /projects/{id}/env", s.requireAuth(http.HandlerFunc(s.handleListEnv)))
	mux.Handle("POST /projects/{id}/env/bulk", s.requireAuth(http.HandlerFunc(s.handleBulkSetEnv)))
	mux.Handle("GET /projects/{id}/env/{name}", s.requireAuth(http.HandlerFunc(s.handleRevealEnv)))
	mux.Handle("PUT /projects/{id}/env/{name}", s.requireAuth(http.HandlerFunc(s.handleSetEnv)))
	mux.Handle("DELETE /projects/{id}/env/{name}", s.requireAuth(http.HandlerFunc(s.handleDeleteEnv)))
	mux.Handle("GET /projects/{id}/stats", s.requireAuth(http.HandlerFunc(s.handleProjectStats)))
	mux.Handle("GET /overview", s.requireAuth(http.HandlerFunc(s.handleHomeOverview)))
	mux.Handle("GET /projects/{id}/overview", s.requireAuth(http.HandlerFunc(s.handleProjectOverview)))
	mux.Handle("GET /projects/{id}/domains", s.requireAuth(http.HandlerFunc(s.handleProjectDomains)))
	mux.Handle("GET /projects/{id}/analytics", s.requireAuth(http.HandlerFunc(s.handleProjectAnalytics)))
	mux.Handle("GET /projects/{id}/requests", s.requireAuth(http.HandlerFunc(s.handleProjectRequests)))
	mux.Handle("GET /projects/{id}/logs", s.requireAuth(http.HandlerFunc(s.handleProjectLogs)))
	mux.Handle("GET /projects/{id}/logs/stream", s.requireAuth(http.HandlerFunc(s.handleProjectLogStream)))

	mux.Handle("GET /projects/{id}/database", s.requireAuth(http.HandlerFunc(s.handleProjectDatabase)))
	mux.Handle("GET /projects/{id}/database/schema", s.requireAuth(http.HandlerFunc(s.handleDatabaseSchema)))
	mux.Handle("POST /projects/{id}/database/query", s.requireAuth(http.HandlerFunc(s.handleDatabaseQuery)))
	mux.Handle("GET /projects/{id}/database/jobs/{jobId}", s.requireAuth(http.HandlerFunc(s.handleDatabaseJob)))
	mux.Handle("GET /projects/{id}/database/tables/{schema}/{table}/rows", s.requireAuth(http.HandlerFunc(s.handleDatabaseRows)))
	mux.Handle("POST /projects/{id}/database/tables/{schema}/{table}/rows", s.requireAuth(http.HandlerFunc(s.handleDatabaseInsertRow)))
	mux.Handle("PATCH /projects/{id}/database/tables/{schema}/{table}/rows", s.requireAuth(http.HandlerFunc(s.handleDatabaseUpdateRow)))
	mux.Handle("DELETE /projects/{id}/database/tables/{schema}/{table}/rows", s.requireAuth(http.HandlerFunc(s.handleDatabaseDeleteRow)))
	mux.Handle("GET /projects/{id}/database/saved-queries", s.requireAuth(http.HandlerFunc(s.handleListSavedQueries)))
	mux.Handle("POST /projects/{id}/database/saved-queries", s.requireAuth(http.HandlerFunc(s.handleCreateSavedQuery)))
	mux.Handle("PATCH /projects/{id}/database/saved-queries/{queryId}", s.requireAuth(http.HandlerFunc(s.handleUpdateSavedQuery)))
	mux.Handle("DELETE /projects/{id}/database/saved-queries/{queryId}", s.requireAuth(http.HandlerFunc(s.handleDeleteSavedQuery)))
	mux.Handle("GET /deployments", s.requireAuth(http.HandlerFunc(s.handleListAllDeployments)))
	mux.Handle("GET /deployments/{id}/instances", s.requireAuth(http.HandlerFunc(s.handleDeploymentInstances)))
	mux.Handle("POST /projects/{id}/pause", s.requireAuth(http.HandlerFunc(s.handlePauseProject)))
	mux.Handle("POST /projects/{id}/resume", s.requireAuth(http.HandlerFunc(s.handleResumeProject)))
	mux.Handle("POST /projects/{id}/restart", s.requireAuth(http.HandlerFunc(s.handleRestartProject)))
	mux.Handle("GET /deployments/{id}", s.requireAuth(http.HandlerFunc(s.handleGetDeployment)))
	mux.Handle("GET /deployments/{id}/events", s.requireAuth(http.HandlerFunc(s.handleDeploymentEvents)))
	mux.Handle("GET /deployments/{id}/build-logs", s.requireAuth(http.HandlerFunc(s.handleDeploymentLogs)))
	mux.Handle("POST /deployments/{id}/cancel", s.requireAuth(http.HandlerFunc(s.handleCancelDeployment)))
	mux.Handle("POST /deployments/{id}/confirm", s.requireAuth(http.HandlerFunc(s.handleConfirmDeployment)))
	mux.Handle("POST /deployments/{id}/rollback", s.requireAuth(http.HandlerFunc(s.handleRollbackDeployment)))

	mux.HandleFunc("GET /internal/connectors", s.requireDeployer(s.handleInternalConnectors))
	mux.HandleFunc("GET /internal/deployments/{id}/source", s.requireDeployer(s.handleInternalDeploymentSource))
	mux.HandleFunc("POST /internal/deployments/{id}/env", s.requireDeployer(s.handleInternalDeploymentEnv))
	mux.HandleFunc("POST /internal/deployments/{id}/routes", s.requireDeployer(s.handleInternalDeploymentRoutes))
	mux.HandleFunc("POST /internal/deployments/{id}/github-status", s.requireDeployer(s.handleInternalGitHubStatus))
	mux.HandleFunc("POST /internal/projects/{id}/teardown", s.requireDeployer(s.handleInternalProjectTeardown))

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
