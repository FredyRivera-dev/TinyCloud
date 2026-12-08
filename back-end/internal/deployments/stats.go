package deployments

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ProjectIDsBySlug maps active project slugs to ids. The deployer uses it to
// attach Docker volume labels to project samples without trusting the label as
// an id.
func (s *Store) ProjectIDsBySlug(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT slug, id FROM projects WHERE deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var slug, id string
		if err := rows.Scan(&slug, &id); err != nil {
			return nil, err
		}
		out[slug] = id
	}
	return out, rows.Err()
}

func (s *Store) InsertVolumeSamples(ctx context.Context, samples []VolumeSample) error {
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
			INSERT INTO volume_samples (
				sampled_at, scope, project_id, owner, volume_name, bytes
			)
			SELECT $1,$2,$3,$4,$5,$6
			WHERE $3::uuid IS NULL
			   OR EXISTS (
				SELECT 1 FROM projects
				WHERE id = $3::uuid AND deleted_at IS NULL
			   )
			ON CONFLICT (sampled_at, volume_name) DO NOTHING`,
			sample.SampledAt, scope, sample.ProjectID, sample.Owner, sample.VolumeName, sample.Bytes)
	}
	return s.db.SendBatch(ctx, batch).Close()
}

func (s *Store) PruneVolumeSamples(ctx context.Context, retentionDays int) (int64, error) {
	tag, err := s.db.Exec(ctx, `
		DELETE FROM volume_samples
		WHERE sampled_at < now() - make_interval(days => $1)`, retentionDays)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *Store) ProjectVolumeHistory(ctx context.Context, projectID string, hours int) ([]VolumeRow, error) {
	if hours < 1 || hours > 24*90 {
		hours = 24
	}
	rows, err := s.db.Query(ctx, `
		SELECT sampled_at, COALESCE(sum(bytes), 0)::bigint, count(*)::int
		FROM volume_samples
		WHERE project_id = $1 AND sampled_at >= now() - make_interval(hours => $2)
		GROUP BY sampled_at
		ORDER BY sampled_at ASC`, projectID, hours)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]VolumeRow, 0)
	for rows.Next() {
		var row VolumeRow
		if err := rows.Scan(&row.SampledAt, &row.Bytes, &row.Volumes); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func scanContainerRow(row rowScanner) (ContainerRow, error) {
	var out ContainerRow
	err := row.Scan(
		&out.SampledAt, &out.ContainerID, &out.ContainerName, &out.Service,
		&out.DeploymentID, &out.CPUPercent, &out.MemUsedBytes, &out.MemLimitBytes,
		&out.NetRXBytes, &out.NetTXBytes, &out.PIDs, &out.Status,
		&out.Health, &out.RestartCount,
	)
	return out, err
}

func (s *Store) LatestInfraContainers(ctx context.Context) ([]ContainerRow, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT ON (container_id)
			sampled_at, container_id, container_name, service, deployment_id,
			cpu_pct, mem_used_bytes, mem_limit_bytes, net_rx_bytes, net_tx_bytes,
			pids, status, health, restart_count
		FROM container_samples
		WHERE scope = 'infra'
		  AND sampled_at = (SELECT max(sampled_at) FROM container_samples WHERE scope = 'infra')
		  AND sampled_at > now() - interval '5 minutes'
		ORDER BY container_id, sampled_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ContainerRow, 0)
	for rows.Next() {
		row, err := scanContainerRow(rows)
		if err != nil {
			return nil, err
		}
		row.Scope = "infra"
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) LatestProjectUsage(ctx context.Context) ([]ProjectUsage, error) {
	rows, err := s.db.Query(ctx, `
		WITH latest_containers AS (
			SELECT project_id,
			       count(*)::int AS containers,
			       count(*) FILTER (WHERE status = 'running')::int AS running,
			       COALESCE(sum(cpu_pct), 0) AS cpu_pct,
			       COALESCE(sum(mem_used_bytes), 0)::bigint AS mem_used_bytes
			FROM container_samples
			WHERE scope = 'project'
			  AND sampled_at = (SELECT max(sampled_at) FROM container_samples WHERE scope = 'project')
			  AND sampled_at > now() - interval '5 minutes'
			GROUP BY project_id
		),
		latest_volumes AS (
			SELECT project_id, COALESCE(sum(bytes), 0)::bigint AS volume_bytes
			FROM volume_samples
			WHERE scope = 'project'
			  AND sampled_at = (SELECT max(sampled_at) FROM volume_samples WHERE scope = 'project')
			GROUP BY project_id
		)
		SELECT p.id, p.name, p.slug,
		       COALESCE(c.containers, 0),
		       COALESCE(c.running, 0),
		       COALESCE(c.cpu_pct, 0),
		       COALESCE(c.mem_used_bytes, 0),
		       COALESCE(v.volume_bytes, 0)
		FROM projects p
		LEFT JOIN latest_containers c ON c.project_id = p.id
		LEFT JOIN latest_volumes v ON v.project_id = p.id
		WHERE p.deleted_at IS NULL
		ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProjectUsage, 0)
	for rows.Next() {
		var row ProjectUsage
		if err := rows.Scan(
			&row.ProjectID, &row.ProjectName, &row.ProjectSlug,
			&row.Containers, &row.Running, &row.CPUPercent,
			&row.MemUsedBytes, &row.VolumeBytes,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) InfraVolumeUsage(ctx context.Context) (InfraVolumeUsage, error) {
	var out InfraVolumeUsage
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(sum(bytes), 0)::bigint, count(*)::int
		FROM volume_samples
		WHERE scope = 'infra'
		  AND sampled_at = (SELECT max(sampled_at) FROM volume_samples WHERE scope = 'infra')`,
	).Scan(&out.Bytes, &out.Volumes)
	return out, err
}

func (s *Store) InfraDailyUsage(ctx context.Context, days int, tz string) ([]DailyInfraUsage, error) {
	rows, err := s.db.Query(ctx, `
		WITH per_sample AS (
			SELECT (date_trunc('day', sampled_at AT TIME ZONE $1) AT TIME ZONE $1) AS day,
			       COALESCE(NULLIF(service, ''), container_name, 'container') AS service,
			       sampled_at,
			       sum(cpu_pct) AS cpu,
			       sum(mem_used_bytes) AS mem
			FROM container_samples
			WHERE scope = 'infra'
			  AND sampled_at >= now() - make_interval(days => $2)
			GROUP BY 1, 2, 3
		)
		SELECT day, service,
		       COALESCE(avg(cpu), 0),
		       COALESCE(max(cpu), 0),
		       (COALESCE(avg(mem), 0) / 1048576.0)::float8,
		       (COALESCE(max(mem), 0) / 1048576.0)::float8,
		       count(*)::int
		FROM per_sample
		GROUP BY day, service
		ORDER BY day ASC, service ASC`, tz, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DailyInfraUsage, 0)
	for rows.Next() {
		var row DailyInfraUsage
		if err := rows.Scan(
			&row.Day, &row.Service, &row.AvgCPUPct, &row.MaxCPUPct,
			&row.AvgMemUsedMB, &row.MaxMemUsedMB, &row.Samples,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) ProjectDailyUsage(ctx context.Context, days int, tz string) ([]DailyProjectUsage, error) {
	rows, err := s.db.Query(ctx, `
		WITH container_day AS (
			SELECT (date_trunc('day', sampled_at AT TIME ZONE $1) AT TIME ZONE $1) AS day,
			       project_id,
			       sampled_at,
			       sum(cpu_pct) AS cpu,
			       sum(mem_used_bytes) AS mem
			FROM container_samples
			WHERE scope = 'project' AND project_id IS NOT NULL
			  AND sampled_at >= now() - make_interval(days => $2)
			GROUP BY 1, 2, 3
		),
		container_daily AS (
			SELECT day, project_id,
			       avg(cpu) AS avg_cpu,
			       max(cpu) AS max_cpu,
			       avg(mem) AS avg_mem,
			       max(mem) AS max_mem,
			       count(*)::int AS samples
			FROM container_day
			GROUP BY day, project_id
		),
		volume_day AS (
			SELECT (date_trunc('day', sampled_at AT TIME ZONE $1) AT TIME ZONE $1) AS day,
			       project_id,
			       sampled_at,
			       sum(bytes) AS bytes
			FROM volume_samples
			WHERE scope = 'project' AND project_id IS NOT NULL
			  AND sampled_at >= now() - make_interval(days => $2)
			GROUP BY 1, 2, 3
		),
		volume_daily AS (
			SELECT day, project_id,
			       avg(bytes) AS avg_volume,
			       max(bytes) AS max_volume
			FROM volume_day
			GROUP BY day, project_id
		)
		SELECT COALESCE(c.day, v.day) AS day,
		       COALESCE(c.project_id, v.project_id) AS project_id,
		       p.name, p.slug,
		       COALESCE(c.avg_cpu, 0)::float8,
		       COALESCE(c.max_cpu, 0)::float8,
		       (COALESCE(c.avg_mem, 0) / 1048576.0)::float8,
		       (COALESCE(c.max_mem, 0) / 1048576.0)::float8,
		       COALESCE(v.avg_volume, 0)::float8,
		       COALESCE(v.max_volume, 0)::float8,
		       COALESCE(c.samples, 0)
		FROM container_daily c
		FULL JOIN volume_daily v ON c.day = v.day AND c.project_id = v.project_id
		JOIN projects p ON p.id = COALESCE(c.project_id, v.project_id)
		WHERE p.deleted_at IS NULL
		ORDER BY day ASC, p.name ASC`, tz, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DailyProjectUsage, 0)
	for rows.Next() {
		var row DailyProjectUsage
		if err := rows.Scan(
			&row.Day, &row.ProjectID, &row.ProjectName, &row.ProjectSlug,
			&row.AvgCPUPct, &row.MaxCPUPct, &row.AvgMemUsedMB, &row.MaxMemUsedMB,
			&row.AvgVolumeBytes, &row.MaxVolumeBytes, &row.Samples,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
