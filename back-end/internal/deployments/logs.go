package deployments

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxLogMessage = 4000

type DeploymentLog struct {
	ID           int64     `json:"id"`
	DeploymentID string    `json:"deployment_id"`
	Stream       string    `json:"stream"`
	Message      string    `json:"message"`
	CreatedAt    time.Time `json:"created_at"`
}

type ContainerLog struct {
	ID            int64     `json:"id"`
	ProjectID     string    `json:"project_id"`
	DeploymentID  *string   `json:"deployment_id,omitempty"`
	ContainerID   string    `json:"container_id"`
	ContainerName string    `json:"container_name"`
	Service       string    `json:"service"`
	Message       string    `json:"message"`
	LoggedAt      time.Time `json:"logged_at"`
}

func cleanLogMessage(message string) string {
	message = strings.TrimRight(message, "\r\n")
	if strings.TrimSpace(message) == "" {
		return ""
	}
	if len(message) > maxLogMessage {
		message = strings.ToValidUTF8(message[:maxLogMessage], "")
	}
	return message
}

// AddDeploymentLog appends one line of raw build output. It is separate from
// deployment_events: events are the small audit trail, logs are high volume.
func (s *Store) AddDeploymentLog(ctx context.Context, deploymentID, stream, message string) error {
	message = cleanLogMessage(message)
	if message == "" {
		return nil
	}
	if stream == "" {
		stream = "build"
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO deployment_logs (deployment_id, stream, message)
		VALUES ($1, $2, $3)`, deploymentID, stream, message)
	return err
}

func (s *Store) DeploymentLogs(ctx context.Context, deploymentID string, after int64, limit int) ([]DeploymentLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, deployment_id, stream, message, created_at
		FROM deployment_logs
		WHERE deployment_id = $1 AND id > $2
		ORDER BY id ASC
		LIMIT $3`, deploymentID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DeploymentLog, 0)
	for rows.Next() {
		var entry DeploymentLog
		if err := rows.Scan(&entry.ID, &entry.DeploymentID, &entry.Stream, &entry.Message, &entry.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func (s *Store) InsertContainerLogs(ctx context.Context, logs []ContainerLog) error {
	if len(logs) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, entry := range logs {
		message := cleanLogMessage(entry.Message)
		if message == "" {
			continue
		}
		batch.Queue(`
			INSERT INTO container_logs (
				project_id, deployment_id, container_id, container_name, service, message, logged_at
			)
			SELECT $1, $2, $3, $4, $5, $6, $7
			WHERE EXISTS (
				SELECT 1 FROM projects
				WHERE id = $1 AND deleted_at IS NULL
			)
			ON CONFLICT DO NOTHING`,
			entry.ProjectID, entry.DeploymentID, entry.ContainerID, entry.ContainerName,
			entry.Service, message, entry.LoggedAt)
	}
	return s.db.SendBatch(ctx, batch).Close()
}

func (s *Store) ContainerLogs(ctx context.Context, projectID, containerID string, after int64, limit int) ([]ContainerLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var rows pgx.Rows
	var err error
	if after <= 0 {
		// The first connection shows a bounded tail instead of replaying the
		// full retention window. Live lines then continue from the last id.
		rows, err = s.db.Query(ctx, `
			SELECT id, project_id, deployment_id, container_id, container_name, service, message, logged_at
			FROM (
				SELECT id, project_id, deployment_id, container_id, container_name, service, message, logged_at
				FROM container_logs
				WHERE project_id = $1
				  AND ($2 = '' OR container_id = $2)
				ORDER BY id DESC
				LIMIT $3
			) recent
			ORDER BY id ASC`, projectID, containerID, limit)
	} else {
		rows, err = s.db.Query(ctx, `
			SELECT id, project_id, deployment_id, container_id, container_name, service, message, logged_at
			FROM container_logs
			WHERE project_id = $1
			  AND id > $2
			  AND ($3 = '' OR container_id = $3)
			ORDER BY id ASC
			LIMIT $4`, projectID, after, containerID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ContainerLog, 0)
	for rows.Next() {
		var entry ContainerLog
		if err := rows.Scan(
			&entry.ID, &entry.ProjectID, &entry.DeploymentID, &entry.ContainerID,
			&entry.ContainerName, &entry.Service, &entry.Message, &entry.LoggedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

// LatestContainerLogTime tells the collector where to resume after a deployer
// restart. Docker only supports --since, so the last stored timestamp is the
// cursor that avoids replaying the whole container history.
func (s *Store) LatestContainerLogTime(ctx context.Context, containerID string) (time.Time, bool, error) {
	var loggedAt time.Time
	err := s.db.QueryRow(ctx, `
		SELECT logged_at
		FROM container_logs
		WHERE container_id = $1
		ORDER BY id DESC
		LIMIT 1`, containerID).Scan(&loggedAt)
	if err == pgx.ErrNoRows {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return loggedAt, true, nil
}

func (s *Store) PruneLogs(ctx context.Context, retentionDays int) (int64, int64, error) {
	if retentionDays <= 0 {
		return 0, 0, nil
	}
	buildTag, err := s.db.Exec(ctx, `
		DELETE FROM deployment_logs
		WHERE created_at < now() - make_interval(days => $1)`, retentionDays)
	if err != nil {
		return 0, 0, err
	}
	containerTag, err := s.db.Exec(ctx, `
		DELETE FROM container_logs
		WHERE created_at < now() - make_interval(days => $1)`, retentionDays)
	if err != nil {
		return buildTag.RowsAffected(), 0, err
	}
	return buildTag.RowsAffected(), containerTag.RowsAffected(), nil
}
