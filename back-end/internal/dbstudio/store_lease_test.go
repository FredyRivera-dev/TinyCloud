package dbstudio_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"tinycloud/backend/internal/database"
	"tinycloud/backend/internal/dbstudio"
	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/projects"
)

type leaseFixture struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	store    *dbstudio.Store
	projects *projects.Store
	commands *deployments.Store
	userID   string
}

func newLeaseFixture(t *testing.T) *leaseFixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := database.Connect(ctx, url, database.PoolOptions{
		MaxConns: 4, MinConns: 1, ConnectTimeout: 5 * time.Second,
		HealthCheckPeriod: 30 * time.Second, MaxConnLifetime: 10 * time.Minute, MaxConnIdleTime: time.Minute,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := &leaseFixture{
		t: t, ctx: ctx, pool: pool,
		store:    dbstudio.NewStore(pool),
		projects: projects.NewStore(pool),
		commands: deployments.NewStore(pool),
		userID:   uuid.NewString(),
	}
	name := "u" + strings.ReplaceAll(f.userID, "-", "")[:12]
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, username, display_name, password_hash, role)
		VALUES ($1, $2, $3, $3, 'x', 'admin')`, f.userID, name+"@example.com", name,
	); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM projects WHERE created_by = $1`, f.userID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, f.userID)
		pool.Close()
	})
	return f
}

func (f *leaseFixture) project(prefix string) projects.Project {
	f.t.Helper()
	slug := prefix + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	p, err := f.projects.Create(f.ctx, "name-"+slug, slug, "", f.userID)
	if err != nil {
		f.t.Fatalf("create project: %v", err)
	}
	return p
}

func TestDatabaseJobLeaseReclaimsExpiredWork(t *testing.T) {
	f := newLeaseFixture(t)
	p := f.project("db-lease")

	job, err := f.store.Enqueue(f.ctx, dbstudio.EnqueueParams{
		ProjectID: p.ID, Service: "db", Kind: "json", SQL: "SELECT 1",
		RequestedBy: &f.userID,
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	leased, err := f.store.Lease(f.ctx, "deployer-a", time.Minute)
	if err != nil {
		t.Fatalf("lease: %v", err)
	}
	if leased.ID != job.ID {
		t.Fatalf("leased job %s, want %s", leased.ID, job.ID)
	}
	if err := f.store.Heartbeat(f.ctx, job.ID, "deployer-a", time.Minute); err != nil {
		t.Fatalf("heartbeat active lease: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE database_jobs SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`, job.ID); err != nil {
		t.Fatalf("expire lease: %v", err)
	}

	reclaimed, err := f.store.Lease(f.ctx, "deployer-b", time.Minute)
	if err != nil {
		t.Fatalf("lease after expiry: %v", err)
	}
	if reclaimed.ID != job.ID || reclaimed.Attempts != 2 {
		t.Fatalf("reclaimed job = %s attempts=%d, want %s attempts=2", reclaimed.ID, reclaimed.Attempts, job.ID)
	}
	if err := f.store.Heartbeat(f.ctx, job.ID, "deployer-a", time.Minute); !errors.Is(err, dbstudio.ErrLeaseLost) {
		t.Fatalf("old owner heartbeat = %v, want ErrLeaseLost", err)
	}
	if err := f.store.Complete(f.ctx, job.ID, "deployer-a", []byte(`{"ok":true}`), 1); !errors.Is(err, dbstudio.ErrLeaseLost) {
		t.Fatalf("old owner complete = %v, want ErrLeaseLost", err)
	}
	if err := f.store.Fail(f.ctx, job.ID, "deployer-b", "boom"); err != nil {
		t.Fatalf("fail reclaimed job: %v", err)
	}
	got, err := f.store.Get(f.ctx, p.ID, job.ID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.Status != dbstudio.JobFailed || got.Error != "boom" {
		t.Fatalf("job = %s/%q, want failed/boom", got.Status, got.Error)
	}
}

func TestDatabaseJobFailsAfterMaxExpiredLeases(t *testing.T) {
	f := newLeaseFixture(t)
	p := f.project("db-lease-max")

	job, err := f.store.Enqueue(f.ctx, dbstudio.EnqueueParams{
		ProjectID: p.ID, Service: "db", Kind: "json", SQL: "SELECT 1",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := f.store.Lease(f.ctx, "deployer-a", time.Minute); err != nil {
		t.Fatalf("first lease: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE database_jobs SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`, job.ID); err != nil {
		t.Fatalf("expire first lease: %v", err)
	}
	// The next Lease reclaims the expired attempt and leases it again. The
	// job's max_attempts is 2, so the following expired lease must fail it.
	reclaimed, err := f.store.Lease(f.ctx, "deployer-b", time.Minute)
	if err != nil {
		t.Fatalf("second lease: %v", err)
	}
	if reclaimed.ID != job.ID || reclaimed.Attempts != 2 {
		t.Fatalf("second lease = %s attempts=%d, want %s attempts=2", reclaimed.ID, reclaimed.Attempts, job.ID)
	}
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE database_jobs SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`, job.ID); err != nil {
		t.Fatalf("expire second lease: %v", err)
	}
	// Reclaiming runs before selection, so even when another package left a
	// queued job behind, our exhausted job is failed by this call.
	if _, err := f.store.Lease(f.ctx, "deployer-c", time.Minute); err != nil && !errors.Is(err, dbstudio.ErrNotFound) {
		t.Fatalf("third lease: %v", err)
	}
	got, err := f.store.Get(f.ctx, p.ID, job.ID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.Status != dbstudio.JobFailed || got.Error != "deployer lease expired" {
		t.Fatalf("job = %s/%q, want failed/deployer lease expired", got.Status, got.Error)
	}
	if got.FinishedAt == nil {
		t.Fatal("finished_at must be set when attempts are exhausted")
	}
}

func TestDeleteProjectFailsQueuedAndRunningDatabaseJobs(t *testing.T) {
	f := newLeaseFixture(t)
	p := f.project("db-delete")

	queued, err := f.store.Enqueue(f.ctx, dbstudio.EnqueueParams{
		ProjectID: p.ID, Service: "db", Kind: "json", SQL: "SELECT 1",
	})
	if err != nil {
		t.Fatalf("enqueue queued: %v", err)
	}
	running, err := f.store.Enqueue(f.ctx, dbstudio.EnqueueParams{
		ProjectID: p.ID, Service: "db", Kind: "json", SQL: "SELECT 2",
	})
	if err != nil {
		t.Fatalf("enqueue running: %v", err)
	}
	leased, err := f.store.Lease(f.ctx, "deployer-a", time.Minute)
	if err != nil {
		t.Fatalf("lease: %v", err)
	}
	if leased.ID != queued.ID {
		// Another package could have had a queued job first; mark ours
		// running directly so the delete path is still exercised.
		if _, err := f.pool.Exec(f.ctx, `
			UPDATE database_jobs SET status = 'running', lease_owner = 'deployer-a',
				lease_expires_at = now() + interval '1 minute' WHERE id = $1`, queued.ID); err != nil {
			t.Fatalf("mark running: %v", err)
		}
	}
	if _, err := f.commands.DeleteProject(f.ctx, p.ID, &f.userID); err != nil {
		t.Fatalf("delete project: %v", err)
	}
	for _, id := range []string{queued.ID, running.ID} {
		got, err := f.store.Get(f.ctx, p.ID, id)
		if err != nil {
			t.Fatalf("get job %s: %v", id, err)
		}
		if got.Status != dbstudio.JobFailed || got.Error != "project deleted" || got.FinishedAt == nil {
			t.Fatalf("job %s = %s/%q finished=%v, want failed/project deleted", id, got.Status, got.Error, got.FinishedAt)
		}
	}
	if err := f.store.Heartbeat(f.ctx, leased.ID, "deployer-a", time.Minute); !errors.Is(err, dbstudio.ErrLeaseLost) {
		t.Fatalf("heartbeat after project delete = %v, want ErrLeaseLost", err)
	}
}
