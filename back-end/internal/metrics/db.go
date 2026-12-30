package metrics

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

const queueQueryTimeout = 3 * time.Second

// poolCollector exposes pgxpool statistics without holding any application
// locks.
type poolCollector struct {
	pool *pgxpool.Pool

	connections         *prometheus.Desc
	acquires            *prometheus.Desc
	cancelledAcquires   *prometheus.Desc
	emptyAcquires       *prometheus.Desc
	acquireDuration     *prometheus.Desc
	emptyAcquireWait    *prometheus.Desc
	newConnections      *prometheus.Desc
	maxLifetimeDestroys *prometheus.Desc
	maxIdleDestroys     *prometheus.Desc
}

func newPoolCollector(pool *pgxpool.Pool) *poolCollector {
	return &poolCollector{
		pool: pool,
		connections: prometheus.NewDesc(
			"tinycloud_db_pool_connections",
			"Database pool connections by status.",
			[]string{"status"}, nil,
		),
		acquires: prometheus.NewDesc(
			"tinycloud_db_pool_acquires_total",
			"Cumulative pool acquire operations.",
			nil, nil,
		),
		cancelledAcquires: prometheus.NewDesc(
			"tinycloud_db_pool_cancelled_acquires_total",
			"Cumulative cancelled pool acquires.",
			nil, nil,
		),
		emptyAcquires: prometheus.NewDesc(
			"tinycloud_db_pool_empty_acquires_total",
			"Cumulative pool acquires that waited for a new connection.",
			nil, nil,
		),
		acquireDuration: prometheus.NewDesc(
			"tinycloud_db_pool_acquire_duration_seconds_total",
			"Total time spent acquiring pool connections in seconds.",
			nil, nil,
		),
		emptyAcquireWait: prometheus.NewDesc(
			"tinycloud_db_pool_empty_acquire_wait_seconds_total",
			"Total time spent waiting for a new connection in seconds.",
			nil, nil,
		),
		newConnections: prometheus.NewDesc(
			"tinycloud_db_pool_new_connections_total",
			"Cumulative new connections opened by the pool.",
			nil, nil,
		),
		maxLifetimeDestroys: prometheus.NewDesc(
			"tinycloud_db_pool_max_lifetime_destroys_total",
			"Cumulative connections closed because of max lifetime.",
			nil, nil,
		),
		maxIdleDestroys: prometheus.NewDesc(
			"tinycloud_db_pool_max_idle_destroys_total",
			"Cumulative connections closed because of max idle time.",
			nil, nil,
		),
	}
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.connections
	ch <- c.acquires
	ch <- c.cancelledAcquires
	ch <- c.emptyAcquires
	ch <- c.acquireDuration
	ch <- c.emptyAcquireWait
	ch <- c.newConnections
	ch <- c.maxLifetimeDestroys
	ch <- c.maxIdleDestroys
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	if c.pool == nil {
		return
	}
	stat := c.pool.Stat()
	connections := []struct {
		status string
		value  float64
	}{
		{"acquired", float64(stat.AcquiredConns())},
		{"idle", float64(stat.IdleConns())},
		{"total", float64(stat.TotalConns())},
		{"max", float64(stat.MaxConns())},
		{"constructing", float64(stat.ConstructingConns())},
	}
	for _, item := range connections {
		ch <- prometheus.MustNewConstMetric(c.connections, prometheus.GaugeValue, item.value, item.status)
	}
	ch <- prometheus.MustNewConstMetric(c.acquires, prometheus.CounterValue, float64(stat.AcquireCount()))
	ch <- prometheus.MustNewConstMetric(c.cancelledAcquires, prometheus.CounterValue, float64(stat.CanceledAcquireCount()))
	ch <- prometheus.MustNewConstMetric(c.emptyAcquires, prometheus.CounterValue, float64(stat.EmptyAcquireCount()))
	ch <- prometheus.MustNewConstMetric(c.acquireDuration, prometheus.CounterValue, stat.AcquireDuration().Seconds())
	ch <- prometheus.MustNewConstMetric(c.emptyAcquireWait, prometheus.CounterValue, stat.EmptyAcquireWaitTime().Seconds())
	ch <- prometheus.MustNewConstMetric(c.newConnections, prometheus.CounterValue, float64(stat.NewConnsCount()))
	ch <- prometheus.MustNewConstMetric(c.maxLifetimeDestroys, prometheus.CounterValue, float64(stat.MaxLifetimeDestroyCount()))
	ch <- prometheus.MustNewConstMetric(c.maxIdleDestroys, prometheus.CounterValue, float64(stat.MaxIdleDestroyCount()))
}

type queueSnapshot struct {
	deploymentsQueued   int64
	deploymentsRunning  int64
	deploymentsAwaiting int64
	deploymentsCancel   int64
	deploymentsExpired  int64
	commandsQueued      int64
	commandsRunning     int64
	commandsCancel      int64
	commandsExpired     int64
	jobsQueued          int64
	jobsRunning         int64
	jobsExpired         int64
	deployersOnline     int64
}

type queueCollector struct {
	query func(context.Context) (queueSnapshot, error)

	deployments     *prometheus.Desc
	commands        *prometheus.Desc
	jobs            *prometheus.Desc
	cancelPending   *prometheus.Desc
	leaseExpired    *prometheus.Desc
	deployersOnline *prometheus.Desc
	collectionOK    *prometheus.Desc
}

func newQueueCollector(pool *pgxpool.Pool) *queueCollector {
	return newQueueCollectorWithQuery(func(ctx context.Context) (queueSnapshot, error) {
		var snap queueSnapshot
		err := pool.QueryRow(ctx, `
			SELECT
				(SELECT count(*) FROM deployments WHERE status = 'queued'),
				(SELECT count(*) FROM deployments WHERE status = 'running'),
				(SELECT count(*) FROM deployments WHERE status = 'awaiting_confirmation'),
				(SELECT count(*) FROM deployments WHERE status = 'running' AND cancel_requested),
				(SELECT count(*) FROM deployments WHERE status = 'running' AND lease_expires_at IS NOT NULL AND lease_expires_at < now()),
				(SELECT count(*) FROM project_commands WHERE status = 'queued'),
				(SELECT count(*) FROM project_commands WHERE status = 'running'),
				(SELECT count(*) FROM project_commands WHERE status = 'running' AND cancel_requested),
				(SELECT count(*) FROM project_commands WHERE status = 'running' AND lease_expires_at IS NOT NULL AND lease_expires_at < now()),
				(SELECT count(*) FROM database_jobs WHERE status = 'queued'),
				(SELECT count(*) FROM database_jobs WHERE status = 'running'),
				(SELECT count(*) FROM database_jobs WHERE status = 'running' AND lease_expires_at IS NOT NULL AND lease_expires_at < now()),
				(SELECT count(*) FROM deployer_instances WHERE heartbeat_at > now() - interval '60 seconds')`,
		).Scan(
			&snap.deploymentsQueued, &snap.deploymentsRunning, &snap.deploymentsAwaiting,
			&snap.deploymentsCancel, &snap.deploymentsExpired,
			&snap.commandsQueued, &snap.commandsRunning, &snap.commandsCancel, &snap.commandsExpired,
			&snap.jobsQueued, &snap.jobsRunning, &snap.jobsExpired,
			&snap.deployersOnline,
		)
		return snap, err
	})
}

func newQueueCollectorWithQuery(query func(context.Context) (queueSnapshot, error)) *queueCollector {
	return &queueCollector{
		query: query,
		deployments: prometheus.NewDesc(
			"tinycloud_deployments",
			"Deployments by active status.",
			[]string{"status"}, nil,
		),
		commands: prometheus.NewDesc(
			"tinycloud_project_commands",
			"Runtime project commands by active status.",
			[]string{"status"}, nil,
		),
		jobs: prometheus.NewDesc(
			"tinycloud_database_jobs",
			"Database Studio jobs by active status.",
			[]string{"status"}, nil,
		),
		cancelPending: prometheus.NewDesc(
			"tinycloud_queue_cancellations_pending",
			"Running queue items that have a pending cancellation by queue.",
			[]string{"queue"}, nil,
		),
		leaseExpired: prometheus.NewDesc(
			"tinycloud_queue_leases_expired",
			"Running queue items with an expired lease by queue.",
			[]string{"queue"}, nil,
		),
		deployersOnline: prometheus.NewDesc(
			"tinycloud_deployers_online",
			"Deployer instances with a heartbeat in the last 60 seconds.",
			nil, nil,
		),
		collectionOK: prometheus.NewDesc(
			"tinycloud_queue_collection_ok",
			"Whether the queue/lease snapshot query succeeded on the last scrape (1 or 0).",
			nil, nil,
		),
	}
}

func (c *queueCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.deployments
	ch <- c.commands
	ch <- c.jobs
	ch <- c.cancelPending
	ch <- c.leaseExpired
	ch <- c.deployersOnline
	ch <- c.collectionOK
}

func (c *queueCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), queueQueryTimeout)
	defer cancel()
	snap, err := c.query(ctx)
	if err != nil {
		ch <- prometheus.MustNewConstMetric(c.collectionOK, prometheus.GaugeValue, 0)
		return
	}
	ch <- prometheus.MustNewConstMetric(c.collectionOK, prometheus.GaugeValue, 1)

	ch <- prometheus.MustNewConstMetric(c.deployments, prometheus.GaugeValue, float64(snap.deploymentsQueued), "queued")
	ch <- prometheus.MustNewConstMetric(c.deployments, prometheus.GaugeValue, float64(snap.deploymentsRunning), "running")
	ch <- prometheus.MustNewConstMetric(c.deployments, prometheus.GaugeValue, float64(snap.deploymentsAwaiting), "awaiting_confirmation")

	ch <- prometheus.MustNewConstMetric(c.commands, prometheus.GaugeValue, float64(snap.commandsQueued), "queued")
	ch <- prometheus.MustNewConstMetric(c.commands, prometheus.GaugeValue, float64(snap.commandsRunning), "running")

	ch <- prometheus.MustNewConstMetric(c.jobs, prometheus.GaugeValue, float64(snap.jobsQueued), "queued")
	ch <- prometheus.MustNewConstMetric(c.jobs, prometheus.GaugeValue, float64(snap.jobsRunning), "running")

	ch <- prometheus.MustNewConstMetric(c.cancelPending, prometheus.GaugeValue, float64(snap.deploymentsCancel), "deployments")
	ch <- prometheus.MustNewConstMetric(c.cancelPending, prometheus.GaugeValue, float64(snap.commandsCancel), "project_commands")

	ch <- prometheus.MustNewConstMetric(c.leaseExpired, prometheus.GaugeValue, float64(snap.deploymentsExpired), "deployments")
	ch <- prometheus.MustNewConstMetric(c.leaseExpired, prometheus.GaugeValue, float64(snap.commandsExpired), "project_commands")
	ch <- prometheus.MustNewConstMetric(c.leaseExpired, prometheus.GaugeValue, float64(snap.jobsExpired), "database_jobs")

	ch <- prometheus.MustNewConstMetric(c.deployersOnline, prometheus.GaugeValue, float64(snap.deployersOnline))
}
