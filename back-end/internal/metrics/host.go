package metrics

import (
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"tinycloud/backend/internal/hoststats"
)

const (
	bytesPerMB           = 1024 * 1024
	bytesPerGB           = 1024 * 1024 * 1024
	defaultHostSampleTTL = 20 * time.Second
)

type hostCollector struct {
	mu       sync.Mutex
	sample   func() (hoststats.Sample, error)
	ttl      time.Duration
	now      func() time.Time
	last     hoststats.Sample
	lastAt   time.Time
	hasLast  bool
	lastGood bool

	collectionOK *prometheus.Desc
	cpuUsage     *prometheus.Desc
	load1        *prometheus.Desc
	load5        *prometheus.Desc
	load15       *prometheus.Desc
	cpus         *prometheus.Desc
	memTotal     *prometheus.Desc
	memUsed      *prometheus.Desc
	memAvailable *prometheus.Desc
	diskTotal    *prometheus.Desc
	diskUsed     *prometheus.Desc
	uptime       *prometheus.Desc
}

// NewHostCollector samples the mounted host /proc and root filesystem. The
// result is cached for ttl so concurrent scrapes do not each sleep for the CPU
// measurement window.
func NewHostCollector(procDir, rootDir string, ttl time.Duration) prometheus.Collector {
	if ttl <= 0 {
		ttl = defaultHostSampleTTL
	}
	return newHostCollectorWithSampler(func() (hoststats.Sample, error) {
		return hoststats.ReadSampleAt(procDir, rootDir)
	}, ttl, time.Now)
}

func newHostCollectorWithSampler(sample func() (hoststats.Sample, error), ttl time.Duration, now func() time.Time) *hostCollector {
	if ttl <= 0 {
		ttl = defaultHostSampleTTL
	}
	if now == nil {
		now = time.Now
	}
	return &hostCollector{
		sample: sample,
		ttl:    ttl,
		now:    now,
		collectionOK: prometheus.NewDesc(
			"tinycloud_host_collection_ok",
			"Whether the last host sample succeeded or a cached sample is available (1 or 0).",
			nil, nil,
		),
		cpuUsage: prometheus.NewDesc(
			"tinycloud_host_cpu_usage_percent",
			"Host CPU usage percentage from the latest sample.",
			nil, nil,
		),
		load1: prometheus.NewDesc(
			"tinycloud_host_load1",
			"Host 1-minute load average.",
			nil, nil,
		),
		load5: prometheus.NewDesc(
			"tinycloud_host_load5",
			"Host 5-minute load average.",
			nil, nil,
		),
		load15: prometheus.NewDesc(
			"tinycloud_host_load15",
			"Host 15-minute load average.",
			nil, nil,
		),
		cpus: prometheus.NewDesc(
			"tinycloud_host_cpus",
			"Number of host CPUs reported by the sample.",
			nil, nil,
		),
		memTotal: prometheus.NewDesc(
			"tinycloud_host_memory_total_bytes",
			"Host total memory in bytes.",
			nil, nil,
		),
		memUsed: prometheus.NewDesc(
			"tinycloud_host_memory_used_bytes",
			"Host used memory in bytes.",
			nil, nil,
		),
		memAvailable: prometheus.NewDesc(
			"tinycloud_host_memory_available_bytes",
			"Host available memory in bytes.",
			nil, nil,
		),
		diskTotal: prometheus.NewDesc(
			"tinycloud_host_disk_total_bytes",
			"Host root filesystem total size in bytes.",
			nil, nil,
		),
		diskUsed: prometheus.NewDesc(
			"tinycloud_host_disk_used_bytes",
			"Host root filesystem used space in bytes.",
			nil, nil,
		),
		uptime: prometheus.NewDesc(
			"tinycloud_host_uptime_seconds",
			"Host uptime in seconds.",
			nil, nil,
		),
	}
}

func (c *hostCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.collectionOK
	ch <- c.cpuUsage
	ch <- c.load1
	ch <- c.load5
	ch <- c.load15
	ch <- c.cpus
	ch <- c.memTotal
	ch <- c.memUsed
	ch <- c.memAvailable
	ch <- c.diskTotal
	ch <- c.diskUsed
	ch <- c.uptime
}

func (c *hostCollector) Collect(ch chan<- prometheus.Metric) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if !c.hasLast || now.Sub(c.lastAt) >= c.ttl {
		sample, err := c.sample()
		c.lastAt = now
		if err == nil {
			c.last = sample
			c.hasLast = true
			c.lastGood = true
		} else {
			c.lastGood = false
		}
	}
	if !c.hasLast {
		ch <- prometheus.MustNewConstMetric(c.collectionOK, prometheus.GaugeValue, 0)
		return
	}
	ok := 1.0
	if !c.lastGood {
		ok = 0
	}
	ch <- prometheus.MustNewConstMetric(c.collectionOK, prometheus.GaugeValue, ok)

	s := c.last
	ch <- prometheus.MustNewConstMetric(c.cpuUsage, prometheus.GaugeValue, s.CPUUsagePct)
	ch <- prometheus.MustNewConstMetric(c.load1, prometheus.GaugeValue, s.CPULoad1)
	ch <- prometheus.MustNewConstMetric(c.load5, prometheus.GaugeValue, s.CPULoad5)
	ch <- prometheus.MustNewConstMetric(c.load15, prometheus.GaugeValue, s.CPULoad15)
	ch <- prometheus.MustNewConstMetric(c.cpus, prometheus.GaugeValue, float64(s.NCPU))
	ch <- prometheus.MustNewConstMetric(c.memTotal, prometheus.GaugeValue, s.MemTotalMB*bytesPerMB)
	ch <- prometheus.MustNewConstMetric(c.memUsed, prometheus.GaugeValue, s.MemUsedMB*bytesPerMB)
	ch <- prometheus.MustNewConstMetric(c.memAvailable, prometheus.GaugeValue, s.MemAvailableMB*bytesPerMB)
	ch <- prometheus.MustNewConstMetric(c.diskTotal, prometheus.GaugeValue, s.DiskTotalGB*bytesPerGB)
	ch <- prometheus.MustNewConstMetric(c.diskUsed, prometheus.GaugeValue, s.DiskUsedGB*bytesPerGB)
	ch <- prometheus.MustNewConstMetric(c.uptime, prometheus.GaugeValue, float64(s.UptimeSeconds))
}
