package main

import (
	"testing"
)

func setValidDeployerEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://user:pass@127.0.0.1:5432/db")
	t.Setenv("DEPLOYER_TOKEN", "0123456789abcdef0123456789abcdef")
	t.Setenv("API_INTERNAL_URL", "http://api:5950")
	t.Setenv("DEPLOYER_WORKERS", "")
	t.Setenv("DEPLOYER_LEASE_TTL", "2m")
	t.Setenv("DEPLOYER_HEARTBEAT", "20s")
}

func TestLoadConfigWorkers(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		setValidDeployerEnv(t)
		cfg, err := loadConfig()
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.workers != 2 {
			t.Fatalf("workers = %d, want 2", cfg.workers)
		}
	})
	t.Run("configured", func(t *testing.T) {
		setValidDeployerEnv(t)
		t.Setenv("DEPLOYER_WORKERS", "6")
		cfg, err := loadConfig()
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.workers != 6 {
			t.Fatalf("workers = %d, want 6", cfg.workers)
		}
	})
	for _, raw := range []string{"0", "17", "-1", "abc"} {
		t.Run("invalid-"+raw, func(t *testing.T) {
			setValidDeployerEnv(t)
			t.Setenv("DEPLOYER_WORKERS", raw)
			if _, err := loadConfig(); err == nil {
				t.Fatalf("DEPLOYER_WORKERS=%q must be rejected", raw)
			}
		})
	}
}

func TestDeployerPoolMax(t *testing.T) {
	cases := map[int]int32{0: 5, 1: 5, 2: 6, 3: 8, 8: 18, 16: 34}
	for workers, want := range cases {
		if got := deployerPoolMax(workers); got != want {
			t.Fatalf("deployerPoolMax(%d) = %d, want %d", workers, got, want)
		}
	}
}
