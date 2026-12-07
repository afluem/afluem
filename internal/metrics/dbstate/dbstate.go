// Package dbstate is the part of /metrics about the database: the
// statistics of the process's pool (WatchPool) and, read at scrape time,
// the queue, the webhook backlog, the sending addresses and the
// certificates (Watch). It registers its collectors with the default
// registry on import. It is apart from package metrics so that the
// delivery engine and the inbound listener, which count in metrics, link
// no database code.
package dbstate

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/store"
)

// State reads, at scrape time, what the database holds: the queue, the
// webhook backlog, the sending addresses and the certificates. The jobs
// role serves it, so every jobs replica reports the same values; take
// max() over them in queries. A scrape reads the database at most once
// per Cache.
type State struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// Warmup is the schedule of AFLUEM_WARMUP_SCHEDULE.
	Warmup ips.Warmup
	// Certificates returns the expiry of each certificate the instance
	// keeps, by name; nil reports none.
	Certificates func(ctx context.Context) (map[string]time.Time, error)
	// Cache is how long one read serves scrapes; zero is 15 seconds.
	Cache time.Duration
	Now   func() time.Time

	mu      sync.Mutex
	at      time.Time
	metrics []prometheus.Metric
}

type stateCollector struct {
	state atomic.Pointer[State]
}

var state = &stateCollector{}

// Collectors returns the collectors of this package, which it registers
// on the default registry.
func Collectors() []prometheus.Collector { return []prometheus.Collector{state, pool} }

func init() { prometheus.MustRegister(Collectors()...) }

// Watch serves s on /metrics, until stop.
func Watch(s *State) (stop func()) {
	state.state.Store(s)
	return func() { state.state.CompareAndSwap(s, nil) }
}

var (
	queueMessages = prometheus.NewDesc("afluem_queue_messages",
		"Messages in the delivery queue, by state: sending counted, queued estimated from the table's live rows in PostgreSQL's statistics, so a scrape reads no queued row.", []string{"state"}, nil)
	queueOldest = prometheus.NewDesc("afluem_queue_oldest_age_seconds",
		"Age of the oldest message in the delivery queue, by state.", []string{"state"}, nil)
	webhookBacklog = prometheus.NewDesc("afluem_webhook_backlog_deliveries",
		"Webhook deliveries queued or being sent.", nil, nil)
	webhookOldest = prometheus.NewDesc("afluem_webhook_backlog_oldest_age_seconds",
		"Age of the oldest webhook delivery queued or being sent.", nil, nil)
	ipWarmupDay = prometheus.NewDesc("afluem_ip_warmup_day",
		"Day of the warm-up of each sending address in its warm-up, from 1.", []string{"ip"}, nil)
	ipWarmupLimit = prometheus.NewDesc("afluem_ip_warmup_daily_limit_messages",
		"Most messages a sending address in its warm-up may send today.", []string{"ip"}, nil)
	ipBlocklisted = prometheus.NewDesc("afluem_ip_blocklisted",
		"1 when the last check found the sending address on the blocklist zone, else 0.", []string{"ip", "zone"}, nil)
	certExpiry = prometheus.NewDesc("afluem_certificate_expiry_timestamp_seconds",
		"Expiry of each ACME certificate the instance keeps, in Unix seconds.", []string{"hostname"}, nil)
	stateUp = prometheus.NewDesc("afluem_state_scrape_success",
		"1 when the last read of the database state for /metrics succeeded, else 0.", nil, nil)
)

func (c *stateCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{queueMessages, queueOldest, webhookBacklog, webhookOldest, ipWarmupDay, ipWarmupLimit, ipBlocklisted, certExpiry, stateUp} {
		ch <- d
	}
}

func (c *stateCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.state.Load()
	if s == nil {
		return
	}
	for _, m := range s.read() {
		ch <- m
	}
}

func (s *State) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

func (s *State) read() []prometheus.Metric {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	ttl := s.Cache
	if ttl == 0 {
		ttl = 15 * time.Second
	}
	if s.metrics != nil && now.Sub(s.at) < ttl {
		return s.metrics
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := s.collect(ctx, now)
	up := 1.0
	if err != nil {
		up = 0
		if s.Log != nil {
			s.Log.WarnContext(ctx, "metrics: read the database state", "error", err)
		}
	}
	out = append(out, prometheus.MustNewConstMetric(stateUp, prometheus.GaugeValue, up))
	s.at, s.metrics = now, out
	return out
}

func (s *State) collect(ctx context.Context, now time.Time) ([]prometheus.Metric, error) {
	q := store.New(s.Pool)
	var out []prometheus.Metric
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		out = append(out, prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...))
	}
	depth, err := q.QueueDepth(ctx, store.Time(now))
	if err != nil {
		return out, err
	}
	gauge(queueMessages, float64(depth.Queued), "queued")
	gauge(queueOldest, depth.QueuedOldestSeconds, "queued")
	gauge(queueMessages, float64(depth.Sending), "sending")
	gauge(queueOldest, depth.SendingOldestSeconds, "sending")
	backlog, err := q.WebhookBacklog(ctx, store.Time(now))
	if err != nil {
		return out, err
	}
	gauge(webhookBacklog, float64(backlog.Deliveries))
	gauge(webhookOldest, backlog.OldestSeconds)
	addrs, err := q.IPMetrics(ctx)
	if err != nil {
		return out, err
	}
	for _, a := range addrs {
		if a.State != "warming" || !a.WarmupStartedAt.Valid {
			continue
		}
		day := s.Warmup.Day(a.WarmupStartedAt.Time, now)
		gauge(ipWarmupDay, float64(day), a.Address)
		if limit, ok := s.Warmup.Limit(day); ok {
			gauge(ipWarmupLimit, float64(limit), a.Address)
		}
	}
	lists, err := q.IPBlocklistMetrics(ctx)
	if err != nil {
		return out, err
	}
	for _, l := range lists {
		v := 0.0
		if l.Listed {
			v = 1
		}
		gauge(ipBlocklisted, v, l.Address, l.Zone)
	}
	if s.Certificates != nil {
		certs, err := s.Certificates(ctx)
		if err != nil {
			return out, err
		}
		for name, at := range certs {
			gauge(certExpiry, float64(at.Unix()), name)
		}
	}
	return out, nil
}
