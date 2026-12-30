package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://tinycloud:tinycloud@localhost:5433/tinycloud?sslmode=disable")
	t.Setenv("JWT_SECRET", "0123456789abcdef")
	t.Setenv("ADMIN_EMAIL", "")
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("PG_POOL_MAX", "")
	t.Setenv("PG_POOL_MIN", "")
	t.Setenv("PG_POOL_MAX_LIFETIME", "")
	t.Setenv("PG_POOL_MAX_IDLE", "")
	t.Setenv("PG_POOL_HEALTH_PERIOD", "")
	t.Setenv("PG_CONNECT_TIMEOUT", "")
	t.Setenv("STATS_INTERVAL", "")
	t.Setenv("STATS_RETENTION_DAYS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DBPoolMax != defaultPoolMax {
		t.Fatalf("max conns = %d", cfg.DBPoolMax)
	}
	if cfg.DBPoolMin != defaultPoolMin {
		t.Fatalf("min conns = %d", cfg.DBPoolMin)
	}
	if cfg.StatsInterval <= 0 || cfg.StatsRetentionDays != 90 {
		t.Fatalf("unexpected stats config: %+v", cfg)
	}
}

func TestLoadRejectsInvalidPoolSizes(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://tinycloud:tinycloud@localhost:5433/tinycloud?sslmode=disable")
	t.Setenv("JWT_SECRET", "0123456789abcdef")
	t.Setenv("PG_POOL_MAX", "2")
	t.Setenv("PG_POOL_MIN", "5")

	if _, err := Load(); err == nil {
		t.Fatal("expected PG_POOL_MIN > PG_POOL_MAX to fail")
	}
}

func setBaseAPIEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://tinycloud:tinycloud@localhost:5433/tinycloud?sslmode=disable")
	t.Setenv("JWT_SECRET", "0123456789abcdef")
	t.Setenv("ADMIN_EMAIL", "")
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("BACKUP_ENABLED", "")
	t.Setenv("BACKUP_DIR", "")
	t.Setenv("BACKUP_INTERVAL", "")
	t.Setenv("BACKUP_RETENTION_DAYS", "")
	t.Setenv("BACKUP_S3_ENDPOINT", "")
	t.Setenv("BACKUP_S3_BUCKET", "")
	t.Setenv("BACKUP_S3_REGION", "")
	t.Setenv("BACKUP_S3_PREFIX", "")
	t.Setenv("BACKUP_S3_ACCESS_KEY_ID", "")
	t.Setenv("BACKUP_S3_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_REGION", "")
	t.Setenv("DEPLOYER_METRICS_URL", "")
}

func TestLoadBackupDefaultsAndOverrides(t *testing.T) {
	setBaseAPIEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Backup.Enabled {
		t.Fatal("backups must be disabled by default")
	}
	if cfg.Backup.Dir != defaultBackupDir || cfg.Backup.Interval != 24*time.Hour || cfg.Backup.RetentionDays != 14 {
		t.Fatalf("unexpected backup defaults: %+v", cfg.Backup)
	}
	if cfg.Backup.S3Enabled() {
		t.Fatal("S3 must be disabled by default")
	}

	t.Setenv("BACKUP_ENABLED", "true")
	t.Setenv("BACKUP_DIR", "/backups")
	t.Setenv("BACKUP_INTERVAL", "6h")
	t.Setenv("BACKUP_RETENTION_DAYS", "30")
	t.Setenv("BACKUP_S3_ENDPOINT", "https://account.r2.cloudflarestorage.com/")
	t.Setenv("BACKUP_S3_BUCKET", "bucket")
	t.Setenv("BACKUP_S3_REGION", "auto")
	t.Setenv("BACKUP_S3_PREFIX", "/tinycloud/")
	t.Setenv("BACKUP_S3_ACCESS_KEY_ID", "AK")
	t.Setenv("BACKUP_S3_SECRET_ACCESS_KEY", "SK")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load with backup config: %v", err)
	}
	if !cfg.Backup.Enabled || cfg.Backup.Dir != "/backups" || cfg.Backup.Interval != 6*time.Hour || cfg.Backup.RetentionDays != 30 {
		t.Fatalf("unexpected backup config: %+v", cfg.Backup)
	}
	if cfg.Backup.S3Endpoint != "https://account.r2.cloudflarestorage.com" || cfg.Backup.S3Prefix != "tinycloud" {
		t.Fatalf("unexpected S3 config: %+v", cfg.Backup)
	}
	if !cfg.Backup.S3Enabled() {
		t.Fatal("S3 should be enabled")
	}
}

func TestLoadBackupValidation(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"invalid-enabled", map[string]string{"BACKUP_ENABLED": "sometimes"}},
		{"interval-too-short", map[string]string{"BACKUP_INTERVAL": "30s"}},
		{"retention-zero", map[string]string{"BACKUP_RETENTION_DAYS": "0"}},
		{"partial-s3-creds", map[string]string{"BACKUP_S3_BUCKET": "bucket", "BACKUP_S3_ACCESS_KEY_ID": "AK"}},
		{"credentials-without-bucket", map[string]string{"BACKUP_S3_ACCESS_KEY_ID": "AK", "BACKUP_S3_SECRET_ACCESS_KEY": "SK"}},
		{"endpoint-without-bucket", map[string]string{"BACKUP_S3_ENDPOINT": "https://example.com"}},
		{"bad-endpoint", map[string]string{"BACKUP_S3_BUCKET": "bucket", "BACKUP_S3_ENDPOINT": "ftp://example.com", "BACKUP_S3_ACCESS_KEY_ID": "AK", "BACKUP_S3_SECRET_ACCESS_KEY": "SK"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setBaseAPIEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			if _, err := Load(); err == nil {
				t.Fatalf("expected config error for %s", tc.name)
			}
		})
	}
}

func TestLoadDeployerMetricsURL(t *testing.T) {
	setBaseAPIEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DeployerMetricsURL != "" {
		t.Fatalf("DeployerMetricsURL = %q, want empty", cfg.DeployerMetricsURL)
	}

	t.Setenv("DEPLOYER_METRICS_URL", "http://deployer:9091/metrics")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load with deployer metrics URL: %v", err)
	}
	if cfg.DeployerMetricsURL != "http://deployer:9091/metrics" {
		t.Fatalf("DeployerMetricsURL = %q", cfg.DeployerMetricsURL)
	}

	t.Setenv("DEPLOYER_METRICS_URL", "deployer:9091/metrics")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid DEPLOYER_METRICS_URL to fail")
	}
}

func TestLoadBackupOnlyNeedsDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://user:pass@db:5432/app")
	cfg, err := LoadBackup()
	if err != nil {
		t.Fatalf("LoadBackup: %v", err)
	}
	if cfg.DatabaseURL != "postgres://user:pass@db:5432/app" {
		t.Fatalf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.Dir != defaultBackupDir {
		t.Fatalf("Dir = %q, want %q", cfg.Dir, defaultBackupDir)
	}

	t.Setenv("DATABASE_URL", "")
	if _, err := LoadBackup(); err == nil {
		t.Fatal("LoadBackup requires DATABASE_URL")
	}
}
