package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPoolMax            = 10
	defaultPoolMin            = 2
	defaultPoolMaxLifetime    = 30 * time.Minute
	defaultPoolMaxIdle        = 5 * time.Minute
	defaultPoolHealthPeriod   = 30 * time.Second
	defaultPoolConnectTimeout = 10 * time.Second

	defaultBackupDir           = "/var/lib/tinycloud/backups"
	defaultBackupInterval      = 24 * time.Hour
	defaultBackupRetentionDays = 14
)

// BackupConfig controls scheduled Postgres logical backups and the optional
// S3-compatible remote copy (AWS S3, Cloudflare R2, MinIO, ...).
type BackupConfig struct {
	DatabaseURL   string
	Enabled       bool
	Dir           string
	Interval      time.Duration
	RetentionDays int
	S3Endpoint    string
	S3Bucket      string
	S3Region      string
	S3Prefix      string
	S3AccessKeyID string
	S3SecretKey   string
}

// S3Enabled reports whether a remote bucket is configured.
func (c BackupConfig) S3Enabled() bool {
	return strings.TrimSpace(c.S3Bucket) != ""
}

// Config holds every runtime setting for the API. Everything is environment
// driven so the same binary works locally, in docker compose and in a managed
// host.
type Config struct {
	Host               string
	Port               string
	DatabaseURL        string
	Backup             BackupConfig
	JWTSecret          string
	JWTExpiry          time.Duration
	CORSOrigins        []string
	AdminEmail         string
	AdminUsername      string
	AdminDisplayName   string
	AdminPassword      string
	StatsInterval      time.Duration
	StatsRetentionDays int
	HostProc           string
	HostRoot           string

	// Release identity and update checks. Version is written by the full
	// installer and is "dev" for source builds. InstallerURL points at the
	// public installer Worker that publishes release metadata.
	Version      string
	InstallerURL string

	// Email notifications. PublicURL is the browser URL of this instance, used
	// in notification links; when empty the main domain linked in Domains is
	// used. ResendAPIBaseURL is overridable for tests.
	PublicURL        string
	ResendAPIBaseURL string

	// Cloudflare domain linking. EncryptionKey is optional: when empty the API
	// derives a key from JWT_SECRET and logs a warning.
	EncryptionKey            string
	DomainMainTarget         string
	TunnelName               string
	ConnectorIngressNetwork  string
	ConnectorPlatformNetwork string
	CloudflareAPIBaseURL     string
	GitHubAPIBaseURL         string
	GitHubWebBaseURL         string
	DeployerToken            string
	// DeployerMetricsURL is the deployer's internal Prometheus endpoint that
	// the admin Stats dashboard aggregates. Empty disables that section.
	DeployerMetricsURL string

	// Database pool tuning. The defaults are deliberately conservative: one
	// API instance should not exhaust Postgres max_connections, while MinConns
	// keeps a couple of warm connections for the first requests.
	DBPoolMax               int32
	DBPoolMin               int32
	DBPoolMaxConnLifetime   time.Duration
	DBPoolMaxConnIdleTime   time.Duration
	DBPoolHealthCheckPeriod time.Duration
	DBConnectTimeout        time.Duration
}

func Load() (Config, error) {
	cfg := Config{
		Host:               env("HOST", "0.0.0.0"),
		Port:               env("PORT", "5950"),
		DatabaseURL:        strings.TrimSpace(os.Getenv("DATABASE_URL")),
		JWTSecret:          strings.TrimSpace(os.Getenv("JWT_SECRET")),
		JWTExpiry:          24 * time.Hour,
		CORSOrigins:        splitList(env("CORS_ORIGIN", "http://localhost:3000,http://127.0.0.1:3000")),
		AdminEmail:         strings.ToLower(strings.TrimSpace(os.Getenv("ADMIN_EMAIL"))),
		AdminUsername:      strings.ToLower(strings.TrimSpace(env("ADMIN_USERNAME", "admin"))),
		AdminDisplayName:   strings.TrimSpace(env("ADMIN_DISPLAY_NAME", "TinyCloud Admin")),
		AdminPassword:      os.Getenv("ADMIN_PASSWORD"),
		StatsInterval:      60 * time.Second,
		StatsRetentionDays: 90,
		HostProc:           env("HOST_PROC", "/proc"),
		HostRoot:           env("HOST_ROOT", "/"),
		Version:            strings.TrimSpace(env("TINYCLOUD_VERSION", "dev")),
		InstallerURL:       strings.TrimSpace(env("TINYCLOUD_INSTALLER_URL", "https://installer.tinycloudapp.online")),
		PublicURL:          strings.TrimSpace(os.Getenv("TINYCLOUD_PUBLIC_URL")),
		ResendAPIBaseURL:   env("RESEND_API_BASE_URL", "https://api.resend.com"),

		EncryptionKey:            strings.TrimSpace(os.Getenv("ENCRYPTION_KEY")),
		DomainMainTarget:         env("DOMAIN_MAIN_TARGET", "http://web:3000"),
		TunnelName:               env("CLOUDFLARE_TUNNEL_NAME", "tinycloud"),
		ConnectorIngressNetwork:  env("CONNECTOR_INGRESS_NETWORK", "tinycloud-ingress"),
		ConnectorPlatformNetwork: env("CONNECTOR_PLATFORM_NETWORK", "tinycloud-core"),
		CloudflareAPIBaseURL:     env("CLOUDFLARE_API_BASE_URL", "https://api.cloudflare.com/client/v4"),
		GitHubAPIBaseURL:         env("GITHUB_API_BASE_URL", "https://api.github.com"),
		GitHubWebBaseURL:         env("GITHUB_WEB_BASE_URL", "https://github.com"),
		DeployerToken:            strings.TrimSpace(os.Getenv("DEPLOYER_TOKEN")),
		DeployerMetricsURL:       strings.TrimSpace(os.Getenv("DEPLOYER_METRICS_URL")),

		DBPoolMax:               defaultPoolMax,
		DBPoolMin:               defaultPoolMin,
		DBPoolMaxConnLifetime:   defaultPoolMaxLifetime,
		DBPoolMaxConnIdleTime:   defaultPoolMaxIdle,
		DBPoolHealthCheckPeriod: defaultPoolHealthPeriod,
		DBConnectTimeout:        defaultPoolConnectTimeout,
	}

	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	backupCfg, err := loadBackupConfig(cfg.DatabaseURL)
	if err != nil {
		return Config{}, err
	}
	cfg.Backup = backupCfg
	if len(cfg.JWTSecret) < 16 {
		return Config{}, fmt.Errorf("JWT_SECRET must be at least 16 characters")
	}
	if (cfg.AdminEmail == "") != (cfg.AdminPassword == "") {
		return Config{}, fmt.Errorf("ADMIN_EMAIL and ADMIN_PASSWORD must be set together")
	}
	if cfg.AdminEmail != "" && !strings.Contains(cfg.AdminEmail, "@") {
		return Config{}, fmt.Errorf("ADMIN_EMAIL is not a valid email")
	}
	if cfg.AdminUsername == "" {
		cfg.AdminUsername = "admin"
	}
	if cfg.AdminDisplayName == "" {
		cfg.AdminDisplayName = "TinyCloud Admin"
	}
	if cfg.AdminPassword != "" && len(cfg.AdminPassword) < 8 {
		return Config{}, fmt.Errorf("ADMIN_PASSWORD must be at least 8 characters")
	}
	if !strings.HasPrefix(cfg.DomainMainTarget, "http://") && !strings.HasPrefix(cfg.DomainMainTarget, "https://") {
		return Config{}, fmt.Errorf("DOMAIN_MAIN_TARGET must start with http:// or https://")
	}
	if !strings.HasPrefix(cfg.CloudflareAPIBaseURL, "http://") && !strings.HasPrefix(cfg.CloudflareAPIBaseURL, "https://") {
		return Config{}, fmt.Errorf("CLOUDFLARE_API_BASE_URL must start with http:// or https://")
	}
	if !strings.HasPrefix(cfg.GitHubAPIBaseURL, "http://") && !strings.HasPrefix(cfg.GitHubAPIBaseURL, "https://") {
		return Config{}, fmt.Errorf("GITHUB_API_BASE_URL must start with http:// or https://")
	}
	if !strings.HasPrefix(cfg.GitHubWebBaseURL, "http://") && !strings.HasPrefix(cfg.GitHubWebBaseURL, "https://") {
		return Config{}, fmt.Errorf("GITHUB_WEB_BASE_URL must start with http:// or https://")
	}
	if cfg.InstallerURL != "" &&
		!strings.HasPrefix(cfg.InstallerURL, "http://") && !strings.HasPrefix(cfg.InstallerURL, "https://") {
		return Config{}, fmt.Errorf("TINYCLOUD_INSTALLER_URL must start with http:// or https://")
	}
	if cfg.PublicURL != "" &&
		!strings.HasPrefix(cfg.PublicURL, "http://") && !strings.HasPrefix(cfg.PublicURL, "https://") {
		return Config{}, fmt.Errorf("TINYCLOUD_PUBLIC_URL must start with http:// or https://")
	}
	if !strings.HasPrefix(cfg.ResendAPIBaseURL, "http://") && !strings.HasPrefix(cfg.ResendAPIBaseURL, "https://") {
		return Config{}, fmt.Errorf("RESEND_API_BASE_URL must start with http:// or https://")
	}
	if cfg.DeployerToken != "" && len(cfg.DeployerToken) < 24 {
		return Config{}, fmt.Errorf("DEPLOYER_TOKEN must be at least 24 characters")
	}
	if cfg.DeployerMetricsURL != "" &&
		!strings.HasPrefix(cfg.DeployerMetricsURL, "http://") && !strings.HasPrefix(cfg.DeployerMetricsURL, "https://") {
		return Config{}, fmt.Errorf("DEPLOYER_METRICS_URL must start with http:// or https://")
	}
	if cfg.ConnectorIngressNetwork == "" {
		return Config{}, fmt.Errorf("CONNECTOR_INGRESS_NETWORK must not be empty")
	}

	interval, err := time.ParseDuration(env("STATS_INTERVAL", "60s"))
	if err != nil || interval < 5*time.Second {
		return Config{}, fmt.Errorf("STATS_INTERVAL must be a duration of at least 5s")
	}
	cfg.StatsInterval = interval

	retention, err := strconv.Atoi(env("STATS_RETENTION_DAYS", "90"))
	if err != nil || retention < 1 || retention > 3660 {
		return Config{}, fmt.Errorf("STATS_RETENTION_DAYS must be an integer between 1 and 3660")
	}
	cfg.StatsRetentionDays = retention

	poolMax, err := strconv.Atoi(env("PG_POOL_MAX", strconv.Itoa(defaultPoolMax)))
	if err != nil || poolMax < 1 || poolMax > 200 {
		return Config{}, fmt.Errorf("PG_POOL_MAX must be an integer between 1 and 200")
	}
	cfg.DBPoolMax = int32(poolMax)

	poolMin, err := strconv.Atoi(env("PG_POOL_MIN", strconv.Itoa(defaultPoolMin)))
	if err != nil || poolMin < 0 || poolMin > poolMax {
		return Config{}, fmt.Errorf("PG_POOL_MIN must be an integer between 0 and PG_POOL_MAX")
	}
	cfg.DBPoolMin = int32(poolMin)

	cfg.DBPoolMaxConnLifetime, err = parseDurationEnv("PG_POOL_MAX_LIFETIME", defaultPoolMaxLifetime, time.Minute)
	if err != nil {
		return Config{}, err
	}
	cfg.DBPoolMaxConnIdleTime, err = parseDurationEnv("PG_POOL_MAX_IDLE", defaultPoolMaxIdle, time.Second)
	if err != nil {
		return Config{}, err
	}
	cfg.DBPoolHealthCheckPeriod, err = parseDurationEnv("PG_POOL_HEALTH_PERIOD", defaultPoolHealthPeriod, time.Second)
	if err != nil {
		return Config{}, err
	}
	cfg.DBConnectTimeout, err = parseDurationEnv("PG_CONNECT_TIMEOUT", defaultPoolConnectTimeout, time.Second)
	if err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// LoadBackup parses only the settings needed by the one-shot backup/restore
// subcommands, so they do not require API secrets such as JWT_SECRET.
func LoadBackup() (BackupConfig, error) {
	cfg, err := loadBackupConfig(strings.TrimSpace(os.Getenv("DATABASE_URL")))
	if err != nil {
		return BackupConfig{}, err
	}
	return cfg, nil
}

func loadBackupConfig(databaseURL string) (BackupConfig, error) {
	cfg := BackupConfig{
		DatabaseURL:   databaseURL,
		Dir:           env("BACKUP_DIR", defaultBackupDir),
		S3Endpoint:    strings.TrimRight(strings.TrimSpace(os.Getenv("BACKUP_S3_ENDPOINT")), "/"),
		S3Bucket:      strings.TrimSpace(os.Getenv("BACKUP_S3_BUCKET")),
		S3Region:      env("BACKUP_S3_REGION", env("AWS_REGION", "auto")),
		S3Prefix:      strings.Trim(strings.TrimSpace(env("BACKUP_S3_PREFIX", "tinycloud")), "/"),
		S3AccessKeyID: strings.TrimSpace(os.Getenv("BACKUP_S3_ACCESS_KEY_ID")),
		S3SecretKey:   strings.TrimSpace(os.Getenv("BACKUP_S3_SECRET_ACCESS_KEY")),
	}
	if cfg.DatabaseURL == "" {
		return BackupConfig{}, fmt.Errorf("DATABASE_URL is required")
	}
	enabled, err := strconv.ParseBool(env("BACKUP_ENABLED", "false"))
	if err != nil {
		return BackupConfig{}, fmt.Errorf("BACKUP_ENABLED must be true or false")
	}
	cfg.Enabled = enabled
	if strings.TrimSpace(cfg.Dir) == "" {
		return BackupConfig{}, fmt.Errorf("BACKUP_DIR must not be empty")
	}
	interval, err := time.ParseDuration(env("BACKUP_INTERVAL", defaultBackupInterval.String()))
	if err != nil || interval < time.Minute {
		return BackupConfig{}, fmt.Errorf("BACKUP_INTERVAL must be a duration of at least 1m")
	}
	cfg.Interval = interval
	retention, err := strconv.Atoi(env("BACKUP_RETENTION_DAYS", strconv.Itoa(defaultBackupRetentionDays)))
	if err != nil || retention < 1 || retention > 3650 {
		return BackupConfig{}, fmt.Errorf("BACKUP_RETENTION_DAYS must be an integer between 1 and 3650")
	}
	cfg.RetentionDays = retention
	if cfg.S3Prefix == "" {
		cfg.S3Prefix = "tinycloud"
	}
	if (cfg.S3AccessKeyID == "") != (cfg.S3SecretKey == "") {
		return BackupConfig{}, fmt.Errorf("BACKUP_S3_ACCESS_KEY_ID and BACKUP_S3_SECRET_ACCESS_KEY must be set together")
	}
	if cfg.S3Bucket == "" && (cfg.S3Endpoint != "" || cfg.S3AccessKeyID != "") {
		return BackupConfig{}, fmt.Errorf("BACKUP_S3_BUCKET is required when S3 backup settings are set")
	}
	if cfg.S3Bucket != "" && cfg.S3Region == "" {
		return BackupConfig{}, fmt.Errorf("BACKUP_S3_REGION must not be empty")
	}
	if cfg.S3Endpoint != "" &&
		!strings.HasPrefix(cfg.S3Endpoint, "http://") && !strings.HasPrefix(cfg.S3Endpoint, "https://") {
		return BackupConfig{}, fmt.Errorf("BACKUP_S3_ENDPOINT must start with http:// or https://")
	}
	return cfg, nil
}

func parseDurationEnv(key string, fallback, minimum time.Duration) (time.Duration, error) {
	raw := env(key, fallback.String())
	d, err := time.ParseDuration(raw)
	if err != nil || d < minimum {
		return 0, fmt.Errorf("%s must be a duration of at least %s", key, minimum)
	}
	return d, nil
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func splitList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimRight(strings.TrimSpace(p), "/")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
