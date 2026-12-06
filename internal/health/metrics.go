package health

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics is one process's Prometheus registry. It implements
// dispatch.Observer (worker) and campaign.Observer (API).
//
// Counts that live in the database (deliveries by final reason, queue depth)
// are read at scrape time by a collector, so every process reports the same
// numbers; signals that only the sending process knows (limiter rate, send
// latency, throttles, lock ownership) are recorded by hooks.
type Metrics struct {
	reg *prometheus.Registry

	llmCalls     *prometheus.CounterVec
	sendLatency  *prometheus.HistogramVec
	attempts     *prometheus.CounterVec
	throttled    *prometheus.CounterVec
	clamped      *prometheus.CounterVec
	limiterRate  *prometheus.GaugeVec
	lockHeld     *prometheus.GaugeVec
	mu           sync.Mutex
	lastTick     map[string]time.Time
	timeNow      func() time.Time
	scrapeTimout time.Duration
}

// NewMetrics creates a registry with the process and Go collectors and the
// scc_* metrics. pool may be nil (no database collector).
func NewMetrics(pool *pgxpool.Pool) *Metrics {
	m := &Metrics{
		reg:          prometheus.NewRegistry(),
		lastTick:     map[string]time.Time{},
		timeNow:      time.Now,
		scrapeTimout: 3 * time.Second,
		llmCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "scc_llm_calls_total", Help: "LLM calls by kind and outcome."}, []string{"kind", "outcome"}),
		sendLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "scc_send_latency_seconds", Help: "Provider request latency.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5}}, []string{"channel"}),
		attempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "scc_send_attempts_total", Help: "Send attempts by class."}, []string{"channel", "class"}),
		throttled: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "scc_throttled_total", Help: "Provider 429 responses."}, []string{"channel"}),
		clamped: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "scc_retry_after_clamped_total", Help: "Retry-After values cut to the allowed maximum."}, []string{"channel"}),
		limiterRate: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "scc_limiter_rate", Help: "Current pacer rate in requests per second."}, []string{"channel"}),
		lockHeld: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "scc_dispatch_lock_held", Help: "1 while this process holds the channel's dispatch lock."}, []string{"channel"}),
	}
	m.reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.llmCalls, m.sendLatency, m.attempts, m.throttled, m.clamped, m.limiterRate, m.lockHeld)
	if pool != nil {
		m.reg.MustRegister(&dbCollector{pool: pool, timeout: m.scrapeTimout})
	}
	return m
}

// Handler serves GET /metrics.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{})
}

// Registry exposes the registry for tests.
func (m *Metrics) Registry() *prometheus.Registry { return m.reg }

// ── dispatch.Observer ────────────────────────────────────────────────────────

// Tick implements dispatch.Observer.
func (m *Metrics) Tick(channel string) {
	m.mu.Lock()
	m.lastTick[channel] = m.timeNow()
	m.mu.Unlock()
}

func (m *Metrics) sinceTick(channel string) (time.Duration, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.lastTick[channel]
	if !ok {
		return 0, false
	}
	return m.timeNow().Sub(t), true
}

// LockHeld implements dispatch.Observer.
func (m *Metrics) LockHeld(channel string, held bool) {
	v := 0.0
	if held {
		v = 1
	}
	m.lockHeld.WithLabelValues(channel).Set(v)
}

// LimiterRate implements dispatch.Observer.
func (m *Metrics) LimiterRate(channel string, rate float64) {
	m.limiterRate.WithLabelValues(channel).Set(rate)
}

// Attempt implements dispatch.Observer.
func (m *Metrics) Attempt(channel, class string, latency time.Duration) {
	m.attempts.WithLabelValues(channel, class).Inc()
	m.sendLatency.WithLabelValues(channel).Observe(latency.Seconds())
	if class == "throttled" {
		m.throttled.WithLabelValues(channel).Inc()
	}
}

// RetryAfterClamped implements dispatch.Observer.
func (m *Metrics) RetryAfterClamped(channel string) { m.clamped.WithLabelValues(channel).Inc() }

// ── campaign.Observer ────────────────────────────────────────────────────────

// LLMCall implements campaign.Observer.
func (m *Metrics) LLMCall(kind, outcome string) { m.llmCalls.WithLabelValues(kind, outcome).Inc() }

// ── database collector ───────────────────────────────────────────────────────

var (
	deliveriesDesc = prometheus.NewDesc("scc_deliveries_total",
		"Deliveries in a terminal state, by channel and final reason (read from the database).",
		[]string{"channel", "final_reason"}, nil)
	queueDepthDesc = prometheus.NewDesc("scc_queue_depth",
		"Non-terminal deliveries by channel and status (read from the database).",
		[]string{"channel", "status"}, nil)
)

type dbCollector struct {
	pool    *pgxpool.Pool
	timeout time.Duration
}

func (c *dbCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- deliveriesDesc
	ch <- queueDepthDesc
}

// Collect queries the database. When the query fails the metrics are left
// out of this scrape; the failure is visible as a gap, not as a zero.
func (c *dbCollector) Collect(out chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	rows, err := c.pool.Query(ctx, `
		SELECT channel, final_reason, count(*) FROM deliveries WHERE final_reason IS NOT NULL GROUP BY 1, 2`)
	if err == nil {
		for rows.Next() {
			var ch, reason string
			var n int64
			if rows.Scan(&ch, &reason, &n) == nil {
				out <- prometheus.MustNewConstMetric(deliveriesDesc, prometheus.CounterValue, float64(n), ch, reason)
			}
		}
		rows.Close()
	}
	rows, err = c.pool.Query(ctx, `
		SELECT channel, status, count(*) FROM deliveries
		WHERE status IN ('pending', 'leased', 'in_flight', 'retry_scheduled') GROUP BY 1, 2`)
	if err == nil {
		for rows.Next() {
			var ch, st string
			var n int64
			if rows.Scan(&ch, &st, &n) == nil {
				out <- prometheus.MustNewConstMetric(queueDepthDesc, prometheus.GaugeValue, float64(n), ch, st)
			}
		}
		rows.Close()
	}
}
