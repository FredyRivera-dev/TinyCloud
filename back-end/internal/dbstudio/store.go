package dbstudio

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound  = errors.New("database job not found")
	ErrLeaseLost = errors.New("database job lease was lost")
)

type JobStatus string

const (
	JobQueued    JobStatus = "queued"
	JobRunning   JobStatus = "running"
	JobSucceeded JobStatus = "succeeded"
	JobFailed    JobStatus = "failed"
)

// Job is one unit of SQL work executed by the deployer inside a project
// database container.
type Job struct {
	ID         string          `json:"id"`
	ProjectID  string          `json:"project_id"`
	Service    string          `json:"service"`
	Kind       string          `json:"kind"`
	Status     JobStatus       `json:"status"`
	Attempts   int             `json:"attempts"`
	Error      string          `json:"error,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	DurationMS int             `json:"duration_ms"`
	CreatedAt  time.Time       `json:"created_at"`
	StartedAt  *time.Time      `json:"started_at,omitempty"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`

	sql string
}

type EnqueueParams struct {
	ProjectID   string
	Service     string
	Kind        string
	SQL         string
	RequestedBy *string
}

type Store struct {
	db *pgxpool.Pool
}

func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Pool exposes the underlying connection pool for singleton background loops.
func (s *Store) Pool() *pgxpool.Pool {
	return s.db
}

func (s *Store) Enqueue(ctx context.Context, params EnqueueParams) (Job, error) {
	job := Job{
		ID:        uuid.NewString(),
		ProjectID: params.ProjectID,
		Service:   params.Service,
		Kind:      params.Kind,
		Status:    JobQueued,
	}
	err := s.db.QueryRow(ctx, `
		INSERT INTO database_jobs (id, project_id, service, kind, sql, requested_by)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at`,
		job.ID, params.ProjectID, params.Service, params.Kind, params.SQL, params.RequestedBy,
	).Scan(&job.CreatedAt)
	if err != nil {
		return Job{}, err
	}
	job.sql = params.SQL
	return job, nil
}

// Lease moves the next queued job to running and returns it. Jobs whose
// deployer disappeared are returned to the queue until they run out of
// attempts.
func (s *Store) Lease(ctx context.Context, owner string, ttl time.Duration) (Job, error) {
	if owner == "" {
		return Job{}, errors.New("lease owner is required")
	}
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	// Reclaim expired leases in their own statement so the transition still
	// commits when there is no queued work to hand out right now.
	if _, err := s.db.Exec(ctx, `
		UPDATE database_jobs SET
			status = CASE WHEN attempts >= max_attempts THEN 'failed' ELSE 'queued' END,
			error = 'deployer lease expired',
			finished_at = CASE WHEN attempts >= max_attempts THEN now() ELSE NULL END,
			lease_owner = '',
			lease_expires_at = NULL
		WHERE status = 'running' AND lease_expires_at IS NOT NULL AND lease_expires_at < now()`,
	); err != nil {
		return Job{}, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var job Job
	err = tx.QueryRow(ctx, `
		UPDATE database_jobs SET
			status = 'running',
			attempts = attempts + 1,
			started_at = now(),
			lease_owner = $1,
			lease_expires_at = now() + make_interval(secs => $2)
		WHERE id = (
			SELECT id FROM database_jobs
			WHERE status = 'queued' AND run_after <= now()
			ORDER BY created_at ASC
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING id, project_id, service, kind, status, attempts, error, result,
			duration_ms, created_at, started_at, finished_at, sql`,
		owner, int(ttl.Seconds()),
	).Scan(
		&job.ID, &job.ProjectID, &job.Service, &job.Kind, &job.Status, &job.Attempts,
		&job.Error, &job.Result, &job.DurationMS, &job.CreatedAt, &job.StartedAt,
		&job.FinishedAt, &job.sql,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Job{}, err
	}
	return job, nil
}

// Statement returns the SQL carried by a leased job. It stays out of the JSON
// representation because jobs are polled by the user who created them and the
// statement is not needed to render the result.
func (j Job) Statement() string { return j.sql }

func (s *Store) Heartbeat(ctx context.Context, id, owner string, ttl time.Duration) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE database_jobs
		SET lease_expires_at = now() + make_interval(secs => $3)
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, int(ttl.Seconds()))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) Complete(ctx context.Context, id, owner string, result []byte, durationMS int) error {
	if !json.Valid(result) {
		result = []byte(`{"error":"invalid result"}`)
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE database_jobs SET
			status = 'succeeded', result = $3::jsonb, error = '',
			duration_ms = $4, finished_at = now(),
			lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status = 'running' AND lease_owner = $2`,
		id, owner, string(result), durationMS)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *Store) Fail(ctx context.Context, id, owner, message string) error {
	if len(message) > 4000 {
		message = message[:4000]
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE database_jobs SET
			status = 'failed', error = $3, finished_at = now(),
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

func (s *Store) Get(ctx context.Context, projectID, id string) (Job, error) {
	var job Job
	err := s.db.QueryRow(ctx, `
		SELECT id, project_id, service, kind, status, attempts, error, result,
			duration_ms, created_at, started_at, finished_at
		FROM database_jobs
		WHERE id = $1 AND project_id = $2`,
		id, projectID,
	).Scan(
		&job.ID, &job.ProjectID, &job.Service, &job.Kind, &job.Status, &job.Attempts,
		&job.Error, &job.Result, &job.DurationMS, &job.CreatedAt, &job.StartedAt,
		&job.FinishedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return job, err
}

// Cleanup removes finished jobs after they stop being useful. Results are
// large, and the history of a query belongs in the audit log, not here.
func (s *Store) Cleanup(ctx context.Context, olderThan time.Duration) error {
	if olderThan <= 0 {
		olderThan = time.Hour
	}
	_, err := s.db.Exec(ctx, `
		DELETE FROM database_jobs
		WHERE status IN ('succeeded','failed')
		  AND finished_at IS NOT NULL
		  AND finished_at < now() - make_interval(secs => $1)`,
		int(olderThan.Seconds()))
	return err
}

// --- Saved queries ---

type SavedQuery struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Name      string    `json:"name"`
	SQL       string    `json:"sql"`
	CreatedBy *string   `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Store) ListSavedQueries(ctx context.Context, projectID, userID string) ([]SavedQuery, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, project_id, name, sql, created_by, created_at, updated_at
		FROM database_saved_queries
		WHERE project_id = $1 AND created_by = $2
		ORDER BY updated_at DESC`, projectID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SavedQuery, 0)
	for rows.Next() {
		var query SavedQuery
		if err := rows.Scan(&query.ID, &query.ProjectID, &query.Name, &query.SQL,
			&query.CreatedBy, &query.CreatedAt, &query.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, query)
	}
	return out, rows.Err()
}

func (s *Store) CreateSavedQuery(ctx context.Context, projectID, userID, name, sql string) (SavedQuery, error) {
	query := SavedQuery{
		ID:        uuid.NewString(),
		ProjectID: projectID,
		Name:      name,
		SQL:       sql,
		CreatedBy: &userID,
	}
	err := s.db.QueryRow(ctx, `
		INSERT INTO database_saved_queries (id, project_id, name, sql, created_by)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING created_at, updated_at`,
		query.ID, projectID, name, sql, userID,
	).Scan(&query.CreatedAt, &query.UpdatedAt)
	return query, err
}

func (s *Store) UpdateSavedQuery(ctx context.Context, projectID, userID, id, name, sql string) (SavedQuery, error) {
	var query SavedQuery
	err := s.db.QueryRow(ctx, `
		UPDATE database_saved_queries SET name = $4, sql = $5, updated_at = now()
		WHERE id = $1 AND project_id = $2 AND created_by = $3
		RETURNING id, project_id, name, sql, created_by, created_at, updated_at`,
		id, projectID, userID, name, sql,
	).Scan(&query.ID, &query.ProjectID, &query.Name, &query.SQL,
		&query.CreatedBy, &query.CreatedAt, &query.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SavedQuery{}, ErrNotFound
	}
	return query, err
}

func (s *Store) DeleteSavedQuery(ctx context.Context, projectID, userID, id string) error {
	tag, err := s.db.Exec(ctx, `
		DELETE FROM database_saved_queries
		WHERE id = $1 AND project_id = $2 AND created_by = $3`,
		id, projectID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
