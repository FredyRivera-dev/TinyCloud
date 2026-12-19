package github

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	db *pgxpool.Pool
}

func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Store) GetApp(ctx context.Context) (App, error) {
	var app App
	var permissions, events []byte
	err := s.db.QueryRow(ctx, `
		SELECT app_id, slug, name, owner_login, owner_type, domain_id, public_url,
		       client_id, client_secret_enc, webhook_secret_enc, private_key_enc,
		       permissions, events, webhook_verified_at, created_at, updated_at
		FROM github_app WHERE id = 1`,
	).Scan(
		&app.AppID, &app.Slug, &app.Name, &app.OwnerLogin, &app.OwnerType,
		&app.DomainID, &app.PublicURL, &app.ClientID, &app.ClientSecretEnc,
		&app.WebhookSecretEnc, &app.PrivateKeyEnc, &permissions, &events,
		&app.WebhookVerifiedAt, &app.CreatedAt, &app.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, ErrNoApp
	}
	if err != nil {
		return App{}, err
	}
	app.Permissions = append(json.RawMessage(nil), permissions...)
	app.Events = append(json.RawMessage(nil), events...)
	return app, nil
}

func (s *Store) SaveApp(ctx context.Context, app App) error {
	permissions := "{}"
	if len(app.Permissions) > 0 {
		permissions = string(app.Permissions)
	}
	events := "[]"
	if len(app.Events) > 0 {
		events = string(app.Events)
	}
	tag, err := s.db.Exec(ctx, `
		INSERT INTO github_app
			(id, app_id, slug, name, owner_login, owner_type, domain_id, public_url,
			 client_id, client_secret_enc, webhook_secret_enc, private_key_enc,
			 permissions, events)
		VALUES (1, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13::jsonb)`,
		app.AppID, app.Slug, app.Name, app.OwnerLogin, app.OwnerType, app.DomainID,
		app.PublicURL, app.ClientID, app.ClientSecretEnc, app.WebhookSecretEnc,
		app.PrivateKeyEnc, permissions, events,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrAppExists
		}
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAppExists
	}
	return nil
}

func (s *Store) DeleteApp(ctx context.Context) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, query := range []string{
		`DELETE FROM project_sources`,
		`DELETE FROM github_repo_cache`,
		`DELETE FROM github_user_installations`,
		`DELETE FROM github_installations`,
		`DELETE FROM github_users`,
		`DELETE FROM github_manifest_states`,
		`DELETE FROM github_oauth_states`,
		`DELETE FROM github_webhook_deliveries`,
		`DELETE FROM github_app`,
	} {
		if _, err := tx.Exec(ctx, query); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) MarkWebhookVerified(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `UPDATE github_app SET webhook_verified_at = now(), updated_at = now() WHERE id = 1`)
	return err
}

func (s *Store) CreateManifestState(ctx context.Context, st ManifestState) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO github_manifest_states
			(state, user_id, domain_id, public_url, owner_type, owner_login, app_name, public, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		st.State, st.UserID, st.DomainID, st.PublicURL, st.OwnerType, st.OwnerLogin,
		st.AppName, st.Public, st.ExpiresAt,
	)
	return err
}

func (s *Store) ConsumeManifestState(ctx context.Context, state string) (ManifestState, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return ManifestState{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var st ManifestState
	err = tx.QueryRow(ctx, `
		DELETE FROM github_manifest_states WHERE state = $1
		RETURNING state, user_id, domain_id, public_url, owner_type, owner_login, app_name, public, expires_at`,
		state,
	).Scan(
		&st.State, &st.UserID, &st.DomainID, &st.PublicURL, &st.OwnerType,
		&st.OwnerLogin, &st.AppName, &st.Public, &st.ExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ManifestState{}, ErrInvalidState
	}
	if err != nil {
		return ManifestState{}, err
	}
	if time.Now().After(st.ExpiresAt) {
		return ManifestState{}, ErrInvalidState
	}
	if err := tx.Commit(ctx); err != nil {
		return ManifestState{}, err
	}
	return st, nil
}

func (s *Store) CreateOAuthState(ctx context.Context, st OAuthState) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO github_oauth_states (state, user_id, expires_at)
		VALUES ($1, $2, $3)`, st.State, st.UserID, st.ExpiresAt)
	return err
}

func (s *Store) ConsumeOAuthState(ctx context.Context, state string) (OAuthState, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return OAuthState{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var st OAuthState
	err = tx.QueryRow(ctx, `
		DELETE FROM github_oauth_states WHERE state = $1
		RETURNING state, user_id, expires_at`, state,
	).Scan(&st.State, &st.UserID, &st.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthState{}, ErrInvalidState
	}
	if err != nil {
		return OAuthState{}, err
	}
	if time.Now().After(st.ExpiresAt) {
		return OAuthState{}, ErrInvalidState
	}
	if err := tx.Commit(ctx); err != nil {
		return OAuthState{}, err
	}
	return st, nil
}

func (s *Store) UpsertInstallation(ctx context.Context, inst Installation) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO github_installations
			(installation_id, account_github_id, account_login, account_type,
			 repository_selection, suspended_at, deleted_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (installation_id) DO UPDATE SET
			account_github_id = EXCLUDED.account_github_id,
			account_login = EXCLUDED.account_login,
			account_type = EXCLUDED.account_type,
			repository_selection = EXCLUDED.repository_selection,
			suspended_at = EXCLUDED.suspended_at,
			deleted_at = EXCLUDED.deleted_at,
			updated_at = now()`,
		inst.InstallationID, inst.AccountGitHubID, inst.AccountLogin, inst.AccountType,
		inst.RepositorySelection, inst.SuspendedAt, inst.DeletedAt,
	)
	return err
}

func scanInstallation(row interface{ Scan(...any) error }) (Installation, error) {
	var inst Installation
	err := row.Scan(
		&inst.InstallationID, &inst.AccountGitHubID, &inst.AccountLogin,
		&inst.AccountType, &inst.RepositorySelection, &inst.SuspendedAt,
		&inst.DeletedAt, &inst.CreatedAt, &inst.UpdatedAt,
	)
	return inst, err
}

const installationSelect = `
	SELECT installation_id, account_github_id, account_login, account_type,
	       repository_selection, suspended_at, deleted_at, created_at, updated_at
	FROM github_installations`

func (s *Store) GetInstallation(ctx context.Context, installationID int64) (Installation, error) {
	inst, err := scanInstallation(s.db.QueryRow(ctx, installationSelect+` WHERE installation_id = $1`, installationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Installation{}, ErrNotFound
	}
	return inst, err
}

func (s *Store) ListInstallations(ctx context.Context) ([]Installation, error) {
	rows, err := s.db.Query(ctx, installationSelect+` ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Installation, 0)
	for rows.Next() {
		inst, err := scanInstallation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inst)
	}
	return out, rows.Err()
}

func (s *Store) ListUserInstallations(ctx context.Context, userID string) ([]Installation, error) {
	rows, err := s.db.Query(ctx, `
		SELECT i.installation_id, i.account_github_id, i.account_login, i.account_type,
		       i.repository_selection, i.suspended_at, i.deleted_at, i.created_at, i.updated_at
		FROM github_installations i
		JOIN github_user_installations ui ON ui.installation_id = i.installation_id
		WHERE ui.user_id = $1 AND i.deleted_at IS NULL
		ORDER BY i.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Installation, 0)
	for rows.Next() {
		inst, err := scanInstallation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inst)
	}
	return out, rows.Err()
}

func (s *Store) LinkUserInstallation(ctx context.Context, userID string, installationID int64) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO github_user_installations (user_id, installation_id)
		VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, userID, installationID)
	return err
}

func (s *Store) UserOwnsInstallation(ctx context.Context, userID string, installationID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM github_user_installations
			WHERE user_id = $1 AND installation_id = $2
		)`, userID, installationID,
	).Scan(&exists)
	return exists, err
}

func (s *Store) MarkInstallationDeleted(ctx context.Context, installationID int64) error {
	_, err := s.db.Exec(ctx, `
		UPDATE github_installations
		SET deleted_at = now(), updated_at = now()
		WHERE installation_id = $1`, installationID)
	return err
}

func (s *Store) SetInstallationSuspended(ctx context.Context, installationID int64, suspended bool) error {
	_, err := s.db.Exec(ctx, `
		UPDATE github_installations
		SET suspended_at = CASE WHEN $2 THEN now() ELSE NULL END,
		    updated_at = now()
		WHERE installation_id = $1`, installationID, suspended)
	return err
}

func (s *Store) UpdateInstallationSelection(ctx context.Context, installationID int64, selection string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE github_installations
		SET repository_selection = $2, updated_at = now()
		WHERE installation_id = $1`, installationID, selection)
	return err
}

func (s *Store) UpsertGitHubUser(ctx context.Context, userID string, githubUserID int64, login, avatarURL string) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO github_users (user_id, github_user_id, login, avatar_url)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET
			github_user_id = EXCLUDED.github_user_id,
			login = EXCLUDED.login,
			avatar_url = EXCLUDED.avatar_url,
			updated_at = now()`,
		userID, githubUserID, login, avatarURL,
	)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) GetGitHubUser(ctx context.Context, userID string) (GitHubUser, error) {
	var u GitHubUser
	err := s.db.QueryRow(ctx, `
		SELECT user_id, github_user_id, login, avatar_url, created_at, updated_at
		FROM github_users WHERE user_id = $1`, userID,
	).Scan(&u.UserID, &u.GitHubUserID, &u.Login, &u.AvatarURL, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return GitHubUser{}, ErrNotFound
	}
	return u, err
}

type RepoCache struct {
	InstallationID int64
	RepoID         int64
	FullName       string
	DefaultBranch  string
	Private        bool
	HasJSON        bool
	Config         json.RawMessage
	ConfigSHA      string
	CheckedAt      time.Time
}

func (s *Store) ListRepoCache(ctx context.Context, installationID int64) ([]RepoCache, error) {
	rows, err := s.db.Query(ctx, `
		SELECT installation_id, github_repo_id, full_name, default_branch, private,
		       has_json, config_json, config_sha, checked_at
		FROM github_repo_cache WHERE installation_id = $1`, installationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]RepoCache, 0)
	for rows.Next() {
		var c RepoCache
		var config []byte
		if err := rows.Scan(
			&c.InstallationID, &c.RepoID, &c.FullName, &c.DefaultBranch, &c.Private,
			&c.HasJSON, &config, &c.ConfigSHA, &c.CheckedAt,
		); err != nil {
			return nil, err
		}
		c.Config = append(json.RawMessage(nil), config...)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpsertRepoCache(ctx context.Context, c RepoCache) error {
	var config any
	if len(c.Config) > 0 {
		config = string(c.Config)
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO github_repo_cache
			(installation_id, github_repo_id, full_name, default_branch, private,
			 has_json, config_json, config_sha, checked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9)
		ON CONFLICT (installation_id, github_repo_id) DO UPDATE SET
			full_name = EXCLUDED.full_name,
			default_branch = EXCLUDED.default_branch,
			private = EXCLUDED.private,
			has_json = EXCLUDED.has_json,
			config_json = EXCLUDED.config_json,
			config_sha = EXCLUDED.config_sha,
			checked_at = EXCLUDED.checked_at`,
		c.InstallationID, c.RepoID, c.FullName, c.DefaultBranch, c.Private,
		c.HasJSON, config, c.ConfigSHA, c.CheckedAt,
	)
	return err
}

func (s *Store) DeleteRepoCacheByRepo(ctx context.Context, repoID int64) error {
	_, err := s.db.Exec(ctx, `DELETE FROM github_repo_cache WHERE github_repo_id = $1`, repoID)
	return err
}

func (s *Store) DeleteRepoCacheExcept(ctx context.Context, installationID int64, repoIDs []int64) error {
	if len(repoIDs) == 0 {
		_, err := s.db.Exec(ctx, `DELETE FROM github_repo_cache WHERE installation_id = $1`, installationID)
		return err
	}
	_, err := s.db.Exec(ctx, `
		DELETE FROM github_repo_cache
		WHERE installation_id = $1 AND NOT (github_repo_id = ANY($2))`, installationID, repoIDs)
	return err
}

func (s *Store) EligibleRepos(ctx context.Context, installationID int64, freshAfter time.Time) ([]Repo, error) {
	rows, err := s.db.Query(ctx, `
		SELECT github_repo_id, full_name, private, default_branch, config_json
		FROM github_repo_cache
		WHERE installation_id = $1 AND has_json = true AND config_json IS NOT NULL
		  AND checked_at >= $2
		ORDER BY lower(full_name)`, installationID, freshAfter)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Repo, 0)
	for rows.Next() {
		var repo Repo
		var config []byte
		if err := rows.Scan(&repo.RepoID, &repo.FullName, &repo.Private, &repo.DefaultBranch, &config); err != nil {
			return nil, err
		}
		repo.Config = append(json.RawMessage(nil), config...)
		out = append(out, repo)
	}
	return out, rows.Err()
}

func scanSource(row interface{ Scan(...any) error }) (ProjectSource, error) {
	var src ProjectSource
	var config []byte
	err := row.Scan(
		&src.ProjectID, &src.ProjectName, &src.InstallationID, &src.RepoID,
		&src.Repo, &src.Branch, &src.Status, &config, &src.ConfigSHA,
		&src.CreatedBy, &src.LastCheckedAt, &src.CreatedAt, &src.UpdatedAt,
	)
	src.Config = append(json.RawMessage(nil), config...)
	return src, err
}

const sourceSelect = `
	SELECT s.project_id, COALESCE(p.name, ''), s.installation_id, s.github_repo_id,
	       s.repo_full_name, s.branch, s.status, s.config_json, s.config_sha,
	       s.created_by, s.last_checked_at, s.created_at, s.updated_at
	FROM project_sources s
	LEFT JOIN projects p ON p.id = s.project_id`

func (s *Store) ProjectSource(ctx context.Context, projectID string) (ProjectSource, error) {
	src, err := scanSource(s.db.QueryRow(ctx, sourceSelect+` WHERE s.project_id = $1`, projectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectSource{}, ErrNotFound
	}
	return src, err
}

func (s *Store) CreateProjectSource(ctx context.Context, src ProjectSource) error {
	var config any
	if len(src.Config) > 0 {
		config = string(src.Config)
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO project_sources
			(project_id, installation_id, github_repo_id, repo_full_name, branch,
			 status, config_json, config_sha, created_by, last_checked_at)
		VALUES ($1, $2, $3, $4, $5, 'active', $6::jsonb, $7, $8, now())`,
		src.ProjectID, src.InstallationID, src.RepoID, src.Repo, src.Branch,
		config, src.ConfigSHA, src.CreatedBy,
	)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// UpsertProjectSource replaces the single source attached to a project. The
// unique (github_repo_id, branch) constraint still prevents two projects from
// tracking the same repository and branch.
func (s *Store) UpsertProjectSource(ctx context.Context, src ProjectSource) error {
	var config any
	if len(src.Config) > 0 {
		config = string(src.Config)
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO project_sources
			(project_id, installation_id, github_repo_id, repo_full_name, branch,
			 status, config_json, config_sha, created_by, last_checked_at)
		VALUES ($1, $2, $3, $4, $5, 'active', $6::jsonb, $7, $8, now())
		ON CONFLICT (project_id) DO UPDATE SET
			installation_id = EXCLUDED.installation_id,
			github_repo_id = EXCLUDED.github_repo_id,
			repo_full_name = EXCLUDED.repo_full_name,
			branch = EXCLUDED.branch,
			status = 'active',
			config_json = EXCLUDED.config_json,
			config_sha = EXCLUDED.config_sha,
			created_by = EXCLUDED.created_by,
			last_checked_at = now(),
			updated_at = now()`,
		src.ProjectID, src.InstallationID, src.RepoID, src.Repo, src.Branch,
		config, src.ConfigSHA, src.CreatedBy,
	)
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) DeleteProjectSource(ctx context.Context, projectID string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM project_sources WHERE project_id = $1`, projectID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SourceExistsForRepoBranch(ctx context.Context, repoID int64, branch, excludeProjectID string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM project_sources s
			JOIN projects p ON p.id = s.project_id
			WHERE s.github_repo_id = $1 AND s.branch = $2
			  AND s.project_id <> $3 AND p.deleted_at IS NULL
		)`, repoID, branch, excludeProjectID,
	).Scan(&exists)
	return exists, err
}

func (s *Store) UpdateSourceStatus(ctx context.Context, installationID int64, status string, repoIDs []int64) error {
	_, err := s.db.Exec(ctx, `
		UPDATE project_sources
		SET status = $2, updated_at = now()
		WHERE installation_id = $1
		  AND ($3::bigint[] IS NULL OR github_repo_id = ANY($3))`,
		installationID, status, repoIDs,
	)
	return err
}

func (s *Store) UpdateSourceStatusByRepo(ctx context.Context, repoID int64, status string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE project_sources SET status = $2, updated_at = now()
		WHERE github_repo_id = $1`, repoID, status)
	return err
}

func (s *Store) UpdateSourceRepoName(ctx context.Context, repoID int64, fullName string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE project_sources SET repo_full_name = $2, updated_at = now()
		WHERE github_repo_id = $1`, repoID, fullName)
	return err
}

func (s *Store) TouchSource(ctx context.Context, repoID int64, branch string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE project_sources SET last_checked_at = now(), updated_at = now()
		WHERE github_repo_id = $1 AND branch = $2`, repoID, branch)
	return err
}

func (s *Store) ListProjectSources(ctx context.Context) ([]ProjectSource, error) {
	rows, err := s.db.Query(ctx, sourceSelect+`
		WHERE p.deleted_at IS NULL
		ORDER BY s.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ProjectSource, 0)
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

// RecordDelivery claims a webhook delivery. A delivery that was never fully
// processed (for example because the process crashed or the deployment could
// not be queued) is reclaimed so GitHub's retry can finish it; a processed
// delivery is ignored.
func (s *Store) RecordDelivery(ctx context.Context, d Delivery) (bool, error) {
	var deliveryID string
	err := s.db.QueryRow(ctx, `
		INSERT INTO github_webhook_deliveries
			(delivery_id, event, action, installation_id, repo_id, ref, after_sha, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (delivery_id) DO UPDATE SET
			status = 'received',
			received_at = now()
		WHERE github_webhook_deliveries.status <> 'processed'
		RETURNING delivery_id`,
		d.DeliveryID, d.Event, d.Action, d.InstallationID, d.RepoID, d.Ref, d.AfterSHA, d.Status,
	).Scan(&deliveryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) SetDeliveryStatus(ctx context.Context, deliveryID, status string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE github_webhook_deliveries SET status = $2 WHERE delivery_id = $1`,
		deliveryID, status)
	return err
}

func (s *Store) DeleteDelivery(ctx context.Context, deliveryID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM github_webhook_deliveries WHERE delivery_id = $1`, deliveryID)
	return err
}

type DomainOption struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
}

func (s *Store) ListDomainOptions(ctx context.Context) ([]DomainOption, error) {
	rows, err := s.db.Query(ctx, `
		SELECT d.id, d.name, r.hostname
		FROM domains d
		JOIN domain_routes r ON r.domain_id = d.id AND r.kind = 'main'
		ORDER BY lower(r.hostname)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]DomainOption, 0)
	for rows.Next() {
		var d DomainOption
		if err := rows.Scan(&d.ID, &d.Name, &d.Hostname); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ListZoneNames(ctx context.Context) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT name FROM domains ORDER BY lower(name)`)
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

func (s *Store) CountMainDomains(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRow(ctx, `SELECT count(*)::int FROM domain_routes WHERE kind = 'main'`).Scan(&count)
	return count, err
}

func (s *Store) IsCanonicalDomain(ctx context.Context, domainID string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM github_app WHERE domain_id = $1)`, domainID,
	).Scan(&exists)
	return exists, err
}
