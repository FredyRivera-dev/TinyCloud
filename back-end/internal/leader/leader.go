// Package leader provides PostgreSQL advisory-lock helpers used to keep
// singleton background work exclusive across API/deployer replicas.
package leader

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Advisory lock keys. Each operation uses a stable key so independent
// processes agree on what they are electing.
const (
	KeyHostStats          = "hoststats"
	KeyDomainReconcile    = "domain-reconcile"
	KeyEmailNotifier      = "email-notifier"
	KeyEmailSender        = "email-sender"
	KeyBackups            = "backups"
	KeyDeployerStats      = "deployer-stats"
	KeyDeployerVolumes    = "deployer-volumes"
	KeyDeployerConnectors = "deployer-connectors"
	KeyDeployerLogs       = "deployer-logs"
	KeyDeployerReclaim    = "deployer-reclaim"
	KeyDatabaseJobCleanup = "database-job-cleanup"
)

// lockExpr hashes a namespaced key into the bigint space accepted by
// pg_advisory_lock. Limit keys come from constants and never user input.
const lockExpr = `SELECT pg_try_advisory_lock(hashtextextended('tinycloud:' || $1, 0))`

const unlockExpr = `SELECT pg_advisory_unlock(hashtextextended('tinycloud:' || $1, 0))`

// TryExclusive runs fn while holding a session-level advisory lock on a
// dedicated pooled connection. If another connection already holds the key it
// returns (false, nil) without running fn. The lock is released before return
// even when fn fails or ctx is cancelled.
func TryExclusive(ctx context.Context, pool *pgxpool.Pool, key string, fn func(context.Context) error) (bool, error) {
	if pool == nil {
		return false, errors.New("leader: database pool is nil")
	}
	if key == "" {
		return false, errors.New("leader: lock key is empty")
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()

	var acquired bool
	if err := conn.QueryRow(ctx, lockExpr, key).Scan(&acquired); err != nil {
		return false, fmt.Errorf("acquire advisory lock %q: %w", key, err)
	}
	if !acquired {
		return false, nil
	}

	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, unlockExpr, key)
	}()

	if fn == nil {
		return true, nil
	}
	return true, fn(ctx)
}

// RunOnce runs fn only when the advisory lock can be acquired immediately.
// Errors are logged and reported through the boolean result; callers skip the
// tick and try again later.
func RunOnce(ctx context.Context, pool *pgxpool.Pool, key string, logger *slog.Logger, fn func(context.Context)) bool {
	acquired, err := TryExclusive(ctx, pool, key, func(ctx context.Context) error {
		fn(ctx)
		return nil
	})
	if err != nil && ctx.Err() == nil && logger != nil {
		logger.Warn("background lock unavailable", "lock", key, "error", err)
	}
	return acquired
}

// Run holds the advisory lock for the lifetime of fn and retries when another
// replica owns it or when fn exits early. It is intended for long-lived loops
// whose internal state (for example open log streams) must live on a single
// replica. When ctx is cancelled the lock is released and Run returns.
func Run(ctx context.Context, pool *pgxpool.Pool, key string, retry time.Duration, logger *slog.Logger, fn func(context.Context) error) {
	if retry <= 0 {
		retry = 5 * time.Second
	}
	for {
		if ctx.Err() != nil {
			return
		}
		conn, err := pool.Acquire(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if logger != nil {
				logger.Warn("background leader acquire failed", "lock", key, "error", err)
			}
			if !sleep(ctx, retry) {
				return
			}
			continue
		}

		var acquired bool
		err = conn.QueryRow(ctx, lockExpr, key).Scan(&acquired)
		if err != nil {
			conn.Release()
			if ctx.Err() != nil {
				return
			}
			if logger != nil {
				logger.Warn("background leader lock failed", "lock", key, "error", err)
			}
			if !sleep(ctx, retry) {
				return
			}
			continue
		}
		if !acquired {
			conn.Release()
			if !sleep(ctx, retry) {
				return
			}
			continue
		}

		func() {
			defer func() {
				unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_, _ = conn.Exec(unlockCtx, unlockExpr, key)
				conn.Release()
			}()
			if err := fn(ctx); err != nil && ctx.Err() == nil && logger != nil {
				logger.Warn("background leader loop failed", "lock", key, "error", err)
			}
		}()

		if ctx.Err() != nil {
			return
		}
		if !sleep(ctx, retry) {
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
