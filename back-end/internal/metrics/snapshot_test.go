package metrics

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func TestSnapshotCollectsAPIMetricsAndScrapesDeployer(t *testing.T) {
	apiMetrics := New("api", "1.2.3")
	apiMetrics.ObserveHTTP("GET", "/projects/{id}", 200, 20*time.Millisecond)
	apiMetrics.ObserveHTTP("GET", "/projects/{id}", 500, 40*time.Millisecond)
	apiMetrics.ObserveHTTP("POST", "/projects/{id}", 404, 10*time.Millisecond)
	apiMetrics.HTTPInFlightInc()
	apiMetrics.SSEStreamStarted()
	apiMetrics.SSEStreamRejected()
	apiMetrics.ObserveBackup(nil, 2*time.Second)
	apiMetrics.ObserveBackup(errors.New("dump failed"), time.Second)

	deployerMetrics := New("deployer", "2.0.0")
	deployerMetrics.SetDeployerWorkers(3)
	deployerMetrics.DeployerDeploymentStarted()
	deployerMetrics.DeployerCommandStarted()
	stopLoop := deployerMetrics.DeployerLoopStarted("deploy")
	defer stopLoop()
	deployerMetrics.ObserveDeployerHeartbeat(nil)
	deployerMetrics.ObserveDeployerHeartbeat(errors.New("db down"))

	server := httptest.NewServer(deployerMetrics.Handler())
	defer server.Close()

	now := time.Now().UTC()
	snapshot, err := apiMetrics.Snapshot(context.Background(), SnapshotOptions{
		DeployerURL: server.URL + "/metrics",
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !snapshot.CapturedAt.Equal(now) {
		t.Fatalf("captured_at = %v, want %v", snapshot.CapturedAt, now)
	}
	if snapshot.API.Version != "1.2.3" {
		t.Fatalf("api version = %q", snapshot.API.Version)
	}
	if snapshot.API.GoVersion == "" || snapshot.API.Goroutines <= 0 {
		t.Fatalf("missing Go process metrics: %+v", snapshot.API)
	}
	if snapshot.API.RequestsTotal != 3 || snapshot.API.ClientErrorsTotal != 1 || snapshot.API.ServerErrorsTotal != 1 {
		t.Fatalf("unexpected request totals: %+v", snapshot.API)
	}
	if snapshot.API.RequestsInFlight != 1 || snapshot.API.SSEStreamsActive != 1 || snapshot.API.SSEStreamsRejectedTotal != 1 {
		t.Fatalf("unexpected in-flight/SSE metrics: %+v", snapshot.API)
	}
	if math.Abs(snapshot.API.AvgRequestDurationMS-23.333333) > 0.01 {
		t.Fatalf("avg duration = %v ms, want ~23.33 ms", snapshot.API.AvgRequestDurationMS)
	}
	if len(snapshot.HTTPRoutes) != 2 {
		t.Fatalf("http routes = %d, want 2", len(snapshot.HTTPRoutes))
	}
	if got := snapshot.HTTPRoutes[0]; got.Method != "GET" || got.Route != "/projects/{id}" || got.Requests != 2 || got.ServerErrors != 1 || math.Abs(got.AvgDurationMS-30) > 0.01 {
		t.Fatalf("unexpected first route: %+v", got)
	}
	if got := snapshot.HTTPRoutes[1]; got.Method != "POST" || got.ClientErrors != 1 || math.Abs(got.AvgDurationMS-10) > 0.01 {
		t.Fatalf("unexpected second route: %+v", got)
	}

	if snapshot.Backups.SuccessTotal != 1 || snapshot.Backups.FailureTotal != 1 || snapshot.Backups.LastSuccessAt == nil {
		t.Fatalf("unexpected backup snapshot: %+v", snapshot.Backups)
	}
	if snapshot.Backups.LastDurationSeconds != 1 {
		t.Fatalf("last backup duration = %v, want 1", snapshot.Backups.LastDurationSeconds)
	}

	dep := snapshot.Deployer
	if !dep.Configured || !dep.Reachable || dep.Version != "2.0.0" {
		t.Fatalf("unexpected deployer metadata: %+v", dep)
	}
	if dep.Workers != 3 || dep.ActiveDeployments != 1 || dep.ActiveCommands != 1 {
		t.Fatalf("unexpected deployer gauges: %+v", dep)
	}
	if dep.HeartbeatAt == nil || dep.HeartbeatSuccessTotal != 1 || dep.HeartbeatFailureTotal != 1 {
		t.Fatalf("unexpected deployer heartbeat: %+v", dep)
	}
	if len(dep.Loops) != 1 || dep.Loops[0].Action != "deploy" || dep.Loops[0].Count != 1 {
		t.Fatalf("unexpected deployer loops: %+v", dep.Loops)
	}
}

func TestSnapshotParsesQueueDatabaseAndBackupMetrics(t *testing.T) {
	queue := newQueueCollectorWithQuery(func(context.Context) (queueSnapshot, error) {
		return queueSnapshot{
			deploymentsQueued:   2,
			deploymentsRunning:  1,
			deploymentsAwaiting: 3,
			deploymentsCancel:   4,
			deploymentsExpired:  5,
			commandsQueued:      6,
			commandsRunning:     7,
			commandsCancel:      8,
			commandsExpired:     9,
			jobsQueued:          10,
			jobsRunning:         11,
			jobsExpired:         12,
			deployersOnline:     2,
		}, nil
	})
	registry := prometheus.NewRegistry()
	registry.MustRegister(queue)

	poolConns := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "tinycloud_db_pool_connections",
		Help: "test pool",
	}, []string{"status"})
	poolConns.WithLabelValues("acquired").Set(2)
	poolConns.WithLabelValues("idle").Set(3)
	poolConns.WithLabelValues("total").Set(5)
	poolConns.WithLabelValues("max").Set(10)
	registry.MustRegister(poolConns)

	lastSuccess := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "tinycloud_backup_last_success_timestamp_seconds",
		Help: "test backup",
	})
	lastSuccess.Set(1700000000.5)
	lastDuration := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "tinycloud_backup_last_duration_seconds",
		Help: "test backup duration",
	})
	lastDuration.Set(2.5)
	runs := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "tinycloud_backup_runs_total",
		Help: "test backup runs",
	}, []string{"result"})
	runs.WithLabelValues("success").Add(3)
	runs.WithLabelValues("failure").Add(1)
	registry.MustRegister(lastSuccess, lastDuration, runs)

	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	snapshot := snapshotFromFamilies(families, time.Unix(1800000000, 0).UTC())
	q := snapshot.Queues
	if !q.CollectionOK || q.DeployersOnline != 2 {
		t.Fatalf("unexpected collection metadata: %+v", q)
	}
	if q.Deployments.Queued != 2 || q.Deployments.Running != 1 || q.Deployments.AwaitingConfirmation != 3 {
		t.Fatalf("unexpected deployment queue: %+v", q.Deployments)
	}
	if q.Commands.Queued != 6 || q.Commands.Running != 7 {
		t.Fatalf("unexpected command queue: %+v", q.Commands)
	}
	if q.DatabaseJobs.Queued != 10 || q.DatabaseJobs.Running != 11 {
		t.Fatalf("unexpected database queue: %+v", q.DatabaseJobs)
	}
	if q.CancellationsPending.Deployments != 4 || q.CancellationsPending.Commands != 8 {
		t.Fatalf("unexpected cancellations: %+v", q.CancellationsPending)
	}
	if q.LeasesExpired.Deployments != 5 || q.LeasesExpired.Commands != 9 || q.LeasesExpired.DatabaseJobs != 12 {
		t.Fatalf("unexpected expired leases: %+v", q.LeasesExpired)
	}
	if snapshot.Database.ConnectionsAcquired != 2 || snapshot.Database.ConnectionsIdle != 3 ||
		snapshot.Database.ConnectionsTotal != 5 || snapshot.Database.ConnectionsMax != 10 {
		t.Fatalf("unexpected database snapshot: %+v", snapshot.Database)
	}
	if snapshot.Backups.SuccessTotal != 3 || snapshot.Backups.FailureTotal != 1 || snapshot.Backups.LastDurationSeconds != 2.5 {
		t.Fatalf("unexpected backup snapshot: %+v", snapshot.Backups)
	}
	if snapshot.Backups.LastSuccessAt == nil || snapshot.Backups.LastSuccessAt.Unix() != 1700000000 {
		t.Fatalf("unexpected backup timestamp: %+v", snapshot.Backups.LastSuccessAt)
	}
}

func TestSnapshotMarksQueueCollectionFailure(t *testing.T) {
	queue := newQueueCollectorWithQuery(func(context.Context) (queueSnapshot, error) {
		return queueSnapshot{}, errors.New("database unavailable")
	})
	registry := prometheus.NewRegistry()
	registry.MustRegister(queue)
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	snapshot := snapshotFromFamilies(families, time.Now())
	if snapshot.Queues.CollectionOK {
		t.Fatalf("collection_ok must be false: %+v", snapshot.Queues)
	}
	if snapshot.Queues.Deployments != (QueueBreakdown{}) {
		t.Fatalf("queue gauges should be absent on failure: %+v", snapshot.Queues)
	}
}

func TestSnapshotDeployerNotConfiguredOrUnreachable(t *testing.T) {
	apiMetrics := New("api", "dev")
	snapshot, err := apiMetrics.Snapshot(context.Background(), SnapshotOptions{})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snapshot.Deployer.Configured || snapshot.Deployer.Reachable {
		t.Fatalf("deployer must be not configured: %+v", snapshot.Deployer)
	}
	if snapshot.Deployer.Loops == nil || snapshot.HTTPRoutes == nil {
		t.Fatal("snapshot slices must be non-nil")
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	snapshot, err = apiMetrics.Snapshot(context.Background(), SnapshotOptions{DeployerURL: server.URL})
	if err != nil {
		t.Fatalf("Snapshot with unreachable deployer: %v", err)
	}
	if !snapshot.Deployer.Configured || snapshot.Deployer.Reachable {
		t.Fatalf("deployer should be configured but unreachable: %+v", snapshot.Deployer)
	}
	if snapshot.API.Version != "dev" {
		t.Fatalf("API snapshot must survive deployer failure: %+v", snapshot.API)
	}
}

func TestSnapshotEmptyMetrics(t *testing.T) {
	var nilMetrics *Metrics
	snapshot, err := nilMetrics.Snapshot(context.Background(), SnapshotOptions{})
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snapshot.HTTPRoutes == nil || snapshot.Deployer.Loops == nil {
		t.Fatal("snapshot slices must be non-nil")
	}
}
