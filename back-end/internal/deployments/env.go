package deployments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrEnvNotFound = errors.New("environment variable not found")
)

// SetEnv stores an encrypted value. The revision is derived from the full set
// of variable names and ciphertexts so any change produces a new deployment
// environment revision without exposing values.
func (s *Store) SetEnv(ctx context.Context, projectID, name string, valueEnc []byte, userID *string) (EnvVar, error) {
	if len(valueEnc) == 0 {
		return EnvVar{}, fmt.Errorf("encrypted value is empty")
	}
	var out EnvVar
	err := s.db.QueryRow(ctx, `
		INSERT INTO project_env_vars (project_id, name, value_enc, revision, updated_by)
		VALUES ($1, $2, $3, gen_random_uuid(), $4)
		ON CONFLICT (project_id, name) DO UPDATE SET
			value_enc = EXCLUDED.value_enc,
			revision = gen_random_uuid(),
			updated_by = EXCLUDED.updated_by,
			updated_at = now()
		RETURNING name, revision::text, updated_by, updated_at`,
		projectID, name, valueEnc, userID,
	).Scan(&out.Name, &out.Revision, &out.UpdatedBy, &out.UpdatedAt)
	return out, err
}

type EnvItem struct {
	Name     string
	ValueEnc []byte
}

// SetEnvMany stores several encrypted values atomically, so a pasted .env
// file is applied entirely or not at all.
func (s *Store) SetEnvMany(ctx context.Context, projectID string, items []EnvItem, userID *string) ([]EnvVar, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	out := make([]EnvVar, 0, len(items))
	for _, item := range items {
		if len(item.ValueEnc) == 0 {
			return nil, fmt.Errorf("encrypted value for %s is empty", item.Name)
		}
		var v EnvVar
		if err := tx.QueryRow(ctx, `
			INSERT INTO project_env_vars (project_id, name, value_enc, revision, updated_by)
			VALUES ($1, $2, $3, gen_random_uuid(), $4)
			ON CONFLICT (project_id, name) DO UPDATE SET
				value_enc = EXCLUDED.value_enc,
				revision = gen_random_uuid(),
				updated_by = EXCLUDED.updated_by,
				updated_at = now()
			RETURNING name, revision::text, updated_by, updated_at`,
			projectID, item.Name, item.ValueEnc, userID,
		).Scan(&v.Name, &v.Revision, &v.UpdatedBy, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// EncryptedEnvValue returns the stored ciphertext of one variable.
func (s *Store) EncryptedEnvValue(ctx context.Context, projectID, name string) ([]byte, error) {
	var value []byte
	err := s.db.QueryRow(ctx, `
		SELECT value_enc FROM project_env_vars WHERE project_id = $1 AND name = $2`,
		projectID, name).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrEnvNotFound
	}
	return value, err
}

func (s *Store) DeleteEnv(ctx context.Context, projectID, name string) error {
	tag, err := s.db.Exec(ctx,
		`DELETE FROM project_env_vars WHERE project_id = $1 AND name = $2`, projectID, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrEnvNotFound
	}
	return nil
}

func (s *Store) ListEnv(ctx context.Context, projectID string) ([]EnvVar, error) {
	rows, err := s.db.Query(ctx, `
		SELECT name, revision::text, updated_by, updated_at
		FROM project_env_vars
		WHERE project_id = $1
		ORDER BY name`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EnvVar, 0)
	for rows.Next() {
		var v EnvVar
		if err := rows.Scan(&v.Name, &v.Revision, &v.UpdatedBy, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// EncryptedEnv returns the stored ciphertexts and a stable revision digest.
// The API decrypts values only when it hands them to a leased deployer.
func (s *Store) EncryptedEnv(ctx context.Context, projectID string) (map[string][]byte, string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT name, value_enc
		FROM project_env_vars
		WHERE project_id = $1
		ORDER BY name`, projectID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	values := make(map[string][]byte)
	names := make([]string, 0)
	for rows.Next() {
		var name string
		var value []byte
		if err := rows.Scan(&name, &value); err != nil {
			return nil, "", err
		}
		values[name] = value
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(values[name])
		h.Write([]byte{0})
	}
	return values, hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Store) SetEnvSnapshot(ctx context.Context, deploymentID string, encrypted []byte) error {
	_, err := s.db.Exec(ctx,
		`UPDATE deployments SET env_snapshot_enc = $2 WHERE id = $1`, deploymentID, encrypted)
	return err
}

func (s *Store) EnvSnapshot(ctx context.Context, deploymentID string) ([]byte, error) {
	var snapshot []byte
	err := s.db.QueryRow(ctx,
		`SELECT env_snapshot_enc FROM deployments WHERE id = $1`, deploymentID).Scan(&snapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return snapshot, err
}

func (s *Store) CopyEnvSnapshot(ctx context.Context, fromDeploymentID, toDeploymentID string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE deployments
		SET env_snapshot_enc = (
			SELECT env_snapshot_enc FROM deployments WHERE id = $1
		)
		WHERE id = $2`, fromDeploymentID, toDeploymentID)
	return err
}

// ConnectorStatus returns the deployer-reported connector state for an account.
func (s *Store) ConnectorStatus(ctx context.Context, accountID string) (ConnectorStatus, error) {
	var out ConnectorStatus
	err := s.db.QueryRow(ctx, `
		SELECT state, error, started_at
		FROM connector_instances
		WHERE account_id = $1`, accountID,
	).Scan(&out.State, &out.Error, &out.StartedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ConnectorStatus{}, nil
	}
	if err != nil {
		return ConnectorStatus{}, err
	}
	out.Running = out.State == "running"
	return out, nil
}

func (s *Store) UpsertConnector(ctx context.Context, accountID, containerID, containerName, state, message string, startedAt *time.Time) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO connector_instances
			(account_id, container_id, container_name, state, error, started_at, heartbeat_at)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (account_id) DO UPDATE SET
			container_id = EXCLUDED.container_id,
			container_name = EXCLUDED.container_name,
			state = EXCLUDED.state,
			error = EXCLUDED.error,
			started_at = COALESCE(EXCLUDED.started_at, connector_instances.started_at),
			heartbeat_at = now()`,
		accountID, containerID, containerName, state, message, startedAt)
	return err
}

func (s *Store) UpsertDeployer(ctx context.Context, id, hostname, version string) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO deployer_instances (id, hostname, version, started_at, heartbeat_at)
		VALUES ($1, $2, $3, now(), now())
		ON CONFLICT (id) DO UPDATE SET
			hostname = EXCLUDED.hostname,
			version = EXCLUDED.version,
			heartbeat_at = now()`,
		id, hostname, version)
	return err
}

func (s *Store) HeartbeatDeployer(ctx context.Context, id string, metadata any) error {
	raw, err := jsonMarshal(metadata)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE deployer_instances
		SET heartbeat_at = now(), metadata = $2::jsonb
		WHERE id = $1`, id, raw)
	return err
}

func (s *Store) DeployerOnline(ctx context.Context, within time.Duration) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM deployer_instances
			WHERE heartbeat_at > now() - make_interval(secs => $1)
		)`, int(within.Seconds())).Scan(&exists)
	return exists, err
}

func (s *Store) InsertContainerSamples(ctx context.Context, samples []ContainerSample) error {
	if len(samples) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, sample := range samples {
		scope := sample.Scope
		if scope == "" {
			scope = "project"
		}
		batch.Queue(`
			INSERT INTO container_samples (
				sampled_at, container_id, project_id, deployment_id, service,
				container_name, cpu_pct, mem_used_bytes, mem_limit_bytes,
				net_rx_bytes, net_tx_bytes, pids, status, health, restart_count, scope
			)
			SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16
			WHERE $3::uuid IS NULL
			   OR EXISTS (
				SELECT 1 FROM projects
				WHERE id = $3::uuid AND deleted_at IS NULL
			   )
			ON CONFLICT (sampled_at, container_id) DO NOTHING`,
			sample.SampledAt, sample.ContainerID, sample.ProjectID, sample.DeploymentID,
			sample.Service, sample.ContainerName, sample.CPUPercent,
			sample.MemUsedBytes, sample.MemLimitBytes, sample.NetRXBytes, sample.NetTXBytes,
			sample.PIDs, sample.Status, sample.Health, sample.RestartCount, scope)
	}
	return s.db.SendBatch(ctx, batch).Close()
}

func (s *Store) PruneContainerSamples(ctx context.Context, retentionDays int) (int64, error) {
	tag, err := s.db.Exec(ctx, `
		DELETE FROM container_samples
		WHERE sampled_at < now() - make_interval(days => $1)`, retentionDays)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *Store) LatestProjectContainers(ctx context.Context, projectID string) ([]ContainerRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT ON (container_id)
			sampled_at, container_id, container_name, service, deployment_id,
			cpu_pct, mem_used_bytes, mem_limit_bytes, net_rx_bytes, net_tx_bytes,
			pids, status, health, restart_count
		FROM container_samples
		WHERE project_id = $1
		  AND sampled_at = (SELECT max(sampled_at) FROM container_samples WHERE project_id = $1)
		  AND sampled_at > now() - interval '5 minutes'
		ORDER BY container_id, sampled_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ContainerRow, 0)
	for rows.Next() {
		var row ContainerRow
		if err := rows.Scan(
			&row.SampledAt, &row.ContainerID, &row.ContainerName, &row.Service,
			&row.DeploymentID, &row.CPUPercent, &row.MemUsedBytes, &row.MemLimitBytes,
			&row.NetRXBytes, &row.NetTXBytes, &row.PIDs, &row.Status,
			&row.Health, &row.RestartCount,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

type ContainerSummary struct {
	Containers int     `json:"containers"`
	Running    int     `json:"running"`
	CPUPercent float64 `json:"cpu_pct"`
	MemUsed    int64   `json:"mem_used_bytes"`
}

func (s *Store) ContainerSummary(ctx context.Context) (ContainerSummary, error) {
	var out ContainerSummary
	err := s.db.QueryRow(ctx, `
		WITH latest AS (
			SELECT container_id, status, cpu_pct, mem_used_bytes
			FROM container_samples
			WHERE scope = 'project'
			  AND sampled_at = (SELECT max(sampled_at) FROM container_samples WHERE scope = 'project')
			  AND sampled_at > now() - interval '5 minutes'
		)
		SELECT count(*)::int,
		       count(*) FILTER (WHERE status = 'running')::int,
		       COALESCE(sum(cpu_pct), 0),
		       COALESCE(sum(mem_used_bytes), 0)::bigint
		FROM latest`).Scan(&out.Containers, &out.Running, &out.CPUPercent, &out.MemUsed)
	return out, err
}

func (s *Store) ProjectContainerHistory(ctx context.Context, projectID string, hours int) ([]ContainerRow, error) {
	if hours < 1 || hours > 24*90 {
		hours = 24
	}
	rows, err := s.db.Query(ctx, `
		SELECT sampled_at, container_id, container_name, service, deployment_id,
		       cpu_pct, mem_used_bytes, mem_limit_bytes, net_rx_bytes, net_tx_bytes,
		       pids, status, health, restart_count
		FROM container_samples
		WHERE project_id = $1 AND sampled_at >= now() - make_interval(hours => $2)
		ORDER BY sampled_at ASC`, projectID, hours)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ContainerRow, 0)
	for rows.Next() {
		var row ContainerRow
		if err := rows.Scan(
			&row.SampledAt, &row.ContainerID, &row.ContainerName, &row.Service,
			&row.DeploymentID, &row.CPUPercent, &row.MemUsedBytes, &row.MemLimitBytes,
			&row.NetRXBytes, &row.NetTXBytes, &row.PIDs, &row.Status,
			&row.Health, &row.RestartCount,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func jsonMarshal(value any) (string, error) {
	if value == nil {
		return "{}", nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
