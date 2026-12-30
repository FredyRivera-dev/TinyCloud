package metrics

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"tinycloud/backend/internal/hoststats"
)

func scrapeText(t *testing.T, gatherer prometheus.Gatherer) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	promhttp.HandlerFor(gatherer, promhttp.HandlerOpts{}).ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	if recorder.Code != 200 {
		t.Fatalf("scrape status = %d, want 200", recorder.Code)
	}
	return recorder.Body.String()
}

func TestMetricsExposeInstruments(t *testing.T) {
	m := New("api", "1.2.3")
	m.ObserveHTTP("GET", "/projects/{id}", 200, 25*time.Millisecond)
	m.HTTPInFlightInc()
	m.HTTPInFlightDec()
	m.SSEStreamStarted()
	m.SSEStreamFinished()
	m.SSEStreamRejected()
	m.ObserveDeployerHeartbeat(nil)
	m.ObserveDeployerHeartbeat(errors.New("db down"))
	m.SetDeployerWorkers(3)
	m.DeployerDeploymentStarted()
	m.DeployerDeploymentFinished()
	m.DeployerCommandStarted()
	m.DeployerCommandFinished()
	stopLoop := m.DeployerLoopStarted("deploy")
	stopLoop()
	m.ObserveBackup(nil, 2*time.Second)
	m.ObserveBackup(errors.New("dump failed"), time.Second)

	recorder := httptest.NewRecorder()
	m.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	if recorder.Code != 200 {
		t.Fatalf("metrics status = %d, want 200", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		`tinycloud_build_info{component="api",version="1.2.3"} 1`,
		`tinycloud_http_requests_total{method="GET",route="/projects/{id}",status="200"} 1`,
		`tinycloud_http_request_duration_seconds_bucket`,
		`tinycloud_sse_streams_rejected_total 1`,
		`tinycloud_deployer_heartbeat_timestamp_seconds`,
		`tinycloud_deployer_heartbeat_total{result="success"} 1`,
		`tinycloud_deployer_heartbeat_total{result="failure"} 1`,
		`tinycloud_deployer_workers 3`,
		`tinycloud_deployer_loops{action="deploy"} 0`,
		`tinycloud_backup_runs_total{result="success"} 1`,
		`tinycloud_backup_runs_total{result="failure"} 1`,
		`tinycloud_backup_last_success_timestamp_seconds`,
		`go_goroutines`,
		`process_cpu_seconds_total`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics body missing %q", want)
		}
	}

	var nilMetrics *Metrics
	nilMetrics.ObserveHTTP("GET", "/", 200, time.Millisecond)
	nilMetrics.SSEStreamStarted()
	nilMetrics.ObserveDeployerHeartbeat(nil)
	stop := nilMetrics.DeployerLoopStarted("deploy")
	stop()
	if nilMetrics.Handler() == nil {
		t.Fatal("nil Metrics handler must be non-nil")
	}
}

func TestQueueCollectorReportsSnapshotAndFailure(t *testing.T) {
	snapshot := queueSnapshot{
		deploymentsQueued:   2,
		deploymentsRunning:  1,
		deploymentsAwaiting: 3,
		deploymentsCancel:   1,
		deploymentsExpired:  1,
		commandsQueued:      4,
		commandsRunning:     2,
		commandsCancel:      1,
		commandsExpired:     1,
		jobsQueued:          5,
		jobsRunning:         1,
		jobsExpired:         1,
		deployersOnline:     2,
	}
	fail := false
	collector := newQueueCollectorWithQuery(func(ctx context.Context) (queueSnapshot, error) {
		if fail {
			return queueSnapshot{}, errors.New("database down")
		}
		return snapshot, nil
	})
	registry := prometheus.NewRegistry()
	registry.MustRegister(collector)
	text := scrapeText(t, registry)
	for _, want := range []string{
		`tinycloud_deployments{status="queued"} 2`,
		`tinycloud_deployments{status="running"} 1`,
		`tinycloud_deployments{status="awaiting_confirmation"} 3`,
		`tinycloud_project_commands{status="queued"} 4`,
		`tinycloud_database_jobs{status="running"} 1`,
		`tinycloud_queue_cancellations_pending{queue="deployments"} 1`,
		`tinycloud_queue_cancellations_pending{queue="project_commands"} 1`,
		`tinycloud_queue_leases_expired{queue="deployments"} 1`,
		`tinycloud_queue_leases_expired{queue="project_commands"} 1`,
		`tinycloud_queue_leases_expired{queue="database_jobs"} 1`,
		`tinycloud_deployers_online 2`,
		`tinycloud_queue_collection_ok 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("queue metrics missing %q:\n%s", want, text)
		}
	}

	fail = true
	gathered, err := registry.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	foundOK := false
	foundDeployments := false
	for _, family := range gathered {
		switch family.GetName() {
		case "tinycloud_queue_collection_ok":
			foundOK = true
			if got := family.GetMetric()[0].GetGauge().GetValue(); got != 0 {
				t.Fatalf("collection_ok = %v, want 0", got)
			}
		case "tinycloud_deployments":
			foundDeployments = true
		}
	}
	if !foundOK {
		t.Fatal("collection_ok metric missing on failure")
	}
	if foundDeployments {
		t.Fatal("queue gauges must be omitted when the snapshot query fails")
	}
}

func TestHostCollectorCachesAndKeepsStaleSample(t *testing.T) {
	now := time.Unix(1000, 0)
	calls := 0
	sampleErr := error(nil)
	collector := newHostCollectorWithSampler(func() (hoststats.Sample, error) {
		calls++
		if sampleErr != nil {
			return hoststats.Sample{}, sampleErr
		}
		return hoststats.Sample{
			CPUUsagePct:    12.5,
			CPULoad1:       0.5,
			CPULoad5:       0.25,
			CPULoad15:      0.1,
			NCPU:           4,
			MemTotalMB:     1024,
			MemUsedMB:      512,
			MemAvailableMB: 512,
			DiskTotalGB:    10,
			DiskUsedGB:     4,
			UptimeSeconds:  3600,
		}, nil
	}, time.Minute, func() time.Time { return now })
	registry := prometheus.NewRegistry()
	registry.MustRegister(collector)

	text := scrapeText(t, registry)
	if calls != 1 {
		t.Fatalf("sample calls = %d, want 1", calls)
	}
	if !strings.Contains(text, "tinycloud_host_cpu_usage_percent") || !strings.Contains(text, "tinycloud_host_memory_total_bytes") {
		t.Fatalf("host metrics missing:\n%s", text)
	}
	if !strings.Contains(text, "tinycloud_host_memory_total_bytes 1.073741824e+09") {
		t.Fatalf("memory total bytes not converted from MB:\n%s", text)
	}

	now = now.Add(30 * time.Second)
	_ = scrapeText(t, registry)
	if calls != 1 {
		t.Fatalf("sample calls within ttl = %d, want 1", calls)
	}

	now = now.Add(time.Minute)
	sampleErr = errors.New("proc unavailable")
	text = scrapeText(t, registry)
	if calls != 2 {
		t.Fatalf("sample calls after ttl = %d, want 2", calls)
	}
	if !strings.Contains(text, "tinycloud_host_collection_ok") {
		t.Fatalf("collection_ok missing:\n%s", text)
	}
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() == "tinycloud_host_collection_ok" {
			if got := family.GetMetric()[0].GetGauge().GetValue(); got != 0 {
				t.Fatalf("collection_ok = %v, want 0 for stale sample", got)
			}
		}
	}
	if !strings.Contains(text, "tinycloud_host_cpu_usage_percent") {
		t.Fatalf("stale host sample should still be exposed:\n%s", text)
	}
}

func TestServeDisabledAndInvalidAddress(t *testing.T) {
	if err := Serve(context.Background(), "", New("api", "dev"), nil); err != nil {
		t.Fatalf("disabled metrics server returned error: %v", err)
	}
	if err := Serve(context.Background(), "not-an-address", New("api", "dev"), nil); err == nil {
		t.Fatal("invalid metrics address must fail")
	}
}
