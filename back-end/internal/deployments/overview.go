package deployments

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// Derived project states shown by the dashboard.
const (
	StateHealthy           = "healthy"
	StateStarting          = "starting"
	StateDegraded          = "degraded"
	StateDeploying         = "deploying"
	StateNeedsConfirmation = "needs_confirmation"
	StateFailed            = "failed"
	StatePaused            = "paused"
	StateNoDeployments     = "no_deployments"
	StateUnknown           = "unknown"
)

// Per-service states shown as chips on a project card.
const (
	ServiceHealthy   = "healthy"
	ServiceStarting  = "starting"
	ServiceUnhealthy = "unhealthy"
	ServiceFailed    = "failed"
	ServiceStopped   = "stopped"
)

type ServiceState struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// DeploymentBrief is a deployment without its large config and compose
// payloads, enough for lists and dashboards.
type DeploymentBrief struct {
	ID            string     `json:"id"`
	ProjectID     string     `json:"project_id"`
	ProjectName   string     `json:"project_name,omitempty"`
	ProjectSlug   string     `json:"project_slug,omitempty"`
	RepoFullName  string     `json:"repo_full_name"`
	Status        Status     `json:"status"`
	Trigger       string     `json:"trigger"`
	Branch        string     `json:"branch"`
	CommitSHA     string     `json:"commit_sha"`
	CommitMessage string     `json:"commit_message"`
	Error         string     `json:"error,omitempty"`
	EnvRevision   string     `json:"env_revision,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

type ProjectSummary struct {
	ProjectID      string           `json:"project_id"`
	Status         string           `json:"status"`
	RuntimeState   string           `json:"runtime_state"`
	Services       []ServiceState   `json:"services"`
	LastDeployment *DeploymentBrief `json:"last_deployment"`
}

type StatusInput struct {
	RuntimeState string
	HasCurrent   bool
	Last         *DeploymentBrief
	Services     []ServiceState
}

// DeriveStatus collapses runtime state, the latest deployment and the live
// containers into the single status a person reads on a card.
func DeriveStatus(in StatusInput) string {
	if in.RuntimeState == "paused" {
		return StatePaused
	}
	if in.Last != nil {
		switch in.Last.Status {
		case StatusQueued, StatusRunning:
			return StateDeploying
		case StatusAwaitingConfirmation:
			return StateNeedsConfirmation
		case StatusFailed:
			return StateFailed
		}
	}
	if in.Last == nil && !in.HasCurrent {
		return StateNoDeployments
	}
	if len(in.Services) == 0 {
		return StateUnknown
	}
	starting := false
	for _, service := range in.Services {
		switch service.State {
		case ServiceUnhealthy, ServiceFailed, ServiceStopped:
			return StateDegraded
		case ServiceStarting:
			starting = true
		}
	}
	if starting {
		return StateStarting
	}
	return StateHealthy
}

func serviceRank(state string) int {
	switch state {
	case ServiceFailed:
		return 4
	case ServiceStopped:
		return 3
	case ServiceUnhealthy:
		return 2
	case ServiceStarting:
		return 1
	}
	return 0
}

// ServiceStateFor maps one container sample to a service state. A stopped
// container is expected in a paused project and a failure in a running one.
func ServiceStateFor(status, health, runtimeState string) string {
	switch status {
	case "running":
		switch health {
		case "unhealthy":
			return ServiceUnhealthy
		case "starting":
			return ServiceStarting
		}
		return ServiceHealthy
	case "restarting":
		return ServiceUnhealthy
	}
	if runtimeState == "paused" {
		return ServiceStopped
	}
	return ServiceFailed
}

const briefColumns = `
	d.id, d.project_id, p.name, p.slug, d.repo_full_name, d.status, d.trigger, d.branch, d.commit_sha,
	d.commit_message, d.error, d.env_revision, d.created_at, d.started_at, d.finished_at`

func scanBrief(row rowScanner) (DeploymentBrief, error) {
	var b DeploymentBrief
	err := row.Scan(&b.ID, &b.ProjectID, &b.ProjectName, &b.ProjectSlug, &b.RepoFullName, &b.Status, &b.Trigger,
		&b.Branch, &b.CommitSHA, &b.CommitMessage, &b.Error, &b.EnvRevision,
		&b.CreatedAt, &b.StartedAt, &b.FinishedAt)
	return b, err
}

// Brief loads one deployment without its large payloads.
func (s *Store) Brief(ctx context.Context, id string) (DeploymentBrief, error) {
	b, err := scanBrief(s.db.QueryRow(ctx, `
		SELECT`+briefColumns+`
		FROM deployments d JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return DeploymentBrief{}, ErrNotFound
	}
	return b, err
}

// Summaries returns the derived status, service chips and latest deployment
// of each project in one pass over three queries, however many projects ask.
func (s *Store) Summaries(ctx context.Context, projectIDs []string) (map[string]ProjectSummary, error) {
	out := make(map[string]ProjectSummary, len(projectIDs))
	if len(projectIDs) == 0 {
		return out, nil
	}

	type base struct {
		runtime    string
		hasCurrent bool
	}
	bases := make(map[string]base, len(projectIDs))
	rows, err := s.db.Query(ctx, `
		SELECT id, runtime_state, current_deployment_id IS NOT NULL
		FROM projects WHERE id = ANY($1::uuid[]) AND deleted_at IS NULL`, projectIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var b base
		if err := rows.Scan(&id, &b.runtime, &b.hasCurrent); err != nil {
			rows.Close()
			return nil, err
		}
		bases[id] = b
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	lasts := make(map[string]*DeploymentBrief, len(bases))
	rows, err = s.db.Query(ctx, `
		SELECT DISTINCT ON (d.project_id)`+briefColumns+`
		FROM deployments d JOIN projects p ON p.id = d.project_id
		WHERE d.project_id = ANY($1::uuid[]) AND d.status <> 'cancelled'
		ORDER BY d.project_id, d.created_at DESC`, projectIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		b, err := scanBrief(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		brief := b
		lasts[b.ProjectID] = &brief
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	worst := make(map[string]map[string]string, len(bases))
	rows, err = s.db.Query(ctx, `
		SELECT cs.project_id, cs.service, cs.status, cs.health
		FROM container_samples cs
		WHERE cs.project_id = ANY($1::uuid[])
		  AND cs.sampled_at > now() - interval '5 minutes'
		  AND cs.sampled_at = (
		    SELECT max(x.sampled_at) FROM container_samples x WHERE x.project_id = cs.project_id
		  )`, projectIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var projectID, service, status, health string
		if err := rows.Scan(&projectID, &service, &status, &health); err != nil {
			rows.Close()
			return nil, err
		}
		state := ServiceStateFor(status, health, bases[projectID].runtime)
		if worst[projectID] == nil {
			worst[projectID] = map[string]string{}
		}
		if current, ok := worst[projectID][service]; !ok || serviceRank(state) > serviceRank(current) {
			worst[projectID][service] = state
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for id, b := range bases {
		services := make([]ServiceState, 0, len(worst[id]))
		for name, state := range worst[id] {
			services = append(services, ServiceState{Name: name, State: state})
		}
		sort.Slice(services, func(i, j int) bool { return services[i].Name < services[j].Name })
		summary := ProjectSummary{
			ProjectID:      id,
			RuntimeState:   b.runtime,
			Services:       services,
			LastDeployment: lasts[id],
		}
		summary.Status = DeriveStatus(StatusInput{
			RuntimeState: b.runtime, HasCurrent: b.hasCurrent, Last: lasts[id], Services: services,
		})
		out[id] = summary
	}
	return out, nil
}

const accessFilter = `
	p.deleted_at IS NULL AND ($1 = 'admin' OR EXISTS (
		SELECT 1 FROM project_members m WHERE m.project_id = p.id AND m.user_id = $2::uuid))`

type RecentFilter struct {
	Status string
	Before *time.Time
	Limit  int
}

// RecentForUser lists deployments across every project the user can see,
// newest first.
func (s *Store) RecentForUser(ctx context.Context, userID, globalRole string, f RecentFilter) ([]DeploymentBrief, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	rows, err := s.db.Query(ctx, `
		SELECT`+briefColumns+`
		FROM deployments d JOIN projects p ON p.id = d.project_id
		WHERE`+accessFilter+`
		  AND ($3 = '' OR d.status = $3)
		  AND ($4::timestamptz IS NULL OR d.created_at < $4)
		ORDER BY d.created_at DESC
		LIMIT $5`, globalRole, userID, f.Status, f.Before, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DeploymentBrief, 0)
	for rows.Next() {
		b, err := scanBrief(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// FailedProjectsSince returns the names of visible projects that had a failed
// deployment since the given time.
func (s *Store) FailedProjectsSince(ctx context.Context, userID, globalRole string, since time.Time) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT p.name
		FROM deployments d JOIN projects p ON p.id = d.project_id
		WHERE`+accessFilter+`
		  AND d.status = 'failed' AND d.finished_at > $3
		ORDER BY p.name`, globalRole, userID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// DeploymentContainers returns the containers a deployment ran, each with its
// last sample. Containers that were replaced by a newer deployment keep the
// stats they had when they were last seen.
func (s *Store) DeploymentContainers(ctx context.Context, deploymentID string) ([]ContainerRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT ON (container_id)
			sampled_at, container_id, container_name, service, deployment_id,
			cpu_pct, mem_used_bytes, mem_limit_bytes, net_rx_bytes, net_tx_bytes,
			pids, status, health, restart_count
		FROM container_samples
		WHERE deployment_id = $1
		ORDER BY container_id, sampled_at DESC`, deploymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ContainerRow, 0)
	for rows.Next() {
		var row ContainerRow
		if err := rows.Scan(&row.SampledAt, &row.ContainerID, &row.ContainerName, &row.Service,
			&row.DeploymentID, &row.CPUPercent, &row.MemUsedBytes, &row.MemLimitBytes,
			&row.NetRXBytes, &row.NetTXBytes, &row.PIDs, &row.Status, &row.Health,
			&row.RestartCount); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Service != out[j].Service {
			return out[i].Service < out[j].Service
		}
		return out[i].ContainerName < out[j].ContainerName
	})
	return out, rows.Err()
}

// CurrentBrief returns the deployment a project is serving now.
func (s *Store) CurrentBrief(ctx context.Context, projectID string) (DeploymentBrief, error) {
	b, err := scanBrief(s.db.QueryRow(ctx, `
		SELECT`+briefColumns+`
		FROM projects pr
		JOIN deployments d ON d.id = pr.current_deployment_id
		JOIN projects p ON p.id = d.project_id
		WHERE pr.id = $1 AND pr.deleted_at IS NULL`, projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return DeploymentBrief{}, ErrNotFound
	}
	return b, err
}
