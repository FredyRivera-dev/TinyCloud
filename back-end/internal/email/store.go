package email

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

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

// Settings is the internal email configuration, including the encrypted key.
type Settings struct {
	Enabled          bool
	APIKeyEnc        []byte
	FromAddress      string
	FromName         string
	DomainID         *string
	ResendDomainID   string
	ResendDomainName string
	DomainStatus     string
	Records          []DomainRecord
	LastError        string
	LastCheckedAt    *time.Time
	NotifySince      time.Time
	UpdatedAt        time.Time
}

// SettingsView is the admin-facing shape. It never includes the API key.
type SettingsView struct {
	Enabled       bool           `json:"enabled"`
	APIKeySet     bool           `json:"api_key_set"`
	FromAddress   string         `json:"from_address"`
	FromName      string         `json:"from_name"`
	DomainID      *string        `json:"domain_id,omitempty"`
	DomainName    string         `json:"domain_name"`
	DomainStatus  string         `json:"domain_status"`
	Records       []DomainRecord `json:"records"`
	LastError     string         `json:"last_error"`
	LastCheckedAt *time.Time     `json:"last_checked_at,omitempty"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

func (s Settings) View() SettingsView {
	records := s.Records
	if records == nil {
		records = []DomainRecord{}
	}
	return SettingsView{
		Enabled:       s.Enabled,
		APIKeySet:     len(s.APIKeyEnc) > 0,
		FromAddress:   s.FromAddress,
		FromName:      s.FromName,
		DomainID:      s.DomainID,
		DomainName:    s.ResendDomainName,
		DomainStatus:  s.DomainStatus,
		Records:       records,
		LastError:     s.LastError,
		LastCheckedAt: s.LastCheckedAt,
		UpdatedAt:     s.UpdatedAt,
	}
}

const settingsSelect = `
	SELECT enabled, resend_api_key_enc, from_address, from_name, domain_id,
	       resend_domain_id, resend_domain_name, domain_status, records_json,
	       last_error, last_checked_at, notify_since, updated_at
	FROM email_settings WHERE id = 1`

func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	var settings Settings
	var records []byte
	err := s.db.QueryRow(ctx, settingsSelect).Scan(
		&settings.Enabled, &settings.APIKeyEnc, &settings.FromAddress, &settings.FromName,
		&settings.DomainID, &settings.ResendDomainID, &settings.ResendDomainName,
		&settings.DomainStatus, &records, &settings.LastError, &settings.LastCheckedAt,
		&settings.NotifySince, &settings.UpdatedAt,
	)
	if err != nil {
		return Settings{}, err
	}
	if len(records) > 0 {
		if err := json.Unmarshal(records, &settings.Records); err != nil {
			return Settings{}, err
		}
	}
	if settings.Records == nil {
		settings.Records = []DomainRecord{}
	}
	return settings, nil
}

type SettingsUpdate struct {
	Enabled     bool
	APIKeyEnc   []byte
	FromAddress string
	FromName    string
	UpdatedBy   *string
}

func (s *Store) SaveSettings(ctx context.Context, update SettingsUpdate) error {
	_, err := s.db.Exec(ctx, `
		UPDATE email_settings SET
			enabled = $1,
			resend_api_key_enc = CASE WHEN $2::bytea IS NULL THEN resend_api_key_enc ELSE $2 END,
			from_address = $3,
			from_name = $4,
			notify_since = CASE WHEN $1 AND NOT enabled THEN now() ELSE notify_since END,
			updated_by = $5,
			updated_at = now()
		WHERE id = 1`,
		update.Enabled, update.APIKeyEnc, update.FromAddress, update.FromName, update.UpdatedBy,
	)
	return err
}

func (s *Store) SetDomain(ctx context.Context, domainID *string, resendDomainID, resendDomainName, status string, records []DomainRecord, lastError string) error {
	if records == nil {
		records = []DomainRecord{}
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE email_settings SET
			domain_id = $1,
			resend_domain_id = $2,
			resend_domain_name = $3,
			domain_status = $4,
			records_json = $5::jsonb,
			last_error = $6,
			last_checked_at = now(),
			updated_at = now()
		WHERE id = 1`,
		domainID, resendDomainID, resendDomainName, status, string(raw), lastError,
	)
	return err
}

func (s *Store) SetDomainStatus(ctx context.Context, status string, records []DomainRecord, lastError string) error {
	if records == nil {
		records = []DomainRecord{}
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE email_settings SET
			domain_status = $1,
			records_json = $2::jsonb,
			last_error = $3,
			last_checked_at = now(),
			updated_at = now()
		WHERE id = 1`,
		status, string(raw), lastError,
	)
	return err
}

// FailedDeployment is the data a failure notification needs.
type FailedDeployment struct {
	ID          string
	ProjectID   string
	ProjectName string
	ProjectSlug string
	CommitSHA   string
	Branch      string
	Phase       string
	Error       string
	Trigger     string
	RequestedBy *string
	FinishedAt  time.Time
}

func (s *Store) FailedDeploymentsSince(ctx context.Context, since time.Time, limit int) ([]FailedDeployment, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(ctx, `
		SELECT d.id, d.project_id, p.name, p.slug, d.commit_sha, d.branch,
		       d.phase, d.error, d.trigger, d.requested_by, d.finished_at
		FROM deployments d
		JOIN projects p ON p.id = d.project_id
		WHERE d.status = 'failed'
		  AND d.finished_at IS NOT NULL
		  AND d.finished_at > $1
		ORDER BY d.finished_at ASC
		LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FailedDeployment, 0)
	for rows.Next() {
		var item FailedDeployment
		if err := rows.Scan(
			&item.ID, &item.ProjectID, &item.ProjectName, &item.ProjectSlug,
			&item.CommitSHA, &item.Branch, &item.Phase, &item.Error, &item.Trigger,
			&item.RequestedBy, &item.FinishedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// RecipientsForDeployment returns the project owners plus the user who
// requested the deployment, deduplicated, with a non-empty email.
func (s *Store) RecipientsForDeployment(ctx context.Context, projectID, requestedBy string) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT u.email
		FROM users u
		WHERE u.email <> ''
		  AND (
		    ($2 <> '' AND u.id::text = $2)
		    OR EXISTS (
		      SELECT 1 FROM project_members pm
		      WHERE pm.project_id = $1 AND pm.user_id = u.id AND pm.role = 'owner'
		    )
		  )
		ORDER BY u.email`, projectID, requestedBy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			return nil, err
		}
		out = append(out, address)
	}
	return out, rows.Err()
}

type OutboxItem struct {
	Kind           string
	DeploymentID   *string
	Recipient      string
	Subject        string
	BodyText       string
	BodyHTML       string
	IdempotencyKey string
}

// EnqueueEmails inserts notifications. The unique idempotency key makes a
// repeated notifier pass harmless.
func (s *Store) EnqueueEmails(ctx context.Context, items []OutboxItem) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, item := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO email_outbox
				(id, kind, deployment_id, recipient, subject, body_text, body_html, idempotency_key)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (idempotency_key) DO NOTHING`,
			uuid.NewString(), item.Kind, item.DeploymentID, item.Recipient,
			item.Subject, item.BodyText, item.BodyHTML, item.IdempotencyKey,
		); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) AdvanceNotifySince(ctx context.Context, at time.Time) error {
	_, err := s.db.Exec(ctx, `
		UPDATE email_settings SET notify_since = GREATEST(notify_since, $1) WHERE id = 1`, at)
	return err
}

type OutboxEmail struct {
	ID             string
	Recipient      string
	Subject        string
	BodyText       string
	BodyHTML       string
	IdempotencyKey string
	Attempts       int
	MaxAttempts    int
}

// LeaseEmails claims queued emails for sending. Expired sends are requeued
// first, and the owner token fences the previous sender out.
func (s *Store) LeaseEmails(ctx context.Context, owner string, ttl time.Duration, limit int) ([]OutboxEmail, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		UPDATE email_outbox SET
			status = CASE WHEN attempts >= max_attempts THEN 'failed' ELSE 'queued' END,
			error = 'sending lease expired',
			lease_owner = '',
			lease_expires_at = NULL
		WHERE status = 'sending'
		  AND lease_expires_at IS NOT NULL
		  AND lease_expires_at < now()`); err != nil {
		return nil, err
	}

	rows, err := tx.Query(ctx, `
		WITH picked AS (
			SELECT id FROM email_outbox
			WHERE status = 'queued' AND run_after <= now()
			ORDER BY created_at ASC
			FOR UPDATE SKIP LOCKED
			LIMIT $3
		)
		UPDATE email_outbox e SET
			status = 'sending',
			attempts = e.attempts + 1,
			lease_owner = $1,
			lease_expires_at = now() + make_interval(secs => $2)
		FROM picked
		WHERE e.id = picked.id
		RETURNING e.id, e.recipient, e.subject, e.body_text, e.body_html,
		          e.idempotency_key, e.attempts, e.max_attempts`,
		owner, int(ttl.Seconds()), limit)
	if err != nil {
		return nil, err
	}
	out := make([]OutboxEmail, 0, limit)
	for rows.Next() {
		var item OutboxEmail
		if err := rows.Scan(
			&item.ID, &item.Recipient, &item.Subject, &item.BodyText, &item.BodyHTML,
			&item.IdempotencyKey, &item.Attempts, &item.MaxAttempts,
		); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) CompleteEmail(ctx context.Context, id, owner string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE email_outbox SET
			status = 'sent', sent_at = now(), error = '',
			lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status = 'sending' AND lease_owner = $2`, id, owner)
	return err
}

func (s *Store) FailEmail(ctx context.Context, id, owner, message string) error {
	if len(message) > 4000 {
		message = message[:4000]
	}
	_, err := s.db.Exec(ctx, `
		UPDATE email_outbox SET
			status = CASE WHEN attempts >= max_attempts THEN 'failed' ELSE 'queued' END,
			error = $3,
			run_after = now() + interval '5 minutes',
			lease_owner = '', lease_expires_at = NULL
		WHERE id = $1 AND status = 'sending' AND lease_owner = $2`, id, owner, message)
	return err
}
