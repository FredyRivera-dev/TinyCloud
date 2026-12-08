package deployments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	db *pgxpool.Pool
}

func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

type rowScanner interface {
	Scan(dest ...any) error
}

const deploymentSelect = `
	SELECT d.id, d.project_id, p.slug, p.name, d.repo_full_name, d.branch, d.commit_sha,
	       d.commit_message, d.trigger, d.status, d.phase, d.base_deployment_id, d.rollback_of,
	       d.config_json, d.compose_json, d.compose_digest, d.change_plan,
	       d.confirmation_hash, d.confirmed_by, d.confirmed_at, d.image_digests,
	       d.env_revision, d.route_set, d.requested_by, d.lease_owner,
	       d.lease_expires_at, d.heartbeat_at, d.cancel_requested, d.error,
	       d.created_at, d.started_at, d.finished_at
	FROM deployments d
	JOIN projects p ON p.id = d.project_id`

func scanDeployment(row rowScanner) (Deployment, error) {
	var d Deployment
	err := row.Scan(
		&d.ID, &d.ProjectID, &d.ProjectSlug, &d.ProjectName, &d.RepoFullName, &d.Branch,
		&d.CommitSHA, &d.CommitMessage, &d.Trigger, &d.Status, &d.Phase, &d.BaseDeploymentID, &d.RollbackOf,
		&d.ConfigJSON, &d.ComposeJSON, &d.ComposeDigest, &d.ChangePlan,
		&d.ConfirmationHash, &d.ConfirmedBy, &d.ConfirmedAt, &d.ImageDigests,
		&d.EnvRevision, &d.RouteSet, &d.RequestedBy, &d.LeaseOwner,
		&d.LeaseExpiresAt, &d.HeartbeatAt, &d.CancelRequested, &d.Error,
		&d.CreatedAt, &d.StartedAt, &d.FinishedAt,
	)
	if err != nil {
		return Deployment{}, err
	}
	if len(d.ConfigJSON) == 0 {
		d.ConfigJSON = nil
	}
	if len(d.ComposeJSON) == 0 {
		d.ComposeJSON = nil
	}
	if len(d.ChangePlan) == 0 {
		d.ChangePlan = nil
	}
	if len(d.ImageDigests) == 0 {
		d.ImageDigests = nil
	}
	if len(d.RouteSet) == 0 {
		d.RouteSet = nil
	}
	return d, nil
}

func (s *Store) Get(ctx context.Context, id string) (Deployment, error) {
	d, err := scanDeployment(s.db.QueryRow(ctx, deploymentSelect+` WHERE d.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Deployment{}, ErrNotFound
	}
	return d, err
}

func (s *Store) ListProject(ctx context.Context, projectID string, limit int) ([]Deployment, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(ctx, deploymentSelect+`
		WHERE d.project_id = $1
		ORDER BY d.created_at DESC
		LIMIT $2`, projectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Deployment, 0)
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) CurrentForProject(ctx context.Context, projectID string) (Deployment, error) {
	var id *string
	if err := s.db.QueryRow(ctx,
		`SELECT current_deployment_id FROM projects WHERE id = $1 AND deleted_at IS NULL`, projectID,
	).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Deployment{}, ErrProjectNotFound
		}
		return Deployment{}, err
	}
	if id == nil || *id == "" {
		return Deployment{}, ErrNotFound
	}
	return s.Get(ctx, *id)
}

func (s *Store) projectSource(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, projectID string) (string, string, string, error) {
	var repo, branch, status string
	err := q.QueryRow(ctx, `
		SELECT s.repo_full_name, s.branch, s.status
		FROM project_sources s
		JOIN projects p ON p.id = s.project_id
		WHERE s.project_id = $1 AND p.deleted_at IS NULL`, projectID,
	).Scan(&repo, &branch, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", ErrSourceMissing
	}
	if err != nil {
		return "", "", "", err
	}
	if status != "active" {
		return "", "", "", fmt.Errorf("%w: %s", ErrSourceInactive, status)
	}
	return repo, branch, status, nil
}

func (s *Store) Enqueue(ctx context.Context, params EnqueueParams) (Deployment, error) {
	params.ProjectID = strings.TrimSpace(params.ProjectID)
	params.CommitSHA = strings.TrimSpace(params.CommitSHA)
	params.CommitMessage = CommitSubject(params.CommitMessage)
	if params.ProjectID == "" {
		return Deployment{}, ErrProjectNotFound
	}
	if params.CommitSHA == "" {
		return Deployment{}, fmt.Errorf("commit SHA is required")
	}
	if params.Trigger == "" {
		params.Trigger = "manual"
	}
	switch params.Trigger {
	case "webhook", "manual", "rollback", "confirm":
	default:
		return Deployment{}, fmt.Errorf("invalid trigger %q", params.Trigger)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Deployment{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, params.ProjectID); err != nil {
		return Deployment{}, err
	}

	var slug, name, runtimeState string
	var current *string
	if err := tx.QueryRow(ctx, `
		SELECT slug, name, current_deployment_id, runtime_state
		FROM projects WHERE id = $1 AND deleted_at IS NULL`, params.ProjectID,
	).Scan(&slug, &name, &current, &runtimeState); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Deployment{}, ErrProjectNotFound
		}
		return Deployment{}, err
	}
	if runtimeState == "paused" {
		return Deployment{}, ErrProjectPaused
	}

	if params.RepoFullName == "" || params.Branch == "" {
		repo, branch, _, err := s.projectSource(ctx, tx, params.ProjectID)
		if err != nil {
			return Deployment{}, err
		}
		params.RepoFullName = repo
		params.Branch = branch
	}

	id := uuid.NewString()
	var pending string
	err = tx.QueryRow(ctx, `
		SELECT id FROM deployments
		WHERE project_id = $1 AND status IN ('queued', 'awaiting_confirmation')
		FOR UPDATE`, params.ProjectID).Scan(&pending)
	switch {
	case err == nil:
		id = pending
		_, err = tx.Exec(ctx, `
			UPDATE deployments SET
				repo_full_name = $2,
				branch = $3,
				commit_sha = $4,
				commit_message = $9,
				trigger = $5,
				status = 'queued',
				phase = 'plan',
				base_deployment_id = $6,
				rollback_of = $7,
				config_json = NULL,
				compose_json = NULL,
				compose_digest = '',
				change_plan = NULL,
				confirmation_hash = '',
				confirmed_by = NULL,
				confirmed_at = NULL,
				image_digests = '{}'::jsonb,
				env_revision = '',
				env_snapshot_enc = NULL,
				route_set = NULL,
				requested_by = $8,
				error = '',
				started_at = NULL,
				finished_at = NULL,
				cancel_requested = false,
				lease_owner = '',
				lease_expires_at = NULL,
				heartbeat_at = NULL
			WHERE id = $1`,
			id, params.RepoFullName, params.Branch, params.CommitSHA, params.Trigger,
			current, params.RollbackOf, params.RequestedBy, params.CommitMessage,
		)
		if err != nil {
			return Deployment{}, err
		}
	case errors.Is(err, pgx.ErrNoRows):
		_, err = tx.Exec(ctx, `
			INSERT INTO deployments
				(id, project_id, repo_full_name, branch, commit_sha, commit_message, trigger,
				 status, phase, base_deployment_id, rollback_of, requested_by)
			VALUES ($1, $2, $3, $4, $5, $10, $6, 'queued', 'plan', $7, $8, $9)`,
			id, params.ProjectID, params.RepoFullName, params.Branch, params.CommitSHA,
			params.Trigger, current, params.RollbackOf, params.RequestedBy, params.CommitMessage,
		)
		if err != nil {
			return Deployment{}, err
		}
	default:
		return Deployment{}, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO deployment_events (deployment_id, level, phase, message)
		VALUES ($1, 'info', 'queued', $2)`,
		id, fmt.Sprintf("Queued %s deployment for %s at %s.", params.Trigger, slug, shortSHA(params.CommitSHA)),
	); err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) EnqueuePush(ctx context.Context, repoID int64, branch, sha, message string) (Deployment, bool, error) {
	var projectID string
	err := s.db.QueryRow(ctx, `
		SELECT s.project_id
		FROM project_sources s
		JOIN projects p ON p.id = s.project_id
		WHERE s.github_repo_id = $1 AND s.branch = $2
		  AND s.status = 'active' AND p.deleted_at IS NULL`,
		repoID, branch,
	).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Deployment{}, false, nil
	}
	if err != nil {
		return Deployment{}, false, err
	}
	d, err := s.Enqueue(ctx, EnqueueParams{
		ProjectID:     projectID,
		CommitSHA:     sha,
		CommitMessage: message,
		Trigger:       "webhook",
	})
	return d, true, err
}

func (s *Store) EnqueueRollback(ctx context.Context, projectID, targetDeploymentID string, requestedBy *string) (Deployment, error) {
	target, err := s.Get(ctx, targetDeploymentID)
	if err != nil {
		return Deployment{}, err
	}
	if target.ProjectID != projectID {
		return Deployment{}, ErrNotFound
	}
	if target.Status != StatusSucceeded {
		return Deployment{}, fmt.Errorf("can only roll back to a successful deployment")
	}
	return s.Enqueue(ctx, EnqueueParams{
		ProjectID:     projectID,
		CommitSHA:     target.CommitSHA,
		CommitMessage: target.CommitMessage,
		Trigger:       "rollback",
		RepoFullName:  target.RepoFullName,
		Branch:        target.Branch,
		RollbackOf:    &target.ID,
		RequestedBy:   requestedBy,
	})
}

func (s *Store) LeaseNext(ctx context.Context, opts LeaseOptions) (Deployment, error) {
	if opts.Owner == "" {
		return Deployment{}, fmt.Errorf("lease owner is required")
	}
	if opts.TTL <= 0 {
		opts.TTL = 2 * time.Minute
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Deployment{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	reclaimed, err := tx.Query(ctx, `
		UPDATE deployments
		SET status = 'failed',
		    phase = 'lease',
		    error = 'deployer lease expired',
		    finished_at = now(),
		    lease_owner = '',
		    lease_expires_at = NULL
		WHERE status = 'running'
		  AND lease_expires_at IS NOT NULL
		  AND lease_expires_at < now()
		RETURNING id`)
	if err != nil {
		return Deployment{}, err
	}
	var expired []string
	for reclaimed.Next() {
		var id string
		if err := reclaimed.Scan(&id); err != nil {
			reclaimed.Close()
			return Deployment{}, err
		}
		expired = append(expired, id)
	}
	reclaimed.Close()
	if err := reclaimed.Err(); err != nil {
		return Deployment{}, err
	}
	for _, id := range expired {
		if _, err := tx.Exec(ctx, `
			INSERT INTO deployment_events (deployment_id, level, phase, message)
			VALUES ($1, 'error', 'lease', 'The deployer did not renew its lease. The deployment was marked failed.')`,
			id,
		); err != nil {
			return Deployment{}, err
		}
	}

	var id string
	err = tx.QueryRow(ctx, `
		SELECT d.id
		FROM deployments d
		WHERE d.status = 'queued'
		  AND d.cancel_requested = false
		  AND NOT EXISTS (
		    SELECT 1 FROM deployments r
		    WHERE r.project_id = d.project_id AND r.status = 'running'
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM projects pr
		    WHERE pr.id = d.project_id
		      AND (pr.runtime_state = 'paused' OR pr.deleted_at IS NOT NULL)
		  )
		ORDER BY d.created_at ASC
		FOR UPDATE SKIP LOCKED
		LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return Deployment{}, err
		}
		return Deployment{}, ErrNotFound
	}
	if err != nil {
		return Deployment{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE deployments SET
			status = 'running',
			phase = 'fetch',
			lease_owner = $2,
			lease_expires_at = now() + make_interval(secs => $3),
			heartbeat_at = now(),
			started_at = COALESCE(started_at, now()),
			error = ''
		WHERE id = $1`,
		id, opts.Owner, int(opts.TTL.Seconds()),
	); err != nil {
		return Deployment{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO deployment_events (deployment_id, level, phase, message)
		VALUES ($1, 'info', 'fetch', 'Deployer leased the deployment.')`, id,
	); err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) Heartbeat(ctx context.Context, id, owner string, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET
			heartbeat_at = now(),
			lease_expires_at = now() + make_interval(secs => $3)
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, int(ttl.Seconds()),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) SetPhase(ctx context.Context, id, owner string, phase Phase) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET phase = $3, heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, phase,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) SetConfig(ctx context.Context, id, owner string, config, compose []byte, digest string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET
			config_json = $3::jsonb,
			compose_json = $4::jsonb,
			compose_digest = $5,
			heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, string(config), string(compose), digest,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) SetPlan(ctx context.Context, id, owner string, plan ChangePlan, confirmationHash string) error {
	raw, err := json.Marshal(plan.Normalize())
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET
			change_plan = $3::jsonb,
			confirmation_hash = $4,
			heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, string(raw), confirmationHash,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) SetImageDigests(ctx context.Context, id, owner string, digests map[string]string) error {
	raw, err := json.Marshal(digests)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET image_digests = $3::jsonb, heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, string(raw),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) SetEnvRevision(ctx context.Context, id, owner, revision string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET env_revision = $3, heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, revision,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) SetRouteSet(ctx context.Context, id, owner string, routes []ActiveRoute) error {
	raw, err := json.Marshal(routes)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET route_set = $3::jsonb, heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, string(raw),
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) AwaitConfirmation(ctx context.Context, id, owner string, plan ChangePlan, confirmationHash string) error {
	raw, err := json.Marshal(plan.Normalize())
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET
			status = 'awaiting_confirmation',
			phase = 'plan',
			change_plan = $3::jsonb,
			confirmation_hash = $4,
			lease_owner = '',
			lease_expires_at = NULL,
			heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, string(raw), confirmationHash,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return s.AddEvent(ctx, id, "warn", "plan", "Waiting for confirmation of destructive changes.")
}

func (s *Store) Confirm(ctx context.Context, id, hash, userID string) (Deployment, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Deployment{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status Status
	var currentHash, runtimeState string
	if err := tx.QueryRow(ctx, `
		SELECT d.status, d.confirmation_hash, p.runtime_state
		FROM deployments d
		JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1
		FOR UPDATE OF d`, id,
	).Scan(&status, &currentHash, &runtimeState); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Deployment{}, ErrNotFound
		}
		return Deployment{}, err
	}
	if status != StatusAwaitingConfirmation {
		return Deployment{}, ErrNotAwaiting
	}
	if runtimeState == "paused" {
		return Deployment{}, ErrProjectPaused
	}
	if hash == "" || currentHash == "" || hash != currentHash {
		return Deployment{}, ErrConfirmation
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deployments SET
			status = 'queued',
			phase = 'plan',
			confirmed_by = $2,
			confirmed_at = now(),
			error = ''
		WHERE id = $1`, id, userID,
	); err != nil {
		return Deployment{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO deployment_events (deployment_id, level, phase, message)
		VALUES ($1, 'info', 'plan', 'Destructive changes confirmed.')`, id,
	); err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) Succeed(ctx context.Context, id, owner string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var projectID string
	err = tx.QueryRow(ctx, `
		UPDATE deployments SET
			status = 'succeeded',
			phase = 'finalize',
			finished_at = now(),
			error = '',
			lease_owner = '',
			lease_expires_at = NULL,
			heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2
		RETURNING project_id`, id, owner,
	).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE projects SET current_deployment_id = $2, updated_at = now() WHERE id = $1`,
		projectID, id,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO deployment_events (deployment_id, level, phase, message)
		VALUES ($1, 'info', 'finalize', 'Deployment succeeded.')`, id,
	); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) Fail(ctx context.Context, id, owner, message string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET
			status = 'failed',
			phase = 'finalize',
			finished_at = now(),
			error = $3,
			lease_owner = '',
			lease_expires_at = NULL,
			heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, message,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return s.AddEvent(ctx, id, "error", "finalize", message)
}

func (s *Store) Cancel(ctx context.Context, id string) (Deployment, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Deployment{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status Status
	if err := tx.QueryRow(ctx, `SELECT status FROM deployments WHERE id = $1 FOR UPDATE`, id).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Deployment{}, ErrNotFound
		}
		return Deployment{}, err
	}
	switch status {
	case StatusQueued, StatusAwaitingConfirmation:
		if _, err := tx.Exec(ctx, `
			UPDATE deployments SET
				status = 'cancelled', phase = 'finalize', finished_at = now(),
				error = 'cancelled by user', lease_owner = '', lease_expires_at = NULL
			WHERE id = $1`, id,
		); err != nil {
			return Deployment{}, err
		}
	case StatusRunning:
		if _, err := tx.Exec(ctx, `UPDATE deployments SET cancel_requested = true WHERE id = $1`, id); err != nil {
			return Deployment{}, err
		}
	default:
		return Deployment{}, ErrNotPending
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO deployment_events (deployment_id, level, phase, message)
		VALUES ($1, 'warn', 'finalize', 'Cancellation requested.')`, id,
	); err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) MarkCancelled(ctx context.Context, id, owner, message string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE deployments SET
			status = 'cancelled',
			phase = 'finalize',
			finished_at = now(),
			error = $3,
			lease_owner = '',
			lease_expires_at = NULL,
			heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, message)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return s.AddEvent(ctx, id, "warn", "finalize", message)
}

func (s *Store) CancelRequested(ctx context.Context, id string) (bool, error) {
	var requested bool
	err := s.db.QueryRow(ctx, `SELECT cancel_requested FROM deployments WHERE id = $1`, id).Scan(&requested)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	return requested, err
}

func (s *Store) AddEvent(ctx context.Context, id, level, phase, message string) error {
	if len(message) > 4000 {
		message = message[:4000]
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO deployment_events (deployment_id, level, phase, message)
		VALUES ($1, $2, $3, $4)`, id, level, phase, message)
	return err
}

func (s *Store) AddEventMetadata(ctx context.Context, id, level, phase, message string, metadata any) error {
	raw, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if len(message) > 4000 {
		message = message[:4000]
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO deployment_events (deployment_id, level, phase, message, metadata)
		VALUES ($1, $2, $3, $4, $5::jsonb)`, id, level, phase, message, string(raw))
	return err
}

func (s *Store) Events(ctx context.Context, id string, after int64, limit int) ([]Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, deployment_id, level, phase, message, metadata, created_at
		FROM deployment_events
		WHERE deployment_id = $1 AND id > $2
		ORDER BY id ASC
		LIMIT $3`, id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Event, 0)
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.DeploymentID, &e.Level, &e.Phase, &e.Message, &e.Metadata, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CommitSubject keeps only the first line of a commit message, trimmed to a
// length that fits a table row.
func CommitSubject(message string) string {
	message = strings.TrimSpace(message)
	if i := strings.IndexAny(message, "\r\n"); i >= 0 {
		message = strings.TrimSpace(message[:i])
	}
	runes := []rune(message)
	if len(runes) > 200 {
		message = string(runes[:200])
	}
	return message
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
