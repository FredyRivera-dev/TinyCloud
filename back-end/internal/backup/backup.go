// Package backup implements scheduled Postgres logical backups (pg_dump -Fc),
// local retention, optional S3-compatible uploads (AWS S3, Cloudflare R2,
// MinIO, ...) and restore from a dump file.
package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"tinycloud/backend/internal/config"
	"tinycloud/backend/internal/leader"
	"tinycloud/backend/internal/metrics"
)

const (
	backupFilePrefix       = "tinycloud-"
	backupFileSuffix       = ".dump"
	backupStampLayout      = "20060102T150405Z"
	backupCheckMaxInterval = 15 * time.Minute
)

var (
	// ErrNoBackups means the local backup directory has no dump files.
	ErrNoBackups      = errors.New("no local backups found")
	backupNamePattern = regexp.MustCompile(`^tinycloud-(\d{8}T\d{6}Z)\.dump$`)
)

// RemoteStore is the object-storage subset needed for backup uploads and
// retention. Keys are object keys relative to the configured bucket/prefix.
type RemoteStore interface {
	Upload(ctx context.Context, key, filePath string) error
	List(ctx context.Context, prefix string) ([]string, error)
	Delete(ctx context.Context, key string) error
	Download(ctx context.Context, key, destPath string) error
}

// Result describes one completed backup run.
type Result struct {
	FileName     string    `json:"file_name"`
	Path         string    `json:"path"`
	SizeBytes    int64     `json:"size_bytes"`
	CreatedAt    time.Time `json:"created_at"`
	RemoteKey    string    `json:"remote_key,omitempty"`
	PrunedLocal  int       `json:"pruned_local"`
	PrunedRemote int       `json:"pruned_remote"`
}

type runCommandFunc func(ctx context.Context, name string, args []string, env []string, stdout io.Writer) error

// Service performs backups, retention and restores.
type Service struct {
	cfg       config.BackupConfig
	logger    *slog.Logger
	metrics   *metrics.Metrics
	remote    RemoteStore
	now       func() time.Time
	run       runCommandFunc
	pgDump    string
	pgRestore string
}

// NewService validates the backup settings and prepares the optional remote
// store. It does not touch the database or filesystem.
func NewService(cfg config.BackupConfig, m *metrics.Metrics, logger *slog.Logger) (*Service, error) {
	if strings.TrimSpace(cfg.Dir) == "" {
		cfg.Dir = "/var/lib/tinycloud/backups"
	}
	if cfg.RetentionDays <= 0 {
		cfg.RetentionDays = 14
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 24 * time.Hour
	}
	if cfg.S3Prefix == "" {
		cfg.S3Prefix = "tinycloud"
	}
	if logger == nil {
		logger = slog.Default()
	}
	svc := &Service{
		cfg:       cfg,
		logger:    logger,
		metrics:   m,
		now:       time.Now,
		run:       runCommand,
		pgDump:    "pg_dump",
		pgRestore: "pg_restore",
	}
	if cfg.S3Enabled() {
		remote, err := NewS3Remote(cfg, nil)
		if err != nil {
			return nil, err
		}
		svc.remote = remote
	}
	return svc, nil
}

// RunScheduled checks for a due backup on startup and then periodically. Every
// tick is guarded by a Postgres advisory lock so multiple API replicas never
// run a scheduled backup at the same time.
func (s *Service) RunScheduled(ctx context.Context, pool *pgxpool.Pool) {
	if s == nil || !s.cfg.Enabled || pool == nil {
		return
	}
	tick := s.checkInterval()
	run := func(ctx context.Context) {
		result, ran, err := s.BackupIfDue(ctx)
		if err != nil {
			s.logger.Warn("postgres backup failed", "error", err)
			return
		}
		if !ran {
			return
		}
		s.logger.Info("postgres backup completed",
			"path", result.Path,
			"size_bytes", result.SizeBytes,
			"remote_key", result.RemoteKey,
			"pruned_local", result.PrunedLocal,
			"pruned_remote", result.PrunedRemote,
		)
	}
	leader.RunOnce(ctx, pool, leader.KeyBackups, s.logger, run)
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			leader.RunOnce(ctx, pool, leader.KeyBackups, s.logger, run)
		}
	}
}

func (s *Service) checkInterval() time.Duration {
	interval := s.cfg.Interval
	if interval <= 0 {
		interval = time.Hour
	}
	if interval > backupCheckMaxInterval {
		interval = backupCheckMaxInterval
	}
	if interval < time.Minute {
		interval = time.Minute
	}
	return interval
}

// BackupIfDue creates a backup only when the newest local backup is older than
// the configured interval (or when there is no local backup yet).
func (s *Service) BackupIfDue(ctx context.Context) (Result, bool, error) {
	latest, ok, err := s.latestBackupTime()
	if err != nil {
		return Result{}, false, err
	}
	now := s.now().UTC()
	if ok && now.Sub(latest) < s.cfg.Interval {
		return Result{}, false, nil
	}
	result, err := s.Backup(ctx)
	return result, true, err
}

// Backup runs pg_dump in custom format into the backup directory, uploads it
// to the configured remote when present, and prunes expired backups.
func (s *Service) Backup(ctx context.Context) (result Result, err error) {
	started := time.Now()
	defer func() {
		s.metrics.ObserveBackup(err, time.Since(started))
	}()

	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return result, fmt.Errorf("create backup directory: %w", err)
	}
	now := s.now().UTC()
	filename := uniqueBackupFilename(s.cfg.Dir, now)
	finalPath := filepath.Join(s.cfg.Dir, filename)

	env, err := pgEnvironment(s.cfg.DatabaseURL)
	if err != nil {
		return result, err
	}
	tmp, err := os.CreateTemp(s.cfg.Dir, ".tinycloud-backup-*.partial")
	if err != nil {
		return result, fmt.Errorf("create temporary backup file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return result, fmt.Errorf("set backup permissions: %w", err)
	}

	if err := s.run(ctx, s.pgDump, []string{"--format=custom", "--no-owner", "--no-privileges"}, env, tmp); err != nil {
		_ = tmp.Close()
		return result, fmt.Errorf("pg_dump: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return result, fmt.Errorf("sync backup file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return result, fmt.Errorf("close backup file: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return result, fmt.Errorf("commit backup file: %w", err)
	}
	cleanupTmp = false
	if err := os.Chmod(finalPath, 0o600); err != nil {
		return result, fmt.Errorf("set backup permissions: %w", err)
	}
	info, err := os.Stat(finalPath)
	if err != nil {
		return result, fmt.Errorf("stat backup file: %w", err)
	}
	result = Result{
		FileName:  filename,
		Path:      finalPath,
		SizeBytes: info.Size(),
		CreatedAt: now,
	}

	var uploadErr error
	if s.remote != nil {
		key := s.remoteKey(filename)
		if err := s.remote.Upload(ctx, key, finalPath); err != nil {
			uploadErr = fmt.Errorf("upload backup to %s: %w", key, err)
		} else {
			result.RemoteKey = key
		}
	}

	prunedLocal, prunedRemote, pruneErr := s.prune(ctx, now, filename)
	result.PrunedLocal = prunedLocal
	result.PrunedRemote = prunedRemote
	if uploadErr != nil {
		return result, uploadErr
	}
	if pruneErr != nil {
		return result, pruneErr
	}
	return result, nil
}

// prune removes local and remote backups older than RetentionDays. Cleanup
// errors are returned for the local directory and logged for the remote store
// so a transient remote listing failure does not turn a completed backup into
// a failure.
func (s *Service) prune(ctx context.Context, now time.Time, keepName string) (int, int, error) {
	cutoff := now.AddDate(0, 0, -s.cfg.RetentionDays)
	entries, err := os.ReadDir(s.cfg.Dir)
	if err != nil {
		return 0, 0, fmt.Errorf("list backup directory: %w", err)
	}
	localPruned := 0
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() == keepName {
			continue
		}
		stamp, ok := parseBackupName(entry.Name())
		if !ok || !stamp.Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(s.cfg.Dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return localPruned, 0, fmt.Errorf("remove expired backup %s: %w", entry.Name(), err)
		}
		localPruned++
	}

	remotePruned := 0
	if s.remote != nil {
		keys, err := s.remote.List(ctx, s.remotePrefix())
		if err != nil {
			s.logger.Warn("backup remote retention failed", "error", err)
			return localPruned, 0, nil
		}
		for _, key := range keys {
			stamp, ok := parseBackupName(path.Base(key))
			if !ok || !stamp.Before(cutoff) {
				continue
			}
			if err := s.remote.Delete(ctx, key); err != nil {
				s.logger.Warn("could not delete expired remote backup", "key", key, "error", err)
				continue
			}
			remotePruned++
		}
	}
	return localPruned, remotePruned, nil
}

// Restore restores a backup into the configured database. A relative path that
// does not exist as-is is resolved inside the backup directory. An empty path
// restores the newest local backup.
func (s *Service) Restore(ctx context.Context, backupPath string) error {
	resolved, err := s.resolveBackupPath(backupPath)
	if err != nil {
		return err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("backup path %s is a directory", resolved)
	}
	env, err := pgEnvironment(s.cfg.DatabaseURL)
	if err != nil {
		return err
	}
	// pg_restore requires an explicit database name even when libpq has
	// PGDATABASE in the environment. The password stays in PG* variables.
	database := envValue(env, "PGDATABASE")
	if database == "" {
		database = envValue(env, "PGUSER")
	}
	if database == "" {
		return fmt.Errorf("DATABASE_URL must include a database name")
	}
	args := []string{
		"--clean",
		"--if-exists",
		"--no-owner",
		"--no-privileges",
		"--single-transaction",
		"--dbname",
		database,
		resolved,
	}
	if err := s.run(ctx, s.pgRestore, args, env, io.Discard); err != nil {
		return fmt.Errorf("pg_restore: %w", err)
	}
	return nil
}

// RestoreRemote downloads a remote backup object and restores it. A key
// without a slash is treated as a file name under the configured prefix.
func (s *Service) RestoreRemote(ctx context.Context, key string) error {
	if s.remote == nil {
		return errors.New("S3 backup storage is not configured")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("remote backup key is required")
	}
	if !strings.Contains(key, "/") {
		key = s.remoteKey(key)
	}
	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	tmp, err := os.CreateTemp(s.cfg.Dir, ".tinycloud-restore-*.dump")
	if err != nil {
		return fmt.Errorf("create temporary restore file: %w", err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)
	if err := s.remote.Download(ctx, key, tmpPath); err != nil {
		return fmt.Errorf("download remote backup %s: %w", key, err)
	}
	return s.Restore(ctx, tmpPath)
}

// LatestBackupPath returns the path of the newest local backup.
func (s *Service) LatestBackupPath() (string, error) {
	return s.latestBackupPath()
}

func (s *Service) latestBackupPath() (string, error) {
	entries, err := os.ReadDir(s.cfg.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrNoBackups
		}
		return "", fmt.Errorf("list backup directory: %w", err)
	}
	var newestName string
	var newestTime time.Time
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		stamp, ok := parseBackupName(entry.Name())
		if !ok {
			continue
		}
		if newestName == "" || stamp.After(newestTime) || (stamp.Equal(newestTime) && entry.Name() > newestName) {
			newestName = entry.Name()
			newestTime = stamp
		}
	}
	if newestName == "" {
		return "", ErrNoBackups
	}
	return filepath.Join(s.cfg.Dir, newestName), nil
}

func (s *Service) latestBackupTime() (time.Time, bool, error) {
	filePath, err := s.latestBackupPath()
	if errors.Is(err, ErrNoBackups) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	stamp, ok := parseBackupName(filepath.Base(filePath))
	if !ok {
		return time.Time{}, false, nil
	}
	return stamp, true, nil
}

func (s *Service) resolveBackupPath(backupPath string) (string, error) {
	value := strings.TrimSpace(backupPath)
	if value == "" {
		return s.latestBackupPath()
	}
	if _, err := os.Stat(value); err == nil {
		return value, nil
	}
	if !filepath.IsAbs(value) {
		candidate := filepath.Join(s.cfg.Dir, value)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	if _, err := os.Stat(value); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("backup %s not found", value)
		}
		return "", err
	}
	return value, nil
}

func (s *Service) remotePrefix() string {
	prefix := strings.Trim(strings.TrimSpace(s.cfg.S3Prefix), "/")
	if prefix == "" {
		return ""
	}
	return prefix + "/"
}

func (s *Service) remoteKey(filename string) string {
	return s.remotePrefix() + filename
}

func uniqueBackupFilename(dir string, now time.Time) string {
	stamp := now.UTC().Truncate(time.Second)
	for {
		name := backupFilePrefix + stamp.Format(backupStampLayout) + backupFileSuffix
		if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
			return name
		}
		stamp = stamp.Add(time.Second)
	}
}

func parseBackupName(name string) (time.Time, bool) {
	match := backupNamePattern.FindStringSubmatch(name)
	if len(match) != 2 {
		return time.Time{}, false
	}
	stamp, err := time.Parse(backupStampLayout, match[1])
	if err != nil {
		return time.Time{}, false
	}
	return stamp, true
}
