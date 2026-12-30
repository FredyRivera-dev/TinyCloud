// Package metrics defines the Prometheus instruments exposed by the TinyCloud
// API and deployer. The API serves them on its internal mux at /metrics; the
// deployer serves them on an optional internal listener. Neither endpoint is
// proxied by the public web app.
package metrics

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics owns one isolated Prometheus registry per process.
type Metrics struct {
	registry *prometheus.Registry

	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	httpInFlight prometheus.Gauge

	sseActive   prometheus.Gauge
	sseRejected prometheus.Counter

	deployerHeartbeatTimestamp prometheus.Gauge
	deployerHeartbeatTotal     *prometheus.CounterVec
	deployerActiveDeployments  prometheus.Gauge
	deployerActiveCommands     prometheus.Gauge
	deployerWorkers            prometheus.Gauge
	deployerLoops              *prometheus.GaugeVec

	backupRunsTotal    *prometheus.CounterVec
	backupLastSuccess  prometheus.Gauge
	backupLastDuration prometheus.Gauge
}

// New creates a registry with the standard Go/process collectors, build info
// and all application instruments. component is "api" or "deployer".
func New(component, version string) *Metrics {
	if component == "" {
		component = "tinycloud"
	}
	if version == "" {
		version = "dev"
	}
	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "tinycloud_build_info",
		Help: "TinyCloud build information; the value is always 1.",
	}, []string{"component", "version"})
	buildInfo.WithLabelValues(component, version).Set(1)
	registry.MustRegister(buildInfo)

	m := &Metrics{
		registry: registry,
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tinycloud_http_requests_total",
			Help: "HTTP requests handled by the API, labeled by canonical route pattern.",
		}, []string{"method", "route", "status"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "tinycloud_http_request_duration_seconds",
			Help:    "HTTP request latency in seconds, labeled by canonical route pattern.",
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30},
		}, []string{"method", "route", "status"}),
		httpInFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "tinycloud_http_requests_in_flight",
			Help: "HTTP requests currently being handled by the API.",
		}),

		sseActive: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "tinycloud_sse_streams_active",
			Help: "Server-Sent Events streams currently open on this API instance.",
		}),
		sseRejected: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "tinycloud_sse_streams_rejected_total",
			Help: "Server-Sent Events streams rejected because the concurrency limit was reached.",
		}),

		deployerHeartbeatTimestamp: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "tinycloud_deployer_heartbeat_timestamp_seconds",
			Help: "Unix timestamp of the last successful deployer heartbeat.",
		}),
		deployerHeartbeatTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tinycloud_deployer_heartbeat_total",
			Help: "Deployer heartbeat attempts by result.",
		}, []string{"result"}),
		deployerActiveDeployments: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "tinycloud_deployer_active_deployments",
			Help: "Deployments currently being processed by this deployer.",
		}),
		deployerActiveCommands: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "tinycloud_deployer_active_commands",
			Help: "Runtime commands currently being processed by this deployer.",
		}),
		deployerWorkers: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "tinycloud_deployer_workers",
			Help: "Configured deployment worker loops for this deployer.",
		}),
		deployerLoops: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "tinycloud_deployer_loops",
			Help: "Background loop goroutines currently running in this deployer, by action.",
		}, []string{"action"}),

		backupRunsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "tinycloud_backup_runs_total",
			Help: "Postgres backup attempts by result.",
		}, []string{"result"}),
		backupLastSuccess: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "tinycloud_backup_last_success_timestamp_seconds",
			Help: "Unix timestamp of the last successful Postgres backup.",
		}),
		backupLastDuration: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "tinycloud_backup_last_duration_seconds",
			Help: "Duration in seconds of the last completed Postgres backup attempt.",
		}),
	}

	registry.MustRegister(
		m.httpRequests,
		m.httpDuration,
		m.httpInFlight,
		m.sseActive,
		m.sseRejected,
		m.deployerHeartbeatTimestamp,
		m.deployerHeartbeatTotal,
		m.deployerActiveDeployments,
		m.deployerActiveCommands,
		m.deployerWorkers,
		m.deployerLoops,
		m.backupRunsTotal,
		m.backupLastSuccess,
		m.backupLastDuration,
	)
	return m
}

// Registry returns the underlying registry (useful in tests).
func (m *Metrics) Registry() *prometheus.Registry {
	if m == nil {
		return nil
	}
	return m.registry
}

// Handler returns the HTTP handler that serves the Prometheus exposition
// format for this registry.
func (m *Metrics) Handler() http.Handler {
	if m == nil || m.registry == nil {
		return http.NotFoundHandler()
	}
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Serve listens on addr and serves /metrics until ctx is cancelled. A nil or
// empty addr disables the server. The listener binds explicitly so callers can
// log the actual address when port 0 is used (tests).
func Serve(ctx context.Context, addr string, m *Metrics, logger *slog.Logger) error {
	if addr == "" {
		return nil
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", m.Handler())
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if logger != nil {
		logger.Info("metrics listening", "addr", listener.Addr().String())
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		<-done
		return nil
	}
	return err
}

// RegisterDatabase attaches pgx pool and queue/lease collectors for pool. It
// must be called at most once per Metrics value.
func (m *Metrics) RegisterDatabase(pool *pgxpool.Pool) {
	if m == nil || pool == nil || m.registry == nil {
		return
	}
	m.registry.MustRegister(newPoolCollector(pool), newQueueCollector(pool))
}

// RegisterHostStats attaches host CPU, load, memory, disk and uptime metrics.
// The sampler is cached for ttl so a scrape does not sleep on every request.
func (m *Metrics) RegisterHostStats(procDir, rootDir string, ttl time.Duration) {
	if m == nil || m.registry == nil {
		return
	}
	m.registry.MustRegister(NewHostCollector(procDir, rootDir, ttl))
}

func (m *Metrics) ObserveHTTP(method, route string, status int, duration time.Duration) {
	if m == nil {
		return
	}
	m.httpRequests.WithLabelValues(method, route, statusString(status)).Inc()
	m.httpDuration.WithLabelValues(method, route, statusString(status)).Observe(duration.Seconds())
}

func (m *Metrics) HTTPInFlightInc() {
	if m == nil {
		return
	}
	m.httpInFlight.Inc()
}

func (m *Metrics) HTTPInFlightDec() {
	if m == nil {
		return
	}
	m.httpInFlight.Dec()
}

func (m *Metrics) SSEStreamStarted() {
	if m == nil {
		return
	}
	m.sseActive.Inc()
}

func (m *Metrics) SSEStreamFinished() {
	if m == nil {
		return
	}
	m.sseActive.Dec()
}

func (m *Metrics) SSEStreamRejected() {
	if m == nil {
		return
	}
	m.sseRejected.Inc()
}

func (m *Metrics) ObserveDeployerHeartbeat(err error) {
	if m == nil {
		return
	}
	if err != nil {
		m.deployerHeartbeatTotal.WithLabelValues("failure").Inc()
		return
	}
	m.deployerHeartbeatTotal.WithLabelValues("success").Inc()
	m.deployerHeartbeatTimestamp.Set(float64(time.Now().UnixNano()) / 1e9)
}

func (m *Metrics) SetDeployerWorkers(workers int) {
	if m == nil {
		return
	}
	m.deployerWorkers.Set(float64(workers))
}

func (m *Metrics) DeployerDeploymentStarted() {
	if m == nil {
		return
	}
	m.deployerActiveDeployments.Inc()
}

func (m *Metrics) DeployerDeploymentFinished() {
	if m == nil {
		return
	}
	m.deployerActiveDeployments.Dec()
}

func (m *Metrics) DeployerCommandStarted() {
	if m == nil {
		return
	}
	m.deployerActiveCommands.Inc()
}

func (m *Metrics) DeployerCommandFinished() {
	if m == nil {
		return
	}
	m.deployerActiveCommands.Dec()
}

// DeployerLoopStarted increments the active loop gauge for action and returns
// a function that decrements it when the loop exits.
func (m *Metrics) DeployerLoopStarted(action string) func() {
	if m == nil {
		return func() {}
	}
	gauge := m.deployerLoops.WithLabelValues(action)
	gauge.Inc()
	return func() { gauge.Dec() }
}

func (m *Metrics) ObserveBackup(err error, duration time.Duration) {
	if m == nil {
		return
	}
	m.backupLastDuration.Set(duration.Seconds())
	if err != nil {
		m.backupRunsTotal.WithLabelValues("failure").Inc()
		return
	}
	m.backupRunsTotal.WithLabelValues("success").Inc()
	m.backupLastSuccess.Set(float64(time.Now().UnixNano()) / 1e9)
}

func statusString(status int) string {
	const digits = "0123456789"
	if status < 0 || status > 999 {
		return "unknown"
	}
	if status < 10 {
		return string([]byte{digits[status]})
	}
	if status < 100 {
		return string([]byte{digits[status/10], digits[status%10]})
	}
	return string([]byte{digits[status/100], digits[(status/10)%10], digits[status%10]})
}
