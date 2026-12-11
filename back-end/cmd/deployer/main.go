package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"tinycloud/backend/internal/database"
	"tinycloud/backend/internal/dbstudio"
	"tinycloud/backend/internal/deploy"
	"tinycloud/backend/internal/deployments"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := loadConfig()
	if err != nil {
		logger.Error("invalid deployer configuration", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.databaseURL, database.PoolOptions{
		MaxConns:          5,
		MinConns:          1,
		MaxConnLifetime:   30 * time.Minute,
		MaxConnIdleTime:   5 * time.Minute,
		HealthCheckPeriod: 30 * time.Second,
		ConnectTimeout:    10 * time.Second,
	})
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	store := deployments.NewStore(pool)
	pipeline := deploy.NewPipeline(deploy.PipelineConfig{
		DeployerID:       cfg.deployerID,
		API:              &deploy.InternalClient{BaseURL: cfg.apiURL, Token: cfg.apiToken},
		IngressNetwork:   cfg.ingressNetwork,
		CloudflaredImage: cfg.cloudflaredImage,
		WorkDir:          cfg.workDir,
		LeaseTTL:         cfg.leaseTTL,
		HeartbeatEvery:   cfg.heartbeatEvery,
		PollInterval:     cfg.pollInterval,
		StatsInterval:    cfg.statsInterval,
		VolumeInterval:   cfg.volumeInterval,
		RetentionDays:    cfg.retentionDays,
		LogRetentionDays: cfg.logRetentionDays,
		Probe:            cfg.probe,
	}, store, logger)

	databaseWorker := deploy.NewDatabaseWorker(dbstudio.NewStore(pool), deploy.DatabaseWorkerConfig{
		DeployerID:     cfg.deployerID,
		LeaseTTL:       cfg.leaseTTL,
		HeartbeatEvery: cfg.heartbeatEvery,
		PollInterval:   500 * time.Millisecond,
	}, logger)
	go databaseWorker.Run(ctx)

	logger.Info("deployer started",
		"deployer_id", cfg.deployerID,
		"api", cfg.apiURL,
		"work_dir", cfg.workDir,
		"probe", cfg.probe,
	)
	pipeline.Run(ctx)
	logger.Info("deployer stopped")
}

type deployerConfig struct {
	databaseURL      string
	apiURL           string
	apiToken         string
	deployerID       string
	ingressNetwork   string
	cloudflaredImage string
	workDir          string
	leaseTTL         time.Duration
	heartbeatEvery   time.Duration
	pollInterval     time.Duration
	statsInterval    time.Duration
	volumeInterval   time.Duration
	retentionDays    int
	logRetentionDays int
	probe            bool
}

func loadConfig() (deployerConfig, error) {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "deployer"
	}
	cfg := deployerConfig{
		databaseURL:      strings.TrimSpace(os.Getenv("DATABASE_URL")),
		apiURL:           strings.TrimRight(strings.TrimSpace(env("API_INTERNAL_URL", "http://api:5950")), "/"),
		apiToken:         strings.TrimSpace(os.Getenv("DEPLOYER_TOKEN")),
		deployerID:       env("DEPLOYER_ID", hostname),
		ingressNetwork:   env("CONNECTOR_INGRESS_NETWORK", "tinycloud-ingress"),
		cloudflaredImage: env("CLOUDFLARED_IMAGE", "cloudflare/cloudflared:latest"),
		workDir:          env("DEPLOYER_WORK_DIR", "/var/lib/tinycloud/deployer"),
		retentionDays:    90,
		logRetentionDays: 14,
		probe:            strings.EqualFold(env("DEPLOYER_PROBE", "true"), "true"),
	}
	if cfg.databaseURL == "" {
		return cfg, fmt.Errorf("DATABASE_URL is required")
	}
	if len(cfg.apiToken) < 24 {
		return cfg, fmt.Errorf("DEPLOYER_TOKEN must be at least 24 characters")
	}
	if cfg.apiURL == "" {
		return cfg, fmt.Errorf("API_INTERNAL_URL must not be empty")
	}
	var err error
	if cfg.leaseTTL, err = durationEnv("DEPLOYER_LEASE_TTL", 2*time.Minute, 30*time.Second); err != nil {
		return cfg, err
	}
	if cfg.heartbeatEvery, err = durationEnv("DEPLOYER_HEARTBEAT", 20*time.Second, 5*time.Second); err != nil {
		return cfg, err
	}
	if cfg.heartbeatEvery >= cfg.leaseTTL {
		return cfg, fmt.Errorf("DEPLOYER_HEARTBEAT must be shorter than DEPLOYER_LEASE_TTL")
	}
	if cfg.pollInterval, err = durationEnv("DEPLOYER_POLL_INTERVAL", 5*time.Second, time.Second); err != nil {
		return cfg, err
	}
	if cfg.statsInterval, err = durationEnv("DEPLOYER_STATS_INTERVAL", 30*time.Second, 5*time.Second); err != nil {
		return cfg, err
	}
	if cfg.volumeInterval, err = durationEnv("DEPLOYER_VOLUME_INTERVAL", 5*time.Minute, time.Minute); err != nil {
		return cfg, err
	}
	retention, err := strconv.Atoi(env("DEPLOYER_RETENTION_DAYS", "90"))
	if err != nil || retention < 1 || retention > 3660 {
		return cfg, fmt.Errorf("DEPLOYER_RETENTION_DAYS must be an integer between 1 and 3660")
	}
	cfg.retentionDays = retention
	logRetention, err := strconv.Atoi(env("DEPLOYER_LOG_RETENTION_DAYS", "14"))
	if err != nil || logRetention < 1 || logRetention > 365 {
		return cfg, fmt.Errorf("DEPLOYER_LOG_RETENTION_DAYS must be an integer between 1 and 365")
	}
	cfg.logRetentionDays = logRetention
	return cfg, nil
}

func durationEnv(key string, fallback, minimum time.Duration) (time.Duration, error) {
	raw := env(key, fallback.String())
	value, err := time.ParseDuration(raw)
	if err != nil || value < minimum {
		return 0, fmt.Errorf("%s must be a duration of at least %s", key, minimum)
	}
	return value, nil
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
