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

// Pool exposes the underlying connection pool so background loops can use
// advisory-lock leader helpers without opening a second pool.
func (s *Store) Pool() *pgxpool.Pool {
	return s.db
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

	if params.DeliveryID != "" {
		// GitHub retries deliveries, and a push can arrive twice through
		// redelivery or a force push. A commit that is already queued,
		// running, awaiting confirmation or deployed is not queued again;
		// failed or cancelled attempts may be retried.
		var existing string
		err := tx.QueryRow(ctx, `
			SELECT id FROM deployments
			WHERE project_id = $1 AND commit_sha = $2
			  AND status IN ('queued', 'running', 'awaiting_confirmation', 'succeeded')
			ORDER BY created_at DESC
			LIMIT 1`, params.ProjectID, params.CommitSHA).Scan(&existing)
		if err == nil {
			return Deployment{}, ErrDuplicate
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Deployment{}, err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO github_push_deliveries (delivery_id, project_id)
			VALUES ($1, $2)
			ON CONFLICT (delivery_id) DO NOTHING`, params.DeliveryID, params.ProjectID)
		if err != nil {
			return Deployment{}, err
		}
		if tag.RowsAffected() == 0 {
			return Deployment{}, ErrDuplicate
		}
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
	if params.DeliveryID != "" {
		if _, err := tx.Exec(ctx, `
			UPDATE github_push_deliveries SET deployment_id = $2 WHERE delivery_id = $1`,
			params.DeliveryID, id); err != nil {
			return Deployment{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) EnqueuePush(ctx context.Context, repoID int64, branch, sha, message, deliveryID string) (Deployment, bool, error) {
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
		DeliveryID:    deliveryID,
	})
	if errors.Is(err, ErrDuplicate) {
		return Deployment{}, false, nil
	}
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

// ReclaimExpiredLeases fails deployments whose deployer stopped renewing its
// lease and returns them so the deployer can restore the previous containers
// and report the failure to GitHub. The lease owner is cleared in the same
// statement, which fences the old deployer out of every state write.
func (s *Store) ReclaimExpiredLeases(ctx context.Context) ([]Deployment, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT id, cancel_requested FROM deployments
		WHERE status = 'running'
		  AND lease_expires_at IS NOT NULL
		  AND lease_expires_at < now()
		FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return nil, err
	}
	type expiredLease struct {
		id       string
		canceled bool
	}
	var ids []expiredLease
	for rows.Next() {
		var item expiredLease
		if err := rows.Scan(&item.id, &item.canceled); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, item := range ids {
		status := "failed"
		errorMessage := "deployer lease expired"
		eventLevel := "error"
		eventMessage := "The deployer did not renew its lease. The deployment was marked failed."
		if item.canceled {
			status = "cancelled"
			errorMessage = "cancelled by user"
			eventLevel = "warn"
			eventMessage = "The deployer did not renew its lease after cancellation was requested. The deployment was marked cancelled."
		}
		if _, err := tx.Exec(ctx, `
			UPDATE deployments SET
				status = $2,
				phase = 'lease',
				error = $3,
				finished_at = now(),
				cancel_requested = false,
				lease_owner = '',
				lease_expires_at = NULL,
				heartbeat_at = now()
			WHERE id = $1`, item.id, status, errorMessage); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO deployment_events (deployment_id, level, phase, message)
			VALUES ($1, $2, 'lease', $3)`,
			item.id, eventLevel, eventMessage); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	out := make([]Deployment, 0, len(ids))
	for _, item := range ids {
		deployment, err := s.Get(ctx, item.id)
		if err != nil {
			continue
		}
		out = append(out, deployment)
	}
	return out, nil
}

func (s *Store) LeaseNext(ctx context.Context, opts LeaseOptions) (Deployment, error) {
	if opts.Owner == "" {
		return Deployment{}, fmt.Errorf("lease owner is required")
	}
	if opts.TTL <= 0 {
		opts.TTL = 2 * time.Minute
	}

	// Several worker loops share one deployer (and several deployers can run
	// at once). Each contender selects a candidate and tries to take that
	// project's advisory lock without waiting. If another worker owns the
	// project it moves on to the next candidate instead of blocking or
	// stealing the same row, so different projects deploy in parallel.
	tried := make([]string, 0)
	for {
		if ctx.Err() != nil {
			return Deployment{}, ctx.Err()
		}
		var id, projectID string
		err := s.db.QueryRow(ctx, `
			SELECT d.id, d.project_id
			FROM deployments d
			WHERE d.status = 'queued'
			  AND d.cancel_requested = false
			  AND NOT (d.project_id::text = ANY($1::text[]))
			  AND NOT EXISTS (
			    SELECT 1 FROM deployments r
			    WHERE r.project_id = d.project_id AND r.status = 'running'
			  )
			  AND NOT EXISTS (
			    SELECT 1 FROM project_commands c
			    WHERE c.project_id = d.project_id AND c.status = 'running'
			  )
			  AND NOT EXISTS (
			    SELECT 1 FROM projects pr
			    WHERE pr.id = d.project_id
			      AND (pr.runtime_state = 'paused' OR pr.deleted_at IS NOT NULL)
			  )
			ORDER BY d.created_at ASC
			LIMIT 1`, tried).Scan(&id, &projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return Deployment{}, ErrNotFound
		}
		if err != nil {
			return Deployment{}, err
		}

		tx, err := s.db.Begin(ctx)
		if err != nil {
			return Deployment{}, err
		}
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1))`, projectID).Scan(&locked); err != nil {
			_ = tx.Rollback(ctx)
			return Deployment{}, err
		}
		if !locked {
			_ = tx.Rollback(ctx)
			tried = append(tried, projectID)
			continue
		}

		// This statement runs after the project lock was acquired, so its
		// snapshot sees the previous lease's committed state. The EXISTS
		// checks keep a deployment from starting while a runtime command runs.
		tag, err := tx.Exec(ctx, `
			UPDATE deployments SET
				status = 'running',
				phase = 'fetch',
				lease_owner = $2,
				lease_expires_at = now() + make_interval(secs => $4),
				heartbeat_at = now(),
				started_at = COALESCE(started_at, now()),
				error = ''
			WHERE id = $1
			  AND status = 'queued'
			  AND cancel_requested = false
			  AND NOT EXISTS (
			    SELECT 1 FROM deployments r
			    WHERE r.project_id = $3 AND r.status = 'running' AND r.id <> $1
			  )
			  AND NOT EXISTS (
			    SELECT 1 FROM project_commands c
			    WHERE c.project_id = $3 AND c.status = 'running'
			  )
			  AND NOT EXISTS (
			    SELECT 1 FROM projects pr
			    WHERE pr.id = $3
			      AND (pr.runtime_state = 'paused' OR pr.deleted_at IS NOT NULL)
			  )`,
			id, opts.Owner, projectID, int(opts.TTL.Seconds()),
		)
		if err != nil {
			_ = tx.Rollback(ctx)
			return Deployment{}, err
		}
		if tag.RowsAffected() == 0 {
			_ = tx.Rollback(ctx)
			tried = append(tried, projectID)
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO deployment_events (deployment_id, level, phase, message)
			VALUES ($1, 'info', 'fetch', 'Deployer leased the deployment.')`, id,
		); err != nil {
			_ = tx.Rollback(ctx)
			return Deployment{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Deployment{}, err
		}
		return s.Get(ctx, id)
	}
}

func (s *Store) Heartbeat(ctx context.Context, id, owner string, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	var cancelRequested bool
	err := s.db.QueryRow(ctx, `
		UPDATE deployments SET
			heartbeat_at = now(),
			lease_expires_at = now() + make_interval(secs => $3)
		WHERE id = $1 AND status = 'running' AND lease_owner = $2
		RETURNING cancel_requested`,
		id, owner, int(ttl.Seconds()),
	).Scan(&cancelRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if cancelRequested {
		return ErrCancelRequested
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
		WHERE id = $1 AND status = 'running' AND lease_owner = $2 AND cancel_requested = false`,
		id, owner, string(raw), confirmationHash,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if requested, _ := s.CancelRequested(ctx, id); requested {
			return ErrCancelRequested
		}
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
	var cancelRequested bool
	if err := tx.QueryRow(ctx, `
		SELECT d.status, d.confirmation_hash, p.runtime_state, d.cancel_requested
		FROM deployments d
		JOIN projects p ON p.id = d.project_id
		WHERE d.id = $1
		FOR UPDATE OF d`, id,
	).Scan(&status, &currentHash, &runtimeState, &cancelRequested); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Deployment{}, ErrNotFound
		}
		return Deployment{}, err
	}
	if status != StatusAwaitingConfirmation {
		return Deployment{}, ErrNotAwaiting
	}
	if cancelRequested {
		// A cancellation arrived while the deployer was waiting for the
		// confirmation. Finish it now instead of confirming a deployment the
		// user already cancelled.
		if _, err := tx.Exec(ctx, `
			UPDATE deployments SET
				status = 'cancelled', phase = 'finalize', finished_at = now(),
				error = 'cancelled by user', cancel_requested = false,
				lease_owner = '', lease_expires_at = NULL
			WHERE id = $1`, id); err != nil {
			return Deployment{}, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO deployment_events (deployment_id, level, phase, message)
			VALUES ($1, 'warn', 'finalize', 'Cancellation requested before confirmation.')`, id); err != nil {
			return Deployment{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Deployment{}, err
		}
		return Deployment{}, ErrCancelRequested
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
			cancel_requested = false,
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
	var cancelRequested bool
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
		RETURNING project_id, cancel_requested`, id, owner,
	).Scan(&projectID, &cancelRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if cancelRequested {
		// The deployment already applied its changes, so cancelling now would
		// leave the project in an unknown state. Record that the request
		// arrived too late and clear the flag.
		if _, err := tx.Exec(ctx, `UPDATE deployments SET cancel_requested = false WHERE id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO deployment_events (deployment_id, level, phase, message)
			VALUES ($1, 'warn', 'finalize', 'Cancellation arrived after the deployment finished. It was ignored.')`, id,
		); err != nil {
			return err
		}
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
	var finalStatus Status
	err := s.db.QueryRow(ctx, `
		UPDATE deployments SET
			status = CASE WHEN cancel_requested THEN 'cancelled' ELSE 'failed' END,
			phase = 'finalize',
			finished_at = now(),
			error = CASE WHEN cancel_requested THEN 'cancelled by user' ELSE $3 END,
			cancel_requested = false,
			lease_owner = '',
			lease_expires_at = NULL,
			heartbeat_at = now()
		WHERE id = $1 AND status = 'running' AND lease_owner = $2
		RETURNING status`,
		id, owner, message,
	).Scan(&finalStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	level := "error"
	if finalStatus == StatusCancelled {
		level = "warn"
		message = "Deployment cancelled."
	}
	return s.AddEvent(ctx, id, level, "finalize", message)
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
				error = 'cancelled by user', cancel_requested = false,
				lease_owner = '', lease_expires_at = NULL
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
			cancel_requested = false,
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
