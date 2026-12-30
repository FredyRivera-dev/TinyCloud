package deployments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type CommandAction string

const (
	CommandPause    CommandAction = "pause"
	CommandResume   CommandAction = "resume"
	CommandRestart  CommandAction = "restart"
	CommandTeardown CommandAction = "teardown"
)

type CommandStatus string

const (
	CommandQueued    CommandStatus = "queued"
	CommandRunning   CommandStatus = "running"
	CommandSucceeded CommandStatus = "succeeded"
	CommandFailed    CommandStatus = "failed"
	CommandCancelled CommandStatus = "cancelled"
)

const (
	defaultCommandAttempts  = 3
	teardownCommandAttempts = 8
)

type Command struct {
	ID              string        `json:"id"`
	ProjectID       string        `json:"project_id"`
	ProjectSlug     string        `json:"project_slug"`
	Action          CommandAction `json:"action"`
	Status          CommandStatus `json:"status"`
	Attempts        int           `json:"attempts"`
	MaxAttempts     int           `json:"max_attempts"`
	Error           string        `json:"error,omitempty"`
	CancelRequested bool          `json:"cancel_requested"`
	RequestedBy     *string       `json:"requested_by,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	StartedAt       *time.Time    `json:"started_at,omitempty"`
	FinishedAt      *time.Time    `json:"finished_at,omitempty"`
}

const commandColumns = `
	id, project_id, project_slug, action, status, attempts, max_attempts,
	error, cancel_requested, requested_by, created_at, started_at, finished_at`

func scanCommand(row rowScanner) (Command, error) {
	var c Command
	err := row.Scan(
		&c.ID, &c.ProjectID, &c.ProjectSlug, &c.Action, &c.Status, &c.Attempts,
		&c.MaxAttempts, &c.Error, &c.CancelRequested, &c.RequestedBy,
		&c.CreatedAt, &c.StartedAt, &c.FinishedAt,
	)
	return c, err
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func lockProject(ctx context.Context, tx pgx.Tx, projectID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, projectID)
	return err
}

// cancelPendingDeployments cancels the deployments of a project that have not
// started yet and records why in their event log.
func cancelPendingDeployments(ctx context.Context, tx pgx.Tx, projectID, reason string) error {
	rows, err := tx.Query(ctx, `
		UPDATE deployments SET
			status = 'cancelled', phase = 'finalize', finished_at = now(),
			error = $2, lease_owner = '', lease_expires_at = NULL
		WHERE project_id = $1 AND status IN ('queued', 'awaiting_confirmation')
		RETURNING id`, projectID, reason)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `
			INSERT INTO deployment_events (deployment_id, level, phase, message)
			VALUES ($1, 'warn', 'finalize', $2)`, id, reason,
		); err != nil {
			return err
		}
	}
	return nil
}

// EnqueueCommand validates a pause, resume or restart request against the
// current project state, applies the desired state and queues the Docker work
// for the deployer, all in one transaction.
func (s *Store) EnqueueCommand(ctx context.Context, projectID string, action CommandAction, requestedBy *string) (Command, error) {
	switch action {
	case CommandPause, CommandResume, CommandRestart:
	default:
		return Command{}, fmt.Errorf("invalid runtime action %q", action)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Command{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := lockProject(ctx, tx, projectID); err != nil {
		return Command{}, err
	}

	var slug, state string
	if err := tx.QueryRow(ctx, `
		SELECT slug, runtime_state FROM projects
		WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, projectID,
	).Scan(&slug, &state); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Command{}, ErrProjectNotFound
		}
		return Command{}, err
	}

	var running bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM deployments WHERE project_id = $1 AND status = 'running')`,
		projectID,
	).Scan(&running); err != nil {
		return Command{}, err
	}

	switch action {
	case CommandPause:
		if state == "paused" {
			return Command{}, ErrAlreadyPaused
		}
		if running {
			return Command{}, ErrDeploymentRunning
		}
		if _, err := tx.Exec(ctx, `
			UPDATE projects SET runtime_state = 'paused', updated_at = now() WHERE id = $1`, projectID,
		); err != nil {
			return Command{}, err
		}
		if err := cancelPendingDeployments(ctx, tx, projectID, "Cancelled because the project was paused."); err != nil {
			return Command{}, err
		}
	case CommandResume:
		if state != "paused" {
			return Command{}, ErrNotPaused
		}
		if _, err := tx.Exec(ctx, `
			UPDATE projects SET runtime_state = 'running', updated_at = now() WHERE id = $1`, projectID,
		); err != nil {
			return Command{}, err
		}
	case CommandRestart:
		if state == "paused" {
			return Command{}, ErrProjectPaused
		}
		if running {
			return Command{}, ErrDeploymentRunning
		}
	}

	command, err := scanCommand(tx.QueryRow(ctx, `
		INSERT INTO project_commands (id, project_id, project_slug, action, max_attempts, requested_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING`+commandColumns,
		uuid.NewString(), projectID, slug, string(action), defaultCommandAttempts, requestedBy,
	))
	if err != nil {
		if isUniqueViolation(err) {
			return Command{}, ErrCommandInProgress
		}
		return Command{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Command{}, err
	}
	return command, nil
}

// DeleteProject soft-deletes the project row and queues the teardown of
// everything it left behind: containers, volumes, network, public routes and
// stored secrets. Both happen in one transaction so a deleted project always
// has a teardown pending.
func (s *Store) DeleteProject(ctx context.Context, projectID string, requestedBy *string) (Command, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Command{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := lockProject(ctx, tx, projectID); err != nil {
		return Command{}, err
	}

	var slug string
	if err := tx.QueryRow(ctx, `
		UPDATE projects SET deleted_at = now(), updated_at = now()
		WHERE id = $1 AND deleted_at IS NULL
		RETURNING slug`, projectID,
	).Scan(&slug); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Command{}, ErrProjectNotFound
		}
		return Command{}, err
	}

	// The source row holds the global (github_repo_id, branch) uniqueness that
	// keeps two live projects from tracking the same branch. A deleted project
	// must release it, otherwise the repository can never be linked again.
	if _, err := tx.Exec(ctx, `DELETE FROM project_sources WHERE project_id = $1`, projectID); err != nil {
		return Command{}, err
	}

	if err := cancelPendingDeployments(ctx, tx, projectID, "Cancelled because the project was deleted."); err != nil {
		return Command{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deployments SET cancel_requested = true
		WHERE project_id = $1 AND status = 'running'`, projectID,
	); err != nil {
		return Command{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE project_commands SET
			status = 'cancelled', finished_at = now(), error = 'project deleted'
		WHERE project_id = $1 AND status = 'queued' AND action <> 'teardown'`, projectID,
	); err != nil {
		return Command{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE project_commands SET cancel_requested = true
		WHERE project_id = $1 AND status = 'running' AND action <> 'teardown'`, projectID,
	); err != nil {
		return Command{}, err
	}
	// Database Studio jobs cannot continue against a deleted project. Running
	// workers notice the lost lease on their next heartbeat and stop psql.
	if _, err := tx.Exec(ctx, `
		UPDATE database_jobs SET
			status = 'failed', error = 'project deleted', finished_at = now(),
			lease_owner = '', lease_expires_at = NULL
		WHERE project_id = $1 AND status IN ('queued', 'running')`, projectID,
	); err != nil {
		return Command{}, err
	}

	command, err := scanCommand(tx.QueryRow(ctx, `
		INSERT INTO project_commands (id, project_id, project_slug, action, max_attempts, requested_by)
		VALUES ($1, $2, $3, 'teardown', $4, $5)
		RETURNING`+commandColumns,
		uuid.NewString(), projectID, slug, teardownCommandAttempts, requestedBy,
	))
	if err != nil {
		if isUniqueViolation(err) {
			return Command{}, ErrCommandInProgress
		}
		return Command{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Command{}, err
	}
	return command, nil
}

// LatestCommand returns the most recent runtime command of a project.
func (s *Store) LatestCommand(ctx context.Context, projectID string) (Command, error) {
	command, err := scanCommand(s.db.QueryRow(ctx, `
		SELECT`+commandColumns+`
		FROM project_commands
		WHERE project_id = $1
		ORDER BY created_at DESC
		LIMIT 1`, projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Command{}, ErrNotFound
	}
	return command, err
}

// reclaimExpiredCommands returns commands whose deployer stopped heartbeating
// to the queue. It runs in its own transaction so it never holds row locks
// while another transaction waits for a project lock.
func (s *Store) reclaimExpiredCommands(ctx context.Context) error {
	// Commands are idempotent, so an expired one goes back to the queue until
	// it runs out of attempts. A command cancelled by a project deletion (or
	// an explicit cancel request) is never requeued, even if its deployer is
	// gone and its lease expires.
	_, err := s.db.Exec(ctx, `
		UPDATE project_commands c SET
			status = CASE
				WHEN c.cancel_requested OR (p.deleted_at IS NOT NULL AND c.action <> 'teardown') THEN 'cancelled'
				WHEN c.attempts >= c.max_attempts THEN 'failed'
				ELSE 'queued'
			END,
			error = CASE
				WHEN p.deleted_at IS NOT NULL AND c.action <> 'teardown' THEN 'project deleted'
				WHEN c.cancel_requested THEN 'cancelled'
				ELSE 'deployer lease expired'
			END,
			finished_at = CASE
				WHEN c.cancel_requested
					OR (p.deleted_at IS NOT NULL AND c.action <> 'teardown')
					OR c.attempts >= c.max_attempts
				THEN now()
				ELSE NULL
			END,
			cancel_requested = false,
			lease_owner = '',
			lease_expires_at = NULL
		FROM projects p
		WHERE p.id = c.project_id
		  AND c.status = 'running'
		  AND c.lease_expires_at IS NOT NULL
		  AND c.lease_expires_at < now()`)
	return err
}

// LeaseCommand claims the next runnable command. Commands of a project are
// held back while one of its deployments is running, and teardown goes first.
func (s *Store) LeaseCommand(ctx context.Context, opts LeaseOptions) (Command, error) {
	if opts.Owner == "" {
		return Command{}, fmt.Errorf("lease owner is required")
	}
	if opts.TTL <= 0 {
		opts.TTL = 2 * time.Minute
	}
	if err := s.reclaimExpiredCommands(ctx); err != nil {
		return Command{}, err
	}

	// Candidate without locks; everything is re-checked under the project
	// lock below.
	var id, projectID string
	err := s.db.QueryRow(ctx, `
		SELECT c.id, c.project_id
		FROM project_commands c
		JOIN projects p ON p.id = c.project_id
		WHERE c.status = 'queued'
		  AND c.cancel_requested = false
		  AND c.run_after <= now()
		  AND (p.deleted_at IS NULL OR c.action = 'teardown')
		  AND NOT EXISTS (
		    SELECT 1 FROM project_commands r
		    WHERE r.project_id = c.project_id AND r.status = 'running'
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM deployments d
		    WHERE d.project_id = c.project_id AND d.status = 'running'
		  )
		ORDER BY (c.action = 'teardown') DESC, c.created_at ASC
		LIMIT 1`).Scan(&id, &projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Command{}, ErrNotFound
	}
	if err != nil {
		return Command{}, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Command{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Same project advisory lock as LeaseNext and the enqueue/delete
	// transactions, taken before any row lock so it cannot deadlock.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, projectID); err != nil {
		return Command{}, err
	}

	// Fresh statement snapshot after the lock: the previous lease's running
	// row is visible here.
	command, err := scanCommand(tx.QueryRow(ctx, `
		UPDATE project_commands c SET
			status = 'running',
			attempts = c.attempts + 1,
			lease_owner = $2,
			lease_expires_at = now() + make_interval(secs => $4),
			started_at = COALESCE(c.started_at, now()),
			error = ''
		WHERE c.id = $1
		  AND c.status = 'queued'
		  AND c.cancel_requested = false
		  AND c.run_after <= now()
		  AND EXISTS (
		    SELECT 1 FROM projects p
		    WHERE p.id = $3 AND (p.deleted_at IS NULL OR c.action = 'teardown')
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM project_commands r
		    WHERE r.project_id = $3 AND r.status = 'running' AND r.id <> $1
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM deployments d
		    WHERE d.project_id = $3 AND d.status = 'running'
		  )
		RETURNING`+commandColumns,
		id, opts.Owner, projectID, int(opts.TTL.Seconds()),
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Command{}, ErrNotFound
	}
	if err != nil {
		return Command{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Command{}, err
	}
	return command, nil
}

func (s *Store) HeartbeatCommand(ctx context.Context, id, owner string, ttl time.Duration) error {
	var cancelRequested bool
	err := s.db.QueryRow(ctx, `
		UPDATE project_commands
		SET lease_expires_at = now() + make_interval(secs => $3)
		WHERE id = $1 AND status = 'running' AND lease_owner = $2
		RETURNING cancel_requested`,
		id, owner, int(ttl.Seconds())).Scan(&cancelRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if cancelRequested {
		return ErrCommandCancelled
	}
	return nil
}

func (s *Store) CompleteCommand(ctx context.Context, id, owner string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE project_commands SET
			status = CASE WHEN cancel_requested THEN 'cancelled' ELSE 'succeeded' END,
			error = CASE WHEN cancel_requested THEN 'cancelled' ELSE '' END,
			finished_at = now(),
			cancel_requested = false,
			lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`, id, owner)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// MarkCommandCancelled finishes a running command whose cancellation was
// requested (for example because its project was deleted).
func (s *Store) MarkCommandCancelled(ctx context.Context, id, owner, message string) error {
	if len(message) > 4000 {
		message = message[:4000]
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE project_commands SET
			status = 'cancelled', error = $3, finished_at = now(),
			cancel_requested = false,
			lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, message)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// FailCommand records a failed attempt. The command goes back to the queue
// with a delay until it runs out of attempts, then it stays failed. If a
// cancellation arrived while it was running, it finishes as cancelled instead.
func (s *Store) FailCommand(ctx context.Context, id, owner, message string, retryIn time.Duration) error {
	if len(message) > 4000 {
		message = message[:4000]
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE project_commands SET
			status = CASE
				WHEN cancel_requested THEN 'cancelled'
				WHEN attempts >= max_attempts THEN 'failed'
				ELSE 'queued'
			END,
			error = CASE WHEN cancel_requested THEN 'cancelled' ELSE $3 END,
			run_after = now() + make_interval(secs => $4),
			finished_at = CASE
				WHEN cancel_requested OR attempts >= max_attempts THEN now()
				ELSE NULL
			END,
			cancel_requested = false,
			lease_owner = '',
			lease_expires_at = NULL
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, message, int(retryIn.Seconds()))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

// DeletedProjectSlug returns the slug of a soft-deleted project. The internal
// teardown endpoint uses it to refuse to touch projects that are still live.
func (s *Store) DeletedProjectSlug(ctx context.Context, projectID string) (string, error) {
	var slug string
	err := s.db.QueryRow(ctx, `
		SELECT slug FROM projects WHERE id = $1 AND deleted_at IS NOT NULL`, projectID,
	).Scan(&slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrProjectNotFound
	}
	return slug, err
}

// PurgeProjectSecrets removes every stored secret of a project: its current
// environment variables and the encrypted environment snapshots kept on past
// deployments for rollbacks.
func (s *Store) PurgeProjectSecrets(ctx context.Context, projectID string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM project_env_vars WHERE project_id = $1`, projectID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deployments SET env_snapshot_enc = NULL
		WHERE project_id = $1 AND env_snapshot_enc IS NOT NULL`, projectID,
	); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
