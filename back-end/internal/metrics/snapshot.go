package metrics

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

const (
	defaultDeployerScrapeTimeout = 2 * time.Second
	maxDeployerMetricsBytes      = 4 << 20
)

// SnapshotOptions configures a metrics snapshot. DeployerURL is the deployer's
// internal Prometheus endpoint; when empty the deployer section is reported as
// not configured instead of failing the request.
type SnapshotOptions struct {
	DeployerURL string
	Client      *http.Client
	Now         func() time.Time
}

// Snapshot is the structured view of the Prometheus metrics used by the admin
// Stats dashboard. Prometheus remains the source of truth for external
// scrapers; this shape only makes the same data easy to render in the UI.
type Snapshot struct {
	CapturedAt time.Time           `json:"captured_at"`
	API        APISnapshot         `json:"api"`
	Deployer   DeployerSnapshot    `json:"deployer"`
	Database   DatabaseSnapshot    `json:"database"`
	Queues     QueuesSnapshot      `json:"queues"`
	Backups    BackupsSnapshot     `json:"backups"`
	HTTPRoutes []HTTPRouteSnapshot `json:"http_routes"`
}

type APISnapshot struct {
	Version                 string  `json:"version"`
	GoVersion               string  `json:"go_version"`
	UptimeSeconds           float64 `json:"uptime_seconds"`
	Goroutines              int64   `json:"goroutines"`
	MemoryBytes             int64   `json:"memory_bytes"`
	RequestsTotal           int64   `json:"requests_total"`
	RequestsInFlight        int64   `json:"requests_in_flight"`
	ClientErrorsTotal       int64   `json:"client_errors_total"`
	ServerErrorsTotal       int64   `json:"server_errors_total"`
	AvgRequestDurationMS    float64 `json:"avg_request_duration_ms"`
	SSEStreamsActive        int64   `json:"sse_streams_active"`
	SSEStreamsRejectedTotal int64   `json:"sse_streams_rejected_total"`
}

type DeployerSnapshot struct {
	Configured            bool           `json:"configured"`
	Reachable             bool           `json:"reachable"`
	Version               string         `json:"version"`
	HeartbeatAt           *time.Time     `json:"heartbeat_at"`
	HeartbeatSuccessTotal int64          `json:"heartbeat_success_total"`
	HeartbeatFailureTotal int64          `json:"heartbeat_failure_total"`
	Workers               int64          `json:"workers"`
	ActiveDeployments     int64          `json:"active_deployments"`
	ActiveCommands        int64          `json:"active_commands"`
	Loops                 []DeployerLoop `json:"loops"`
}

type DeployerLoop struct {
	Action string `json:"action"`
	Count  int64  `json:"count"`
}

type DatabaseSnapshot struct {
	ConnectionsAcquired int64 `json:"connections_acquired"`
	ConnectionsIdle     int64 `json:"connections_idle"`
	ConnectionsTotal    int64 `json:"connections_total"`
	ConnectionsMax      int64 `json:"connections_max"`
}

type QueueBreakdown struct {
	Queued               int64 `json:"queued"`
	Running              int64 `json:"running"`
	AwaitingConfirmation int64 `json:"awaiting_confirmation"`
}

type QueueCancellations struct {
	Deployments int64 `json:"deployments"`
	Commands    int64 `json:"commands"`
}

type QueueExpiredLeases struct {
	Deployments  int64 `json:"deployments"`
	Commands     int64 `json:"commands"`
	DatabaseJobs int64 `json:"database_jobs"`
}

type QueuesSnapshot struct {
	CollectionOK         bool               `json:"collection_ok"`
	Deployments          QueueBreakdown     `json:"deployments"`
	Commands             QueueBreakdown     `json:"commands"`
	DatabaseJobs         QueueBreakdown     `json:"database_jobs"`
	CancellationsPending QueueCancellations `json:"cancellations_pending"`
	LeasesExpired        QueueExpiredLeases `json:"leases_expired"`
	DeployersOnline      int64              `json:"deployers_online"`
}

type BackupsSnapshot struct {
	LastSuccessAt       *time.Time `json:"last_success_at"`
	LastDurationSeconds float64    `json:"last_duration_seconds"`
	SuccessTotal        int64      `json:"success_total"`
	FailureTotal        int64      `json:"failure_total"`
}

type HTTPRouteSnapshot struct {
	Method        string  `json:"method"`
	Route         string  `json:"route"`
	Requests      int64   `json:"requests"`
	ClientErrors  int64   `json:"client_errors"`
	ServerErrors  int64   `json:"server_errors"`
	AvgDurationMS float64 `json:"avg_duration_ms"`
}

// Snapshot gathers the API registry and, when configured, scrapes the deployer
// endpoint. A deployer scrape failure only marks the deployer section as
// unreachable; the API and queue snapshot is still returned.
func (m *Metrics) Snapshot(ctx context.Context, opts SnapshotOptions) (Snapshot, error) {
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	capturedAt := now().UTC()

	snap := emptySnapshot(capturedAt)
	if m != nil && m.registry != nil {
		families, err := m.registry.Gather()
		if err != nil {
			return Snapshot{}, err
		}
		snap = snapshotFromFamilies(families, capturedAt)
	}

	deployerURL := strings.TrimSpace(opts.DeployerURL)
	snap.Deployer.Configured = deployerURL != ""
	snap.Deployer.Loops = []DeployerLoop{}
	if deployerURL != "" {
		deployer, err := scrapeDeployer(ctx, deployerURL, opts.Client)
		if err == nil {
			deployer.Configured = true
			snap.Deployer = deployer
		}
	}
	return snap, nil
}

func emptySnapshot(capturedAt time.Time) Snapshot {
	return Snapshot{
		CapturedAt: capturedAt,
		Deployer: DeployerSnapshot{
			Loops: []DeployerLoop{},
		},
		HTTPRoutes: []HTTPRouteSnapshot{},
	}
}

func scrapeDeployer(ctx context.Context, rawURL string, client *http.Client) (DeployerSnapshot, error) {
	if client == nil {
		client = &http.Client{Timeout: defaultDeployerScrapeTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return DeployerSnapshot{}, err
	}
	req.Header.Set("Accept", "text/plain; version=0.0.4; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		return DeployerSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return DeployerSnapshot{}, fmt.Errorf("deployer metrics returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDeployerMetricsBytes+1))
	if err != nil {
		return DeployerSnapshot{}, err
	}
	if len(body) > maxDeployerMetricsBytes {
		return DeployerSnapshot{}, fmt.Errorf("deployer metrics response is too large")
	}
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(bytes.NewReader(body))
	if err != nil {
		return DeployerSnapshot{}, err
	}
	return deployerSnapshotFromFamilies(families), nil
}

func deployerSnapshotFromFamilies(families map[string]*dto.MetricFamily) DeployerSnapshot {
	snap := DeployerSnapshot{
		Reachable: true,
		Loops:     []DeployerLoop{},
	}
	if family := families["tinycloud_build_info"]; family != nil {
		for _, metric := range family.GetMetric() {
			labels := metricLabels(metric)
			if labels["component"] == "deployer" || labels["component"] == "" {
				snap.Version = labels["version"]
				if snap.Version != "" {
					break
				}
			}
		}
	}
	if value, ok := gaugeValue(families["tinycloud_deployer_heartbeat_timestamp_seconds"]); ok && value > 0 {
		snap.HeartbeatAt = unixSecondsTime(value)
	}
	if family := families["tinycloud_deployer_heartbeat_total"]; family != nil {
		for _, metric := range family.GetMetric() {
			value := counterValue(metric)
			switch metricLabels(metric)["result"] {
			case "success":
				snap.HeartbeatSuccessTotal = int64(math.Round(value))
			case "failure":
				snap.HeartbeatFailureTotal = int64(math.Round(value))
			}
		}
	}
	snap.Workers = roundedGauge(families["tinycloud_deployer_workers"])
	snap.ActiveDeployments = roundedGauge(families["tinycloud_deployer_active_deployments"])
	snap.ActiveCommands = roundedGauge(families["tinycloud_deployer_active_commands"])

	if family := families["tinycloud_deployer_loops"]; family != nil {
		for _, metric := range family.GetMetric() {
			snap.Loops = append(snap.Loops, DeployerLoop{
				Action: metricLabels(metric)["action"],
				Count:  int64(math.Round(gaugeMetricValue(metric))),
			})
		}
		sort.Slice(snap.Loops, func(i, j int) bool {
			return snap.Loops[i].Action < snap.Loops[j].Action
		})
	}
	return snap
}

func snapshotFromFamilies(families []*dto.MetricFamily, capturedAt time.Time) Snapshot {
	snap := emptySnapshot(capturedAt)
	byName := make(map[string]*dto.MetricFamily, len(families))
	for _, family := range families {
		byName[family.GetName()] = family
	}

	// API build and process metrics.
	if family := byName["tinycloud_build_info"]; family != nil {
		for _, metric := range family.GetMetric() {
			labels := metricLabels(metric)
			if labels["component"] == "api" || labels["component"] == "" {
				snap.API.Version = labels["version"]
				if snap.API.Version != "" {
					break
				}
			}
		}
	}
	if family := byName["go_info"]; family != nil {
		if metric := firstMetric(family); metric != nil {
			snap.API.GoVersion = metricLabels(metric)["version"]
		}
	}
	if family := byName["go_goroutines"]; family != nil {
		snap.API.Goroutines = roundedGauge(family)
	}
	if family := byName["process_resident_memory_bytes"]; family != nil {
		snap.API.MemoryBytes = roundedGauge(family)
	}
	if family := byName["process_start_time_seconds"]; family != nil {
		start := floatGauge(family)
		if start > 0 {
			startedAt := *unixSecondsTime(start)
			uptime := capturedAt.Sub(startedAt).Seconds()
			if uptime > 0 {
				snap.API.UptimeSeconds = uptime
			}
		}
	}
	if family := byName["tinycloud_http_requests_in_flight"]; family != nil {
		snap.API.RequestsInFlight = roundedGauge(family)
	}
	if family := byName["tinycloud_sse_streams_active"]; family != nil {
		snap.API.SSEStreamsActive = roundedGauge(family)
	}
	if family := byName["tinycloud_sse_streams_rejected_total"]; family != nil {
		snap.API.SSEStreamsRejectedTotal = roundedCounter(family)
	}

	type routeKey struct {
		method string
		route  string
	}
	type routeAcc struct {
		method        string
		route         string
		requests      float64
		clientErrors  float64
		serverErrors  float64
		durationSum   float64
		durationCount float64
	}
	routes := map[routeKey]*routeAcc{}
	var (
		requestsTotal float64
		clientErrors  float64
		serverErrors  float64
		durationSum   float64
		durationCount float64
	)
	if family := byName["tinycloud_http_requests_total"]; family != nil {
		for _, metric := range family.GetMetric() {
			labels := metricLabels(metric)
			value := counterValue(metric)
			key := routeKey{method: labels["method"], route: labels["route"]}
			acc := routes[key]
			if acc == nil {
				acc = &routeAcc{method: key.method, route: key.route}
				routes[key] = acc
			}
			acc.requests += value
			requestsTotal += value

			status, _ := strconv.Atoi(labels["status"])
			switch {
			case status >= 500 && status <= 599:
				acc.serverErrors += value
				serverErrors += value
			case status >= 400 && status <= 499:
				acc.clientErrors += value
				clientErrors += value
			}
		}
	}
	if family := byName["tinycloud_http_request_duration_seconds"]; family != nil {
		for _, metric := range family.GetMetric() {
			labels := metricLabels(metric)
			key := routeKey{method: labels["method"], route: labels["route"]}
			acc := routes[key]
			if acc == nil {
				acc = &routeAcc{method: key.method, route: key.route}
				routes[key] = acc
			}
			hist := metric.GetHistogram()
			if hist == nil {
				continue
			}
			acc.durationSum += hist.GetSampleSum()
			acc.durationCount += float64(hist.GetSampleCount())
			durationSum += hist.GetSampleSum()
			durationCount += float64(hist.GetSampleCount())
		}
	}
	snap.API.RequestsTotal = int64(math.Round(requestsTotal))
	snap.API.ClientErrorsTotal = int64(math.Round(clientErrors))
	snap.API.ServerErrorsTotal = int64(math.Round(serverErrors))
	if durationCount > 0 {
		snap.API.AvgRequestDurationMS = (durationSum / durationCount) * 1000
	}
	for _, acc := range routes {
		route := HTTPRouteSnapshot{
			Method:       acc.method,
			Route:        acc.route,
			Requests:     int64(math.Round(acc.requests)),
			ClientErrors: int64(math.Round(acc.clientErrors)),
			ServerErrors: int64(math.Round(acc.serverErrors)),
		}
		if acc.durationCount > 0 {
			route.AvgDurationMS = (acc.durationSum / acc.durationCount) * 1000
		}
		snap.HTTPRoutes = append(snap.HTTPRoutes, route)
	}
	sort.Slice(snap.HTTPRoutes, func(i, j int) bool {
		if snap.HTTPRoutes[i].Requests != snap.HTTPRoutes[j].Requests {
			return snap.HTTPRoutes[i].Requests > snap.HTTPRoutes[j].Requests
		}
		if snap.HTTPRoutes[i].Route != snap.HTTPRoutes[j].Route {
			return snap.HTTPRoutes[i].Route < snap.HTTPRoutes[j].Route
		}
		return snap.HTTPRoutes[i].Method < snap.HTTPRoutes[j].Method
	})

	// Database pool.
	if family := byName["tinycloud_db_pool_connections"]; family != nil {
		for _, metric := range family.GetMetric() {
			value := int64(math.Round(gaugeMetricValue(metric)))
			switch metricLabels(metric)["status"] {
			case "acquired":
				snap.Database.ConnectionsAcquired = value
			case "idle":
				snap.Database.ConnectionsIdle = value
			case "total":
				snap.Database.ConnectionsTotal = value
			case "max":
				snap.Database.ConnectionsMax = value
			}
		}
	}

	// Queues and leases.
	if family := byName["tinycloud_queue_collection_ok"]; family != nil {
		snap.Queues.CollectionOK = floatGauge(family) >= 0.5
	}
	parseQueueBreakdown(byName["tinycloud_deployments"], &snap.Queues.Deployments, true)
	parseQueueBreakdown(byName["tinycloud_project_commands"], &snap.Queues.Commands, false)
	parseQueueBreakdown(byName["tinycloud_database_jobs"], &snap.Queues.DatabaseJobs, false)
	if family := byName["tinycloud_queue_cancellations_pending"]; family != nil {
		for _, metric := range family.GetMetric() {
			value := int64(math.Round(gaugeMetricValue(metric)))
			switch metricLabels(metric)["queue"] {
			case "deployments":
				snap.Queues.CancellationsPending.Deployments = value
			case "project_commands":
				snap.Queues.CancellationsPending.Commands = value
			}
		}
	}
	if family := byName["tinycloud_queue_leases_expired"]; family != nil {
		for _, metric := range family.GetMetric() {
			value := int64(math.Round(gaugeMetricValue(metric)))
			switch metricLabels(metric)["queue"] {
			case "deployments":
				snap.Queues.LeasesExpired.Deployments = value
			case "project_commands":
				snap.Queues.LeasesExpired.Commands = value
			case "database_jobs":
				snap.Queues.LeasesExpired.DatabaseJobs = value
			}
		}
	}
	if family := byName["tinycloud_deployers_online"]; family != nil {
		snap.Queues.DeployersOnline = roundedGauge(family)
	}

	// Backups.
	if family := byName["tinycloud_backup_last_success_timestamp_seconds"]; family != nil {
		if value := floatGauge(family); value > 0 {
			snap.Backups.LastSuccessAt = unixSecondsTime(value)
		}
	}
	if family := byName["tinycloud_backup_last_duration_seconds"]; family != nil {
		snap.Backups.LastDurationSeconds = floatGauge(family)
	}
	if family := byName["tinycloud_backup_runs_total"]; family != nil {
		for _, metric := range family.GetMetric() {
			value := int64(math.Round(counterValue(metric)))
			switch metricLabels(metric)["result"] {
			case "success":
				snap.Backups.SuccessTotal = value
			case "failure":
				snap.Backups.FailureTotal = value
			}
		}
	}
	return snap
}

func parseQueueBreakdown(family *dto.MetricFamily, out *QueueBreakdown, includeAwaiting bool) {
	if family == nil {
		return
	}
	for _, metric := range family.GetMetric() {
		value := int64(math.Round(gaugeMetricValue(metric)))
		switch metricLabels(metric)["status"] {
		case "queued":
			out.Queued = value
		case "running":
			out.Running = value
		case "awaiting_confirmation":
			if includeAwaiting {
				out.AwaitingConfirmation = value
			}
		}
	}
}

func metricLabels(metric *dto.Metric) map[string]string {
	labels := make(map[string]string, len(metric.GetLabel()))
	for _, pair := range metric.GetLabel() {
		labels[pair.GetName()] = pair.GetValue()
	}
	return labels
}

func firstMetric(family *dto.MetricFamily) *dto.Metric {
	if family == nil || len(family.GetMetric()) == 0 {
		return nil
	}
	return family.GetMetric()[0]
}

func gaugeMetricValue(metric *dto.Metric) float64 {
	if metric == nil || metric.GetGauge() == nil {
		return 0
	}
	return metric.GetGauge().GetValue()
}

func counterMetricValue(metric *dto.Metric) float64 {
	if metric == nil || metric.GetCounter() == nil {
		return 0
	}
	return metric.GetCounter().GetValue()
}

func gaugeValue(family *dto.MetricFamily) (float64, bool) {
	metric := firstMetric(family)
	if metric == nil || metric.GetGauge() == nil {
		return 0, false
	}
	return metric.GetGauge().GetValue(), true
}

func floatGauge(family *dto.MetricFamily) float64 {
	value, _ := gaugeValue(family)
	return value
}

func roundedGauge(family *dto.MetricFamily) int64 {
	if family == nil {
		return 0
	}
	return int64(math.Round(floatGauge(family)))
}

func roundedCounter(family *dto.MetricFamily) int64 {
	if family == nil {
		return 0
	}
	return int64(math.Round(counterValue(firstMetric(family))))
}

func counterValue(metric *dto.Metric) float64 {
	return counterMetricValue(metric)
}

func unixSecondsTime(seconds float64) *time.Time {
	whole, fractional := math.Modf(seconds)
	value := time.Unix(int64(whole), int64(math.Round(fractional*1e9))).UTC()
	return &value
}
