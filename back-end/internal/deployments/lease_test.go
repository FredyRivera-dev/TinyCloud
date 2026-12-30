package deployments_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"tinycloud/backend/internal/deployments"
)

func leaseDeployment(t *testing.T, f *fixture, projectID, owner string) deployments.Deployment {
	t.Helper()
	if _, err := f.deploy(projectID); err != nil {
		t.Fatalf("enqueue deployment: %v", err)
	}
	leased, err := f.store.LeaseNext(f.ctx, deployments.LeaseOptions{Owner: owner, TTL: time.Minute})
	if err != nil {
		t.Fatalf("lease deployment: %v", err)
	}
	return leased
}

func TestDeploymentLeaseWaitsForRunningCommand(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("lease-command"))

	command, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID)
	if err != nil {
		t.Fatalf("enqueue command: %v", err)
	}
	if _, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "deployer-a", TTL: time.Minute}); err != nil {
		t.Fatalf("lease command: %v", err)
	}

	if _, err := f.deploy(p.ID); err != nil {
		t.Fatalf("enqueue deployment: %v", err)
	}
	if _, err := f.store.LeaseNext(f.ctx, deployments.LeaseOptions{Owner: "deployer-b", TTL: time.Minute}); !errors.Is(err, deployments.ErrNotFound) {
		t.Fatalf("deployment leased while command %s was running: %v", command.ID, err)
	}

	if err := f.store.CompleteCommand(f.ctx, command.ID, "deployer-a"); err != nil {
		t.Fatalf("complete command: %v", err)
	}
	if _, err := f.store.LeaseNext(f.ctx, deployments.LeaseOptions{Owner: "deployer-b", TTL: time.Minute}); err != nil {
		t.Fatalf("deployment not leased after command finished: %v", err)
	}
}

func TestCommandLeaseWaitsForRunningDeployment(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("lease-deployment"))

	if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID); err != nil {
		t.Fatalf("enqueue command: %v", err)
	}
	leased := leaseDeployment(t, f, p.ID, "deployer-a")

	if _, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "deployer-b", TTL: time.Minute}); !errors.Is(err, deployments.ErrNotFound) {
		t.Fatalf("command leased while deployment %s was running: %v", leased.ID, err)
	}

	if err := f.store.Succeed(f.ctx, leased.ID, "deployer-a"); err != nil {
		t.Fatalf("succeed deployment: %v", err)
	}
	if _, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "deployer-b", TTL: time.Minute}); err != nil {
		t.Fatalf("command not leased after deployment finished: %v", err)
	}
}

func TestCancelWhileRunningFinishesAsCancelled(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("cancel-running"))
	leased := leaseDeployment(t, f, p.ID, "deployer-a")

	if _, err := f.store.Cancel(f.ctx, leased.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := f.store.Fail(f.ctx, leased.ID, "deployer-a", "build failed"); err != nil {
		t.Fatalf("fail: %v", err)
	}
	got, err := f.store.Get(f.ctx, leased.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != deployments.StatusCancelled {
		t.Fatalf("status = %s, want cancelled", got.Status)
	}
	if got.CancelRequested {
		t.Fatal("cancel_requested must be cleared on a terminal state")
	}
}

func TestSucceedClearsCancelRequested(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("cancel-succeed"))
	leased := leaseDeployment(t, f, p.ID, "deployer-a")

	if _, err := f.store.Cancel(f.ctx, leased.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := f.store.Succeed(f.ctx, leased.ID, "deployer-a"); err != nil {
		t.Fatalf("succeed: %v", err)
	}
	got, err := f.store.Get(f.ctx, leased.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != deployments.StatusSucceeded || got.CancelRequested {
		t.Fatalf("status = %s cancel_requested = %v, want succeeded and cleared", got.Status, got.CancelRequested)
	}
}

func TestAwaitConfirmationRejectsCancelledDeployment(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("cancel-await"))
	leased := leaseDeployment(t, f, p.ID, "deployer-a")

	if _, err := f.store.Cancel(f.ctx, leased.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	err := f.store.AwaitConfirmation(f.ctx, leased.ID, "deployer-a", deployments.ChangePlan{}, "hash")
	if !errors.Is(err, deployments.ErrCancelRequested) {
		t.Fatalf("await confirmation error = %v, want ErrCancelRequested", err)
	}
}

func TestReclaimExpiredLeasesFencesOldDeployer(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("reclaim"))
	leased := leaseDeployment(t, f, p.ID, "deployer-a")

	if _, err := f.pool.Exec(f.ctx, `
		UPDATE deployments SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`, leased.ID); err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	expired, err := f.store.ReclaimExpiredLeases(f.ctx)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	found := false
	for _, item := range expired {
		if item.ID == leased.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("expired deployment %s not returned", leased.ID)
	}
	if err := f.store.Heartbeat(f.ctx, leased.ID, "deployer-a", time.Minute); !errors.Is(err, deployments.ErrLeaseLost) {
		t.Fatalf("old deployer heartbeat error = %v, want ErrLeaseLost", err)
	}
	got, err := f.store.Get(f.ctx, leased.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != deployments.StatusFailed || got.Phase != deployments.Phase("lease") {
		t.Fatalf("status = %s phase = %s, want failed/lease", got.Status, got.Phase)
	}
}

func TestConcurrentLeasesNeverRunDeploymentAndCommand(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 20; i++ {
		p := f.project(slug("race"))
		if _, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID); err != nil {
			t.Fatalf("enqueue command: %v", err)
		}
		if _, err := f.deploy(p.ID); err != nil {
			t.Fatalf("enqueue deployment: %v", err)
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = f.store.LeaseNext(f.ctx, deployments.LeaseOptions{Owner: "next", TTL: time.Minute})
		}()
		go func() {
			defer wg.Done()
			_, _ = f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "command", TTL: time.Minute})
		}()
		wg.Wait()

		var running int
		if err := f.pool.QueryRow(f.ctx, `
			SELECT (SELECT count(*) FROM deployments WHERE project_id = $1 AND status = 'running')
			     + (SELECT count(*) FROM project_commands WHERE project_id = $1 AND status = 'running')`,
			p.ID).Scan(&running); err != nil {
			t.Fatalf("count running: %v", err)
		}
		if running > 1 {
			t.Fatalf("iteration %d: a deployment and a command ran at the same time", i)
		}

		// Release the project so the next iteration starts from a clean queue.
		if _, err := f.pool.Exec(f.ctx, `
			UPDATE deployments SET status = 'failed', lease_owner = '', lease_expires_at = NULL
			WHERE project_id = $1 AND status IN ('queued', 'running')`, p.ID); err != nil {
			t.Fatalf("clean deployments: %v", err)
		}
		if _, err := f.pool.Exec(f.ctx, `
			UPDATE project_commands SET status = 'failed', lease_owner = '', lease_expires_at = NULL
			WHERE project_id = $1 AND status IN ('queued', 'running')`, p.ID); err != nil {
			t.Fatalf("clean commands: %v", err)
		}
	}
}

func TestPushDeliveryIsIdempotent(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("push-dedupe"))

	const installationID = int64(987654321)
	const repoID = int64(123456789)
	if _, err := f.pool.Exec(f.ctx, `
		INSERT INTO github_installations (installation_id, account_github_id, account_login, account_type)
		VALUES ($1, $1, 'acme', 'Organization')`, installationID); err != nil {
		t.Fatalf("insert installation: %v", err)
	}
	if _, err := f.pool.Exec(f.ctx, `
		INSERT INTO project_sources (project_id, installation_id, github_repo_id, repo_full_name, branch)
		VALUES ($1, $2, $3, 'acme/web', 'main')`, p.ID, installationID, repoID); err != nil {
		t.Fatalf("insert source: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(f.ctx, `DELETE FROM project_sources WHERE project_id = $1`, p.ID)
		_, _ = f.pool.Exec(f.ctx, `DELETE FROM github_installations WHERE installation_id = $1`, installationID)
	})

	const sha = "1111111111111111111111111111111111111111"
	if _, ok, err := f.store.EnqueuePush(f.ctx, repoID, "main", sha, "first", "delivery-1"); err != nil || !ok {
		t.Fatalf("first delivery: ok=%v err=%v", ok, err)
	}
	if _, ok, err := f.store.EnqueuePush(f.ctx, repoID, "main", sha, "first", "delivery-1"); err != nil || ok {
		t.Fatalf("duplicate delivery: ok=%v err=%v, want ignored", ok, err)
	}
	if _, ok, err := f.store.EnqueuePush(f.ctx, repoID, "main", sha, "first", "delivery-2"); err != nil || ok {
		t.Fatalf("duplicate commit: ok=%v err=%v, want ignored", ok, err)
	}
	if _, ok, err := f.store.EnqueuePush(f.ctx, repoID, "main", "2222222222222222222222222222222222222222", "second", "delivery-3"); err != nil || !ok {
		t.Fatalf("new commit: ok=%v err=%v, want queued", ok, err)
	}
}

func TestReclaimExpiredDeploymentAfterCancelMarksCancelled(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("reclaim-cancel"))
	leased := leaseDeployment(t, f, p.ID, "deployer-a")

	if _, err := f.store.Cancel(f.ctx, leased.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := f.store.Heartbeat(f.ctx, leased.ID, "deployer-a", time.Minute); !errors.Is(err, deployments.ErrCancelRequested) {
		t.Fatalf("heartbeat while cancel_requested = %v, want ErrCancelRequested", err)
	}
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE deployments SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`, leased.ID); err != nil {
		t.Fatalf("expire lease: %v", err)
	}

	expired, err := f.store.ReclaimExpiredLeases(f.ctx)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	found := false
	for _, item := range expired {
		if item.ID == leased.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("cancelled expired deployment %s not returned", leased.ID)
	}
	if err := f.store.Heartbeat(f.ctx, leased.ID, "deployer-a", time.Minute); !errors.Is(err, deployments.ErrLeaseLost) {
		t.Fatalf("old deployer heartbeat error = %v, want ErrLeaseLost", err)
	}
	got, err := f.store.Get(f.ctx, leased.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != deployments.StatusCancelled || got.CancelRequested {
		t.Fatalf("status = %s cancel_requested = %v, want cancelled and cleared", got.Status, got.CancelRequested)
	}
	if got.Error != "cancelled by user" {
		t.Fatalf("error = %q, want cancelled by user", got.Error)
	}
}

func TestDeleteProjectCancelsRunningCommandAndFailsDatabaseJobs(t *testing.T) {
	f := newFixture(t)
	p := f.project(slug("delete-cancel"))

	command, err := f.store.EnqueueCommand(f.ctx, p.ID, deployments.CommandRestart, &f.userID)
	if err != nil {
		t.Fatalf("enqueue command: %v", err)
	}
	leased, err := f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "deployer-a", TTL: time.Minute})
	if err != nil {
		t.Fatalf("lease command: %v", err)
	}
	if leased.ID != command.ID {
		t.Fatalf("leased command %s, want %s", leased.ID, command.ID)
	}
	if _, err := f.pool.Exec(f.ctx, `
		INSERT INTO database_jobs (id, project_id, service, kind, sql)
		VALUES (gen_random_uuid(), $1, 'db', 'json', 'SELECT 1')`, p.ID); err != nil {
		t.Fatalf("insert database job: %v", err)
	}

	teardown, err := f.store.DeleteProject(f.ctx, p.ID, &f.userID)
	if err != nil {
		t.Fatalf("delete project: %v", err)
	}
	if teardown.Action != deployments.CommandTeardown || teardown.Status != deployments.CommandQueued {
		t.Fatalf("teardown command = %s/%s, want queued teardown", teardown.Action, teardown.Status)
	}
	if err := f.store.HeartbeatCommand(f.ctx, command.ID, "deployer-a", time.Minute); !errors.Is(err, deployments.ErrCommandCancelled) {
		t.Fatalf("heartbeat after delete = %v, want ErrCommandCancelled", err)
	}
	if _, err := f.pool.Exec(f.ctx, `
		UPDATE project_commands SET lease_expires_at = now() - interval '1 minute' WHERE id = $1`, command.ID); err != nil {
		t.Fatalf("expire command lease: %v", err)
	}

	// LeaseCommand reclaims expired leases before leasing new work. The
	// cancelled running command must finish as cancelled instead of being
	// requeued.
	_, _ = f.store.LeaseCommand(f.ctx, deployments.LeaseOptions{Owner: "deployer-b", TTL: time.Minute})
	got, err := f.store.LatestCommand(f.ctx, p.ID)
	if err != nil {
		t.Fatalf("latest command: %v", err)
	}
	var cancelledStatus, cancelledError string
	var cancelRequested bool
	var finishedAt *time.Time
	if err := f.pool.QueryRow(f.ctx, `
		SELECT status, error, cancel_requested, finished_at
		FROM project_commands WHERE id = $1`, command.ID,
	).Scan(&cancelledStatus, &cancelledError, &cancelRequested, &finishedAt); err != nil {
		t.Fatalf("query cancelled command: %v", err)
	}
	if cancelledStatus != string(deployments.CommandCancelled) || cancelRequested || finishedAt == nil {
		t.Fatalf("command status = %s cancel_requested = %v finished_at = %v, want cancelled and cleared", cancelledStatus, cancelRequested, finishedAt)
	}
	if cancelledError != "project deleted" {
		t.Fatalf("command error = %q, want project deleted", cancelledError)
	}
	if got.Action != deployments.CommandTeardown {
		t.Fatalf("latest command = %s, want teardown", got.Action)
	}

	var jobStatus, jobError string
	var leaseOwner string
	if err := f.pool.QueryRow(f.ctx, `
		SELECT status, error, lease_owner FROM database_jobs WHERE project_id = $1`, p.ID,
	).Scan(&jobStatus, &jobError, &leaseOwner); err != nil {
		t.Fatalf("query database job: %v", err)
	}
	if jobStatus != "failed" || jobError != "project deleted" || leaseOwner != "" {
		t.Fatalf("database job = %s/%q owner=%q, want failed/project deleted and no owner", jobStatus, jobError, leaseOwner)
	}
}

func TestConcurrentWorkerLoopsLeaseDifferentProjects(t *testing.T) {
	f := newFixture(t)
	const projects = 4
	wanted := make(map[string]bool, projects)
	for i := 0; i < projects; i++ {
		p := f.project(slug("parallel"))
		if _, err := f.deploy(p.ID); err != nil {
			t.Fatalf("enqueue deployment: %v", err)
		}
		wanted[p.ID] = true
	}

	start := make(chan struct{})
	results := make(chan deployments.Deployment, projects)
	errs := make(chan error, projects)
	for i := 0; i < projects; i++ {
		go func() {
			<-start
			deployment, err := f.store.LeaseNext(f.ctx, deployments.LeaseOptions{
				Owner: "deployer-a", TTL: time.Minute,
			})
			if err != nil {
				errs <- err
				return
			}
			results <- deployment
		}()
	}
	close(start)

	leasedProjects := make(map[string]string, projects)
	for i := 0; i < projects; i++ {
		select {
		case err := <-errs:
			t.Fatalf("worker lease failed: %v", err)
		case deployment := <-results:
			if !wanted[deployment.ProjectID] {
				continue
			}
			if previous, exists := leasedProjects[deployment.ProjectID]; exists {
				t.Fatalf("project %s leased twice: %s and %s", deployment.ProjectID, previous, deployment.ID)
			}
			leasedProjects[deployment.ProjectID] = deployment.ID
		}
	}
	if len(leasedProjects) != projects {
		t.Fatalf("leased %d of %d projects: %v", len(leasedProjects), projects, leasedProjects)
	}
	for projectID, deploymentID := range leasedProjects {
		var running int
		if err := f.pool.QueryRow(f.ctx, `
			SELECT count(*) FROM deployments
			WHERE project_id = $1 AND status = 'running'`, projectID).Scan(&running); err != nil {
			t.Fatalf("count running: %v", err)
		}
		if running != 1 {
			t.Fatalf("project %s has %d running deployments after leasing %s", projectID, running, deploymentID)
		}
	}
}
