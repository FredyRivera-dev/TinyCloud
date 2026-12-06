package api

import (
	"errors"
	"net/http"
	"time"

	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/domains"
	"tinycloud/backend/internal/github"
	"tinycloud/backend/internal/projects"
)

type projectCard struct {
	projects.Project
	Status         string                       `json:"status"`
	Services       []deployments.ServiceState   `json:"services"`
	LastDeployment *deployments.DeploymentBrief `json:"last_deployment"`
}

type homeCounts struct {
	Projects  int `json:"projects"`
	Services  int `json:"services"`
	Healthy   int `json:"healthy"`
	Deploying int `json:"deploying"`
	Paused    int `json:"paused"`
	Failed24h int `json:"failed_24h"`
}

// handleHomeOverview feeds the dashboard: KPI counts, one card per project
// and the latest deployments across every project the user can see.
func (s *Server) handleHomeOverview(w http.ResponseWriter, r *http.Request) {
	current := s.currentUser(r)
	if current == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return
	}
	ctx := r.Context()
	list, err := s.projects.ListForUser(ctx, current.ID, current.Role)
	if err != nil {
		s.logger.Error("home overview: list projects failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	ids := make([]string, 0, len(list))
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	summaries, err := s.deployments.Summaries(ctx, ids)
	if err != nil {
		s.logger.Error("home overview: summaries failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	recent, err := s.deployments.RecentForUser(ctx, current.ID, current.Role, deployments.RecentFilter{Limit: 8})
	if err != nil {
		s.logger.Error("home overview: recent deployments failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	failed, err := s.deployments.FailedProjectsSince(ctx, current.ID, current.Role, time.Now().Add(-24*time.Hour))
	if err != nil {
		s.logger.Error("home overview: failed projects lookup failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}

	counts := homeCounts{Projects: len(list), Failed24h: len(failed)}
	deploying := make([]string, 0)
	cards := make([]projectCard, 0, len(list))
	for _, p := range list {
		summary := summaries[p.ID]
		if summary.Services == nil {
			summary.Services = []deployments.ServiceState{}
		}
		counts.Services += len(summary.Services)
		switch summary.Status {
		case deployments.StateHealthy:
			counts.Healthy++
		case deployments.StateDeploying:
			counts.Deploying++
			deploying = append(deploying, p.Name)
		case deployments.StatePaused:
			counts.Paused++
		}
		cards = append(cards, projectCard{
			Project:        p,
			Status:         summary.Status,
			Services:       summary.Services,
			LastDeployment: summary.LastDeployment,
		})
	}

	online, _ := s.deployments.DeployerOnline(ctx, deployerOnlineWindow)
	response := map[string]any{
		"counts":             counts,
		"deploying":          deploying,
		"failed":             failed,
		"projects":           cards,
		"recent_deployments": recent,
		"deployer_online":    online,
		"host":               nil,
	}
	if current.Role == "admin" {
		if sample, err := s.stats.Latest(ctx); err == nil {
			response["host"] = sample
		}
	}
	writeJSON(w, http.StatusOK, response)
}

type resourceUsage struct {
	CPUPercent    float64 `json:"cpu_pct"`
	MemUsedBytes  int64   `json:"mem_used_bytes"`
	MemLimitBytes int64   `json:"mem_limit_bytes"`
	Instances     int     `json:"instances"`
	Running       int     `json:"running"`
}

// handleProjectOverview returns everything the project overview page shows in
// one call: state, repository, domains, instances and pending work.
func (s *Server) handleProjectOverview(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	summaries, err := s.deployments.Summaries(ctx, []string{project.ID})
	if err != nil {
		s.logger.Error("project overview: summary failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	summary := summaries[project.ID]
	if summary.Services == nil {
		summary.Services = []deployments.ServiceState{}
	}

	instances, err := s.deployments.LatestProjectContainers(ctx, project.ID)
	if err != nil {
		s.logger.Error("project overview: containers failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	usage := resourceUsage{Instances: len(instances)}
	for _, row := range instances {
		usage.CPUPercent += row.CPUPercent
		usage.MemUsedBytes += row.MemUsedBytes
		usage.MemLimitBytes += row.MemLimitBytes
		if row.Status == "running" {
			usage.Running++
		}
	}

	routes, err := s.domains.ProjectRoutes(ctx, project.ID)
	if err != nil {
		s.logger.Error("project overview: routes failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	domainList := make([]domains.Route, 0, len(routes))
	for _, route := range routes {
		if route.State != "removing" {
			domainList = append(domainList, route)
		}
	}

	var source any
	if found, err := s.github.ProjectSource(ctx, project.ID); err == nil {
		source = found
	} else if !errors.Is(err, github.ErrNotFound) && !errors.Is(err, github.ErrSourceMissing) {
		s.logger.Warn("project overview: source lookup failed", "error", err, "project_id", project.ID)
	}

	var currentBrief *deployments.DeploymentBrief
	if brief, err := s.deployments.CurrentBrief(ctx, project.ID); err == nil {
		currentBrief = &brief
	} else if !errors.Is(err, deployments.ErrNotFound) {
		s.logger.Warn("project overview: current deployment failed", "error", err, "project_id", project.ID)
	}

	var command *deployments.Command
	if latest, err := s.deployments.LatestCommand(ctx, project.ID); err == nil {
		switch latest.Status {
		case deployments.CommandQueued, deployments.CommandRunning, deployments.CommandFailed:
			command = &latest
		}
	}

	envCount, pending := s.envState(r, project.ID, currentBrief)
	online, _ := s.deployments.DeployerOnline(ctx, deployerOnlineWindow)

	writeJSON(w, http.StatusOK, map[string]any{
		"project":            project,
		"status":             summary.Status,
		"services":           summary.Services,
		"source":             source,
		"domains":            domainList,
		"instances":          instances,
		"usage":              usage,
		"current_deployment": currentBrief,
		"last_deployment":    summary.LastDeployment,
		"command":            command,
		"env":                map[string]any{"count": envCount, "pending_redeploy": pending},
		"deployer_online":    online,
	})
}

// envState reports how many variables a project has and whether they changed
// since the deployment that is serving traffic took its snapshot.
func (s *Server) envState(r *http.Request, projectID string, current *deployments.DeploymentBrief) (int, bool) {
	encrypted, revision, err := s.deployments.EncryptedEnv(r.Context(), projectID)
	if err != nil {
		s.logger.Warn("env state lookup failed", "error", err, "project_id", projectID)
		return 0, false
	}
	pending := current != nil && current.EnvRevision != "" && current.EnvRevision != revision
	return len(encrypted), pending
}

func (s *Server) handleProjectDomains(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	routes, err := s.domains.ProjectRoutes(r.Context(), project.ID)
	if err != nil {
		s.logger.Error("list project routes failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	out := make([]domains.Route, 0, len(routes))
	for _, route := range routes {
		if route.State != "removing" {
			out = append(out, route)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": out})
}

func (s *Server) handleDeploymentInstances(w http.ResponseWriter, r *http.Request) {
	deployment, _, _, ok := s.loadDeploymentAccess(w, r)
	if !ok {
		return
	}
	rows, err := s.deployments.DeploymentContainers(r.Context(), deployment.ID)
	if err != nil {
		s.logger.Error("list deployment instances failed", "error", err, "deployment_id", deployment.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deployment_id": deployment.ID,
		"instances":     rows,
	})
}

var deploymentStatuses = map[string]bool{
	"queued": true, "running": true, "awaiting_confirmation": true,
	"succeeded": true, "failed": true, "cancelled": true,
}

// handleListAllDeployments lists deployments across the projects the user can
// see, newest first. before is an RFC 3339 cursor for the next page.
func (s *Server) handleListAllDeployments(w http.ResponseWriter, r *http.Request) {
	current := s.currentUser(r)
	if current == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return
	}
	limit, err := parseQueryInt(r, "limit", 20, 1, 100)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	filter := deployments.RecentFilter{Limit: limit, Status: r.URL.Query().Get("status")}
	if filter.Status != "" && !deploymentStatuses[filter.Status] {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid status")
		return
	}
	if raw := r.URL.Query().Get("before"); raw != "" {
		before, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "Invalid before cursor")
			return
		}
		filter.Before = &before
	}
	list, err := s.deployments.RecentForUser(r.Context(), current.ID, current.Role, filter)
	if err != nil {
		s.logger.Error("list deployments failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployments": list})
}
