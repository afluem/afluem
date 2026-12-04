package reports_test

import (
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/reports"
	"github.com/afluem/afluem/internal/rollups"
)

func setting(t *testing.T, name string, fallback int) int {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		t.Fatalf("%s=%q is not a positive number", name, v)
	}
	return n
}

// TestReportLoad times reports on counters shaped like 30 days of an
// instance: AFLUEM_REPORT_LOAD_KEYS active keys (provider, sending
// domain, source and pool) with AFLUEM_REPORT_LOAD_SHARDS shard rows in
// each 5-minute bucket of the last 15 days, and one hourly row per key
// and hour for the 15 days before, compacted once so the closed hours of
// the 5-minute rows are copied into hourly rows, and reply rows for half
// as many keys the same way, without the copy. It runs only with
// AFLUEM_REPORT_LOAD=1 (just report-load).
func TestReportLoad(t *testing.T) {
	if os.Getenv("AFLUEM_REPORT_LOAD") != "1" {
		t.Skip("set AFLUEM_REPORT_LOAD=1, or run just report-load")
	}
	keys := setting(t, "AFLUEM_REPORT_LOAD_KEYS", 600)
	shards := setting(t, "AFLUEM_REPORT_LOAD_SHARDS", 4)
	runs := setting(t, "AFLUEM_REPORT_LOAD_RUNS", 10)
	pool := connectiontest.Database(t)
	now := time.Now().UTC().Truncate(time.Hour)
	began := time.Now()
	if _, err := pool.Exec(t.Context(), `
INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, source_type, source_id, ip_pool, shard, sent, delivered, deferred, delivered_tls, attempts_1, lat_2)
SELECT b, (ARRAY['gmail','outlook','yahoo','icloud','proton','other'])[1 + k % 6], 'd' || (k / 6) % 10 || '.example',
    'api_key', 's' || (k / 60) % 20, 'p' || k % 3, s, 7, 6, 1, 5, 6, 6
FROM generate_series($1::timestamptz - interval '15 days', $1::timestamptz - interval '5 minutes', interval '5 minutes') b,
    generate_series(0, $2::int - 1) k, generate_series(0, $3::int - 1) s`, now, keys, shards); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
INSERT INTO delivery_rollups_hourly (hour, mailbox, sending_domain, source_type, source_id, ip_pool, sent, delivered, deferred, delivered_tls, attempts_1, lat_2)
SELECT h, (ARRAY['gmail','outlook','yahoo','icloud','proton','other'])[1 + k % 6], 'd' || (k / 6) % 10 || '.example',
    'api_key', 's' || (k / 60) % 20, 'p' || k % 3, 336, 288, 48, 240, 288, 288
FROM generate_series($1::timestamptz - interval '30 days', $1::timestamptz - interval '15 days 1 hour', interval '1 hour') h,
    generate_series(0, $2::int - 1) k`, now, keys); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
INSERT INTO reply_rollups (bucket, mailbox, sending_domain, code, enhanced, category, shard, attempts, deferred_first, last_seen_at)
SELECT b, (ARRAY['gmail','outlook','yahoo','icloud','proton','other'])[1 + k % 6], 'd' || (k / 6) % 10 || '.example',
    (ARRAY[250, 421, 451, 550, 554])[1 + (k / 60) % 5], '', '', s, 3, 0, b
FROM generate_series($1::timestamptz - interval '15 days', $1::timestamptz - interval '5 minutes', interval '5 minutes') b,
    generate_series(0, $2::int / 2 - 1) k, generate_series(0, $3::int - 1) s`, now, keys, shards); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
INSERT INTO reply_rollups_hourly (hour, mailbox, sending_domain, code, enhanced, category, attempts, deferred_first, last_seen_at)
SELECT h, (ARRAY['gmail','outlook','yahoo','icloud','proton','other'])[1 + k % 6], 'd' || (k / 6) % 10 || '.example',
    (ARRAY[250, 421, 451, 550, 554])[1 + (k / 60) % 5], '', '', 144, 0, h
FROM generate_series($1::timestamptz - interval '30 days', $1::timestamptz - interval '15 days 1 hour', interval '1 hour') h,
    generate_series(0, $2::int / 2 - 1) k`, now, keys); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `ANALYZE delivery_rollups; ANALYZE delivery_rollups_hourly; ANALYZE reply_rollups; ANALYZE reply_rollups_hourly`); err != nil {
		t.Fatal(err)
	}
	var five, hourly int64
	_ = pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM delivery_rollups), (SELECT count(*) FROM delivery_rollups_hourly)`).Scan(&five, &hourly)
	t.Logf("report load: %d keys, %d shards; %d 5-minute rows, %d hourly rows, loaded in %s", keys, shards, five, hourly, time.Since(began).Round(time.Second))

	began = time.Now()
	c := &rollups.Compactor{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Retention: 396 * 24 * time.Hour, Now: func() time.Time { return now }}
	if _, err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Logf("report load: first compaction, copying 15 days of closed hours, in %s", time.Since(began).Round(time.Millisecond))
	exec := func(at time.Time) {
		if _, err := pool.Exec(t.Context(), `UPDATE delivery_rollups SET sent = sent + 1 WHERE bucket = $1`, at); err != nil {
			t.Fatal(err)
		}
	}
	exec(now.Add(-time.Hour))
	began = time.Now()
	if _, err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Logf("report load: a compaction pass, refreshing %s of closed hours, in %s", rollups.Refresh, time.Since(began).Round(time.Millisecond))
	runner := &reports.Runner{Pool: pool, Retention: 396 * 24 * time.Hour, Timeout: time.Minute, Now: func() time.Time { return now }}
	for _, c := range []struct {
		name string
		def  reports.Definition
	}{
		{"30d, provider x source, by day", reports.Definition{Window: "30d", Dimensions: []string{"provider", "source"}, Granularity: reports.GranularityDay}},
		{"30d, provider x sending_domain, total", reports.Definition{Window: "30d", Dimensions: []string{"provider", "sending_domain"}}},
		{"7d, ip_pool, by hour", reports.Definition{Window: "7d", Dimensions: []string{"ip_pool"}, Granularity: reports.GranularityHour}},
		{"24h, provider, by 5m, previous period", reports.Definition{Window: "24h", Dimensions: []string{"provider"}, Granularity: reports.Granularity5m, ComparePrevious: true}},
		{"replies, 30d, code x provider, by day", reports.Definition{Dataset: reports.Replies, Metrics: []string{"attempts"}, Window: "30d", Dimensions: []string{"code", "provider"}, Granularity: reports.GranularityDay}},
		{"replies, 7d, code, by hour", reports.Definition{Dataset: reports.Replies, Metrics: []string{"attempts"}, Window: "7d", Dimensions: []string{"code"}, Granularity: reports.GranularityHour}},
	} {
		def := c.def
		if def.Dataset == "" {
			def.Dataset, def.Metrics = reports.Deliveries, []string{"sent", "delivered_rate", "tls_rate", "latency_p95"}
		}
		times := make([]time.Duration, runs)
		var rows int
		for i := range runs {
			start := time.Now()
			res, err := runner.Run(t.Context(), def)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			times[i], rows = time.Since(start), len(res.Rows)
		}
		slices.Sort(times)
		p95 := times[min(len(times)-1, len(times)*95/100)]
		t.Logf("report load: %s: %d rows, p50 %s, p95 %s", c.name, rows, times[len(times)/2].Round(time.Millisecond), p95.Round(time.Millisecond))
	}
}
