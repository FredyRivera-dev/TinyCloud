package deployments_test

import (
	"testing"
	"time"

	"tinycloud/backend/internal/deployments"
)

func TestDeploymentLogsAndCursor(t *testing.T) {
	f := newFixture(t)
	project := f.project(slug("logs"))
	deployment, err := f.deploy(project.ID)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}

	for _, message := range []string{"$ docker compose build", "step 1", "step 2"} {
		if err := f.store.AddDeploymentLog(f.ctx, deployment.ID, "build", message); err != nil {
			t.Fatalf("add log %q: %v", message, err)
		}
	}
	if err := f.store.AddDeploymentLog(f.ctx, deployment.ID, "build", "   "); err != nil {
		t.Fatalf("add empty log: %v", err)
	}

	logs, err := f.store.DeploymentLogs(f.ctx, deployment.ID, 0, 2)
	if err != nil {
		t.Fatalf("list logs: %v", err)
	}
	if len(logs) != 2 || logs[0].Message != "$ docker compose build" || logs[1].Message != "step 1" {
		t.Fatalf("unexpected logs: %+v", logs)
	}

	rest, err := f.store.DeploymentLogs(f.ctx, deployment.ID, logs[1].ID, 10)
	if err != nil {
		t.Fatalf("list logs after cursor: %v", err)
	}
	if len(rest) != 1 || rest[0].Message != "step 2" {
		t.Fatalf("unexpected logs after cursor: %+v", rest)
	}
}

func TestContainerLogsDeduplicateAndResume(t *testing.T) {
	f := newFixture(t)
	project := f.project(slug("ctrlogs"))
	deployment, err := f.deploy(project.ID)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	containerID := slug("ctr")
	deploymentID := deployment.ID
	loggedAt := time.Now().UTC().Truncate(time.Microsecond)

	entry := deployments.ContainerLog{
		ProjectID:     project.ID,
		DeploymentID:  &deploymentID,
		ContainerID:   containerID,
		ContainerName: "shop-web-1",
		Service:       "web",
		Message:       "server started",
		LoggedAt:      loggedAt,
	}
	next := entry
	next.Message = "listening on :3000"
	next.LoggedAt = loggedAt.Add(time.Second)
	if err := f.store.InsertContainerLogs(f.ctx, []deployments.ContainerLog{entry, next}); err != nil {
		t.Fatalf("insert container logs: %v", err)
	}
	// The collector may replay the last line after a reconnect; the dedupe
	// index must keep the stored stream unique.
	if err := f.store.InsertContainerLogs(f.ctx, []deployments.ContainerLog{entry, next}); err != nil {
		t.Fatalf("reinsert container logs: %v", err)
	}

	logs, err := f.store.ContainerLogs(f.ctx, project.ID, containerID, 0, 10)
	if err != nil {
		t.Fatalf("list container logs: %v", err)
	}
	if len(logs) != 2 || logs[0].Message != "server started" || logs[1].Message != "listening on :3000" {
		t.Fatalf("unexpected container logs: %+v", logs)
	}

	// A fresh viewer gets only the tail, oldest first.
	tail, err := f.store.ContainerLogs(f.ctx, project.ID, containerID, 0, 1)
	if err != nil {
		t.Fatalf("list container log tail: %v", err)
	}
	if len(tail) != 1 || tail[0].Message != "listening on :3000" {
		t.Fatalf("unexpected container log tail: %+v", tail)
	}

	resumed, err := f.store.ContainerLogs(f.ctx, project.ID, containerID, logs[0].ID, 10)
	if err != nil {
		t.Fatalf("resume container logs: %v", err)
	}
	if len(resumed) != 1 || resumed[0].Message != "listening on :3000" {
		t.Fatalf("unexpected resumed container logs: %+v", resumed)
	}

	latest, found, err := f.store.LatestContainerLogTime(f.ctx, containerID)
	if err != nil || !found {
		t.Fatalf("latest log time: found=%v err=%v", found, err)
	}
	if !latest.Equal(next.LoggedAt) {
		t.Fatalf("latest = %s, want %s", latest, next.LoggedAt)
	}

	other, err := f.store.ContainerLogs(f.ctx, project.ID, "another-container", 0, 10)
	if err != nil {
		t.Fatalf("list filtered logs: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("unexpected filtered logs: %+v", other)
	}
}
