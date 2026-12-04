package mta_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/mta"
)

// waits samples, every 10 ms until ctx is done, what the database's
// active sessions wait on, and returns the most frequent waits with the
// start of the query that waited.
func waits(ctx context.Context, pool *pgxpool.Pool) func() []string {
	counts := map[string]int{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(10 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			rows, err := pool.Query(ctx, `SELECT wait_event_type || ':' || wait_event || ' ' || left(regexp_replace(query, '\s+', ' ', 'g'), 60)
				FROM pg_stat_activity WHERE state = 'active' AND wait_event IS NOT NULL AND pid <> pg_backend_pid() AND backend_type = 'client backend'`)
			if err != nil {
				continue
			}
			for rows.Next() {
				var w string
				if rows.Scan(&w) == nil {
					counts[w]++
				}
			}
			rows.Close()
		}
	}()
	return func() []string {
		<-done
		out := make([]string, 0, len(counts))
		for w, n := range counts {
			out = append(out, fmt.Sprintf("%6d %s", n, w))
		}
		sort.Sort(sort.Reverse(sort.StringSlice(out)))
		return out[:min(len(out), 5)]
	}
}

func loadSetting(t *testing.T, name string, fallback int) int {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || (n == 0 && fallback > 0) {
		t.Fatalf("%s=%q is not a positive number", name, v)
	}
	return n
}

// TestLoad measures the send path on this machine in two phases:
// AFLUEM_LOAD_CALLERS API-like callers queue AFLUEM_LOAD_MESSAGES
// single-recipient messages to AFLUEM_LOAD_DOMAINS recipient domains,
// then AFLUEM_LOAD_WORKERS deliverers drain the queue to a local MX that
// waits AFLUEM_LOAD_MX_DELAY_MS before it greets each session. Messages
// take turns among AFLUEM_LOAD_SOURCES API keys and AFLUEM_LOAD_POOLS IP
// pools, each pool with one active address, so the rollups hold one row
// per source and pool as in production. It runs
// only with AFLUEM_LOAD=1 (just load).
func TestLoad(t *testing.T) {
	if os.Getenv("AFLUEM_LOAD") != "1" {
		t.Skip("set AFLUEM_LOAD=1, or run just load")
	}
	messages := loadSetting(t, "AFLUEM_LOAD_MESSAGES", 20000)
	workers := loadSetting(t, "AFLUEM_LOAD_WORKERS", 4)
	domainCount := loadSetting(t, "AFLUEM_LOAD_DOMAINS", 50)
	callers := loadSetting(t, "AFLUEM_LOAD_CALLERS", 16)
	batch := loadSetting(t, "AFLUEM_LOAD_BATCH", 100)
	delay := time.Duration(loadSetting(t, "AFLUEM_LOAD_MX_DELAY_MS", 0)) * time.Millisecond
	perDomain := loadSetting(t, "AFLUEM_LOAD_PER_DOMAIN", 5)
	sourceCount := loadSetting(t, "AFLUEM_LOAD_SOURCES", 20)
	poolCount := loadSetting(t, "AFLUEM_LOAD_POOLS", 3)

	resolver := dns{mx: map[string][]*net.MX{}, addr: map[string][]net.IPAddr{}}
	for i := range domainCount {
		d := fmt.Sprintf("d%d.example", i)
		resolver.mx[d] = []*net.MX{{Host: "mx." + d, Pref: 10}}
		resolver.addr["mx."+d] = []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}
	}
	server := newMX(t, nil)
	server.hold = delay
	now := time.Now()
	pool, e, d := setup(t, server, resolver, &now)
	e.Now, d.Now, d.Batch, d.Interval, d.TLSReports, d.PerDomain = time.Now, time.Now, batch, 20*time.Millisecond, true, perDomain

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	body := signedFrom()
	origins := make([]mta.Origin, sourceCount)
	for i := range origins {
		origins[i] = mta.Origin{Type: "api_key", ID: fmt.Sprintf("8e0c1a52-4f1e-4c55-9a3e-%012d", i)}
	}
	pools := []pgtype.UUID{{}}
	for i := 1; i < poolCount; i++ {
		var id pgtype.UUID
		if err := pool.QueryRow(t.Context(), `WITH p AS (INSERT INTO ip_pools (name) VALUES ($1) RETURNING id)
			INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state)
			SELECT id, 'eni-1', $2, '127.0.0.1', $3, $3, now(), now(), $4, 'active' FROM p RETURNING pool_id`,
			fmt.Sprintf("load-%d", i), fmt.Sprintf("203.0.113.%d", 10+i), fmt.Sprintf("eipalloc-load-%d", i), fmt.Sprintf("o%d.mail.example.com", i+1)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		pools = append(pools, id)
	}
	sampling, stopSampling := context.WithCancel(ctx)
	enqueueWaits := waits(sampling, pool)
	var next atomic.Int64
	enqueueTimes := make([]time.Duration, messages)
	start := time.Now()
	var callersDone sync.WaitGroup
	for range callers {
		callersDone.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= messages {
					return
				}
				began := time.Now()
				m := mta.Message{Raw: body, Origin: origins[i%sourceCount], PoolID: pools[i%poolCount], To: []string{fmt.Sprintf("u%d@d%d.example", i, i%domainCount)}}
				if _, err := e.Enqueue(ctx, m); err != nil {
					t.Errorf("enqueue %d: %v", i, err)
					return
				}
				enqueueTimes[i] = time.Since(began)
			}
		})
	}
	callersDone.Wait()
	queued := time.Since(start)
	stopSampling()
	topEnqueueWaits := enqueueWaits()
	sampling, stopSampling = context.WithCancel(ctx)
	deliveryWaits := waits(sampling, pool)

	start = time.Now()
	var running sync.WaitGroup
	for range workers {
		w := &mta.Deliverer{Pool: d.Pool, Resolver: d.Resolver, Hostname: d.Hostname, Port: d.Port, Log: d.Log,
			Interval: d.Interval, Batch: d.Batch, RetryBase: d.RetryBase, RetryMax: d.RetryMax, GiveUpAfter: d.GiveUpAfter,
			Lease: d.Lease, Now: d.Now, Jitter: d.Jitter, TLSReports: d.TLSReports, PerDomain: d.PerDomain, Destination: d.Destination}
		running.Go(func() { _ = w.Run(ctx) })
	}
	deadline := time.Now().Add(10 * time.Minute)
	for {
		var left int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d messages still queued after 10 minutes", left)
		}
		time.Sleep(50 * time.Millisecond)
	}
	drained := time.Since(start)
	stopSampling()
	topDeliveryWaits := deliveryWaits()
	stop()
	running.Wait()

	states := map[string]int{}
	rows, err := pool.Query(t.Context(), `SELECT state, count(*) FROM messages GROUP BY state`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		var n int
		_ = rows.Scan(&s, &n)
		states[s] = n
	}
	rows.Close()
	var deadlocks int64
	_ = pool.QueryRow(t.Context(), `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`).Scan(&deadlocks)

	server.mu.Lock()
	received := len(server.got)
	server.mu.Unlock()
	sort.Slice(enqueueTimes, func(a, b int) bool { return enqueueTimes[a] < enqueueTimes[b] })
	rate := float64(messages) / drained.Seconds()
	server.mu.Lock()
	peak := server.peak
	server.mu.Unlock()
	t.Logf("load: %d messages, %d recipient domains, %d callers, %d workers, batch %d, %d sessions per domain, MX delay %s, pool max %d connections",
		messages, domainCount, callers, workers, batch, perDomain, delay, pool.Config().MaxConns)
	t.Logf("load: peak %d sessions open at once", peak)
	var rollupRows, rollupKeys int64
	if err := pool.QueryRow(t.Context(), `SELECT count(*), count(DISTINCT (bucket, mailbox, sending_domain, source_type, source_id, ip_pool)) FROM delivery_rollups`).Scan(&rollupRows, &rollupKeys); err != nil {
		t.Fatal(err)
	}
	t.Logf("load: %d sources, %d pools; delivery_rollups %d rows, %d keys", sourceCount, poolCount, rollupRows, rollupKeys)
	t.Logf("load: queued in %s (%.0f/s; enqueue p50 %s, p99 %s)", queued.Round(time.Millisecond), float64(messages)/queued.Seconds(),
		enqueueTimes[messages/2].Round(time.Microsecond), enqueueTimes[messages*99/100].Round(time.Microsecond))
	t.Logf("load: delivered in %s (%.0f/s, %.1fM/day)", drained.Round(time.Millisecond), rate, rate*86400/1e6)
	for _, w := range topEnqueueWaits {
		t.Logf("load: enqueue wait %s", w)
	}
	for _, w := range topDeliveryWaits {
		t.Logf("load: delivery wait %s", w)
	}
	t.Logf("load: MX received %d, message states %v, deadlocks %d", received, states, deadlocks)

	if received != messages || states["delivered"] != messages || deadlocks != 0 {
		t.Errorf("want every message delivered once without deadlocks: received %d, states %v, deadlocks %d", received, states, deadlocks)
	}
	var sessions int64
	if err := pool.QueryRow(t.Context(), `SELECT coalesce(sum(sessions), 0) FROM tlsrpt_results`).Scan(&sessions); err != nil || sessions < 1 || sessions > int64(messages) {
		t.Errorf("TLS results counted %d sessions %v, want one per connection, at most %d", sessions, err, messages)
	}
	t.Logf("load: %d connections for %d messages", sessions, messages)
}
