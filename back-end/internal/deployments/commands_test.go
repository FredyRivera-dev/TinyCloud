package deployments_test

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
	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/projects"
)

type fixture struct {
	t        *testing.T
	ctx      context.Context
	pool     *pgxpool.Pool
	store    *deployments.Store
	projects *projects.Store
	userID   string
}

func newFixture(t *testing.T) *fixture {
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
	f := &fixture{
		t: t, ctx: ctx, pool: pool,
		store:    deployments.NewStore(pool),
		projects: projects.NewStore(pool),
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

func (f *fixture) project(slug string) projects.Project {
	f.t.Helper()
	p, err := f.projects.Create(f.ctx, "name-"+slug, slug, "", f.userID)
	if err != nil {
		f.t.Fatalf("create project %s: %v", slug, err)
	}
	return p
}

func (f *fixture) deploy(projectID string) (deployments.Deployment, error) {
	return f.store.Enqueue(f.ctx, deployments.EnqueueParams{
		ProjectID:     projectID,
		CommitSHA:     "a41f9c2a41f9c2a41f9c2a41f9c2a41f9c2a41f9",
		CommitMessage: "Add rate limiting",
		Trigger:       "manual",
		RepoFullName:  "acme/web",
		Branch:        "main",
		RequestedBy:   &f.userID,
	})
}

func slug(prefix string) string {
	return prefix + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
}

func TestCommitSubject(t *testing.T) {
	if got := deployments.CommitSubject("  Fix checkout\n\nbody here"); got != "Fix checkout" {
		t.Fatalf("got %q", got)
	}
	if got := deployments.CommitSubject(strings.Repeat("x", 300)); len([]rune(got)) != 200 {
		t.Fatalf("expected 200 runes, got %d", len([]rune(got)))
	}
}

func TestEnqueueStoresCommitSubject(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("commit-message"))

	queued, err := f.store.Enqueue(f.ctx, deployments.EnqueueParams{
		ProjectID:     p.ID,
		CommitSHA:     "a41f9c2a41f9c2a41f9c2a41f9c2a41f9c2a41f9c2a41f9",
		CommitMessage: "  Add checkout flow\n\nLonger body that must not be stored",
		Trigger:       "manual",
		RepoFullName:  "acme/demo",
		Branch:        "main",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if queued.CommitMessage != "Add checkout flow" {
		t.Fatalf("commit message = %q, want the first line", queued.CommitMessage)
	}
}

func TestPausedProjectRejectsDeployments(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("pause"))

	queued, err := f.deploy(p.ID)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if queued.CommitMessage != "Add rate limiting" {
		t.Fatalf("commit message was not stored, got %q", queued.CommitMessage)
	}

	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandPause, &f.userID); err != nil {
		t.Fatalf("pause: %v", err)
	}
	got, err := f.store.Get(f.ctx, queued.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != deployments.StatusCancelled {
		t.Fatalf("queued deployment should be cancelled by pause, got %s", got.Status)
	}

	if _, err := f.deploy(p.ID); !errors.Is(err, deployments.ErrProjectPaused) {
		t.Fatalf("deploy on paused project: want ErrProjectPaused, got %v", err)
	}
	if _, matched, err := f.store.EnqueuePush(f.ctx, 0, "main", "abc", "msg", ""); err != nil || matched {
		t.Fatalf("unrelated push must be ignored without error: matched=%v err=%v", matched, err)
	}

	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandPause, &f.userID); !errors.Is(err, deployments.ErrAlreadyPaused) {
		t.Fatalf("second pause: want ErrAlreadyPaused, got %v", err)
	}
	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID); !errors.Is(err, deployments.ErrProjectPaused) {
		t.Fatalf("restart while paused: want ErrProjectPaused, got %v", err)
	}
}

func TestResumeAllowsDeploymentsAgain(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("resume"))

	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandResume, &f.userID); !errors.Is(err, deployments.ErrNotPaused) {
		t.Fatalf("resume on running project: want ErrNotPaused, got %v", err)
	}
	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandPause, &f.userID); err != nil {
		t.Fatalf("pause: %v", err)
	}
	command, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "d1", TTL: time.Minute})
	if err != nil {
		t.Fatalf("lease pause: %v", err)
	}
	if err := f.store.CompleteCommand(f.ctx, command.ID, "d1"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandResume, &f.userID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if _, err := f.deploy(p.ID); err != nil {
		t.Fatalf("deploy after resume: %v", err)
	}
}

func TestCommandsWaitForRunningDeployment(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("busy"))
	d, err := f.deploy(p.ID)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE deployments SET status = 'running' WHERE id = $1`, d.ID); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandPause, &f.userID); !errors.Is(err, deployments.ErrDeploymentRunning) {
		t.Fatalf("pause during deploy: want ErrDeploymentRunning, got %v", err)
	}
	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID); !errors.Is(err, deployments.ErrDeploymentRunning) {
		t.Fatalf("restart during deploy: want ErrDeploymentRunning, got %v", err)
	}
}

func TestCommandRetriesThenFails(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("retry"))
	command, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID); !errors.Is(err, deployments.ErrCommandInProgress) {
		t.Fatalf("second restart: want ErrCommandInProgress, got %v", err)
	}

	for attempt := 1; attempt <= command.MaxAttempts; attempt++ {
		leased, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "d1", TTL: time.Minute})
		if err != nil {
			t.Fatalf("attempt %d lease: %v", attempt, err)
		}
		if leased.ID != command.ID || leased.Attempts != attempt {
			t.Fatalf("attempt %d: unexpected command %+v", attempt, leased)
		}
		if _, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "d2", TTL: time.Minute}); !errors.Is(err, deployments.ErrNotFound) {
			t.Fatalf("a running command must not be leased twice, got %v", err)
		}
		if err := f.store.FailCommand(f.ctx, command.ID, "d1", "docker is down", 0); err != nil {
			t.Fatalf("fail: %v", err)
		}
	}
	last, err := f.store.LatestCommand(f.ctx, p.ID)
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if last.Status != deployments.CommandFailed || last.Error != "docker is down" {
		t.Fatalf("expected failed command with error, got %+v", last)
	}
	if _, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "d1", TTL: time.Minute}); !errors.Is(err, deployments.ErrNotFound) {
		t.Fatalf("failed command must not be leased again, got %v", err)
	}
}

func TestExpiredCommandLeaseIsReclaimed(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("lease"))
	command, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID)
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if _, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "dead", TTL: time.Minute}); err != nil {
		t.Fatalf("lease: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE project_commands SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`, command.ID,
	); err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	again, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "alive", TTL: time.Minute})
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if again.ID != command.ID || again.Attempts != 2 {
		t.Fatalf("expected the same command on attempt 2, got %+v", again)
	}
	if err := f.store.CompleteCommand(f.ctx, command.ID, "dead"); !errors.Is(err, deployments.ErrLeaseLost) {
		t.Fatalf("old owner must lose the lease, got %v", err)
	}
}

func TestDeleteProjectQueuesTeardown(t *testing.T) {
	f := newFixture(t)
	s := slug("del")
	p := f.project(s)
	pending, err := f.deploy(p.ID)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID); err != nil {
		t.Fatalf("restart: %v", err)
	}

	teardown, err := f.store.DeleteProject(f.ctx, p.ID, &f.userID)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if teardown.Action != deployments.CommandTeardown || teardown.ProjectSlug != s {
		t.Fatalf("unexpected teardown command: %+v", teardown)
	}
	if _, err := f.projects.GetForUser(f.ctx, p.ID, f.userID, "admin"); !errors.Is(err, projects.ErrNotFound) {
		t.Fatalf("deleted project must be hidden, got %v", err)
	}
	got, _ := f.store.Get(f.ctx, pending.ID)
	if got.Status != deployments.StatusCancelled {
		t.Fatalf("pending deployment must be cancelled, got %s", got.Status)
	}
	if _, err := f.store.DeleteProject(f.ctx, p.ID, &f.userID); !errors.Is(err, deployments.ErrProjectNotFound) {
		t.Fatalf("second delete: want ErrProjectNotFound, got %v", err)
	}

	leased, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "d1", TTL: time.Minute})
	if err != nil {
		t.Fatalf("lease: %v", err)
	}
	if leased.Action != deployments.CommandTeardown {
		t.Fatalf("the cancelled restart must not run, got %s", leased.Action)
	}

	if _, err := f.projects.Create(f.ctx, "other-"+s, s, "", f.userID); !errors.Is(err, projects.ErrSlugTaken) {
		t.Fatalf("slug must stay reserved during teardown, got %v", err)
	}
	if err := f.store.CompleteCommand(f.ctx, leased.ID, "d1"); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if _, err := f.projects.Create(f.ctx, "other-"+s, s, "", f.userID); err != nil {
		t.Fatalf("slug must be free after teardown: %v", err)
	}
}

func TestDeleteProjectReleasesRepoBranch(t *testing.T) {
	f := newFixture(t)
	first := f.project(slug("rel-a"))
	second := f.project(slug("rel-b"))

	installationID := time.Now().UnixNano()
	if _, err := f.pool.Exec(f.ctx, `
		INSERT INTO github_installations
			(installation_id, account_github_id, account_login, account_type)
		VALUES ($1, $1, $2, 'User')`, installationID, "rel"+slug("")); err != nil {
		t.Fatalf("insert installation: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(f.ctx, `DELETE FROM project_sources WHERE installation_id = $1`, installationID)
		_, _ = f.pool.Exec(f.ctx, `DELETE FROM github_installations WHERE installation_id = $1`, installationID)
	})

	link := func(projectID string) error {
		_, err := f.pool.Exec(f.ctx, `
			INSERT INTO project_sources
				(project_id, installation_id, github_repo_id, repo_full_name, branch, status, config_sha, created_by)
			VALUES ($1, $2, $3, 'acme/web', 'main', 'active', '', $4)`,
			projectID, installationID, installationID, f.userID)
		return err
	}

	if err := link(first.ID); err != nil {
		t.Fatalf("link first project: %v", err)
	}
	if _, err := f.store.DeleteProject(f.ctx, first.ID, &f.userID); err != nil {
		t.Fatalf("delete first project: %v", err)
	}
	var sources int
	if err := f.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM project_sources WHERE project_id = $1`, first.ID,
	).Scan(&sources); err != nil {
		t.Fatalf("count sources: %v", err)
	}
	if sources != 0 {
		t.Fatalf("deleted project must release its repository link, found %d", sources)
	}
	if err := link(second.ID); err != nil {
		t.Fatalf("link second project to the same repository and branch: %v", err)
	}
}

func TestTeardownWaitsForRunningDeployment(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("wait"))
	d, err := f.deploy(p.ID)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE deployments SET status = 'running' WHERE id = $1`, d.ID); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	if _, err := f.store.DeleteProject(f.ctx, p.ID, &f.userID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var requested bool
	if err := f.pool.QueryRow(f.ctx, `SELECT cancel_requested FROM deployments WHERE id = $1`, d.ID).Scan(&requested); err != nil || !requested {
		t.Fatalf("running deployment must be asked to stop (requested=%v err=%v)", requested, err)
	}
	if _, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "d1", TTL: time.Minute}); !errors.Is(err, deployments.ErrNotFound) {
		t.Fatalf("teardown must wait for the running deployment, got %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE deployments SET status = 'cancelled' WHERE id = $1`, d.ID); err != nil {
		t.Fatalf("finish deployment: %v", err)
	}
	if _, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "d1", TTL: time.Minute}); err != nil {
		t.Fatalf("teardown must run once the deployment ended: %v", err)
	}
}

func TestPurgeProjectSecrets(t *testing.T) {
	f := newFixture(t)
	s := slug("purge")
	p := f.project(s)
	if _, err := f.store.SetEnv(f.ctx, p.ID, "DATABASE_URL", []byte("cipher"), &f.userID); err != nil {
		t.Fatalf("set env: %v", err)
	}
	d, err := f.deploy(p.ID)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if err := f.store.SetEnvSnapshot(f.ctx, d.ID, []byte("snapshot")); err != nil {
		t.Fatalf("snapshot: %v", err)
	}

	if _, err := f.store.DeletedProjectSlug(f.ctx, p.ID); !errors.Is(err, deployments.ErrProjectNotFound) {
		t.Fatalf("a live project must not be reported as deleted, got %v", err)
	}
	if _, err := f.store.DeleteProject(f.ctx, p.ID, &f.userID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got, err := f.store.DeletedProjectSlug(f.ctx, p.ID); err != nil || got != s {
		t.Fatalf("deleted slug: got %q err %v", got, err)
	}
	if err := f.store.PurgeProjectSecrets(f.ctx, p.ID); err != nil {
		t.Fatalf("purge: %v", err)
	}
	names, err := f.store.ListEnv(f.ctx, p.ID)
	if err != nil || len(names) != 0 {
		t.Fatalf("env must be gone: %v %v", names, err)
	}
	if snapshot, _ := f.store.EnvSnapshot(f.ctx, d.ID); len(snapshot) != 0 {
		t.Fatalf("env snapshot must be gone")
	}
}

func TestContainerSnapshotShowsOnlyLatestSample(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("snap"))
	insert := func(id, status string, ago string) {
		if _, err := f.pool.Exec(f.ctx, `
			INSERT INTO container_samples (sampled_at, container_id, project_id, service, status)
			VALUES (now() - $3::interval, $1, $2, 'web', $4)`, id, p.ID, ago, status,
		); err != nil {
			t.Fatalf("insert sample: %v", err)
		}
	}
	insert("old-container", "running", "2 minutes")
	insert("new-container", "exited", "10 seconds")

	rows, err := f.store.LatestProjectContainers(f.ctx, p.ID)
	if err != nil {
		t.Fatalf("latest: %v", err)
	}
	if len(rows) != 1 || rows[0].ContainerID != "new-container" || rows[0].Status != "exited" {
		t.Fatalf("expected only the newest snapshot, got %+v", rows)
	}
}

func TestMarkCommandCancelledRequiresLeaseOwner(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("mark-command-cancelled"))
	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID); err != nil {
		t.Fatalf("enqueue command: %v", err)
	}
	command, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "deployer-a", TTL: time.Minute})
	if err != nil {
		t.Fatalf("lease command: %v", err)
	}
	if err := f.store.MarkCommandCancelled(f.ctx, command.ID, "deployer-b", "cancelled"); !errors.Is(err, deployments.ErrLeaseLost) {
		t.Fatalf("mark with wrong owner = %v, want ErrLeaseLost", err)
	}
	if err := f.store.MarkCommandCancelled(f.ctx, command.ID, "deployer-a", "cancelled"); err != nil {
		t.Fatalf("mark cancelled: %v", err)
	}
	got, err := f.store.LatestCommand(f.ctx, p.ID)
	if err != nil {
		t.Fatalf("latest command: %v", err)
	}
	if got.Status != deployments.CommandCancelled || got.Error != "cancelled" || got.CancelRequested {
		t.Fatalf("command = %s/%q cancel_requested=%v, want cancelled", got.Status, got.Error, got.CancelRequested)
	}
}
