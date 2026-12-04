package reports_test

import (
	"errors"
	"io"
	"log/slog"
	"math"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/reports"
	"github.com/afluem/afluem/internal/rollups"
)

var now = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

type seeded struct {
	pool                  *pgxpool.Pool
	runner                *reports.Runner
	key, defaultPool, txn string
}

// seed writes 5-minute rows of the last day and hourly rows of 20 days
// ago, from an API key through two pools and from no source.
func seed(t *testing.T) seeded {
	t.Helper()
	pool := connectiontest.Database(t)
	s := seeded{pool: pool, runner: &reports.Runner{Pool: pool, Retention: 396 * 24 * time.Hour, Now: func() time.Time { return now }}}
	if err := pool.QueryRow(t.Context(), `INSERT INTO api_keys (name, prefix, secret_hash) VALUES ('Billing', 'af_test', '\x00') RETURNING id::text`).Scan(&s.key); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT id::text FROM ip_pools WHERE name = 'default'`).Scan(&s.defaultPool); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `INSERT INTO ip_pools (name) VALUES ('transactional') RETURNING id::text`).Scan(&s.txn); err != nil {
		t.Fatal(err)
	}
	five := `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, source_type, source_id, ip_pool, shard, sent, delivered, delivered_tls, attempts_1)
		VALUES ($1, $2, 'example.com', $3, $4, $5, $6, $7, $7, $8, $7)`
	hourly := `INSERT INTO delivery_rollups_hourly (hour, mailbox, sending_domain, source_type, source_id, ip_pool, sent, delivered, delivered_tls, attempts_1)
		VALUES ($1, $2, 'example.com', $3, $4, $5, $6, $6, $7, $6)`
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{five, []any{now.Add(-2 * time.Hour), "gmail", "api_key", s.key, s.defaultPool, 0, 10, 10}},
		{five, []any{now.Add(-2 * time.Hour), "gmail", "api_key", s.key, s.defaultPool, 1, 5, 0}},
		{five, []any{now.Add(-3 * time.Hour), "outlook", "api_key", s.key, s.txn, 0, 4, 4}},
		{five, []any{now.Add(-3 * time.Hour), "yahoo", "", "", "", 0, 1, 0}},
		{hourly, []any{now.Add(-20 * 24 * time.Hour), "gmail", "api_key", s.key, s.defaultPool, 100, 50}},
	} {
		if _, err := pool.Exec(t.Context(), q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func near(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 1e-9 }

func TestAReportReadsTheFiveMinuteAndHourlyCountersAsOne(t *testing.T) {
	s := seed(t)
	res, err := s.runner.Run(t.Context(), reports.Definition{Dataset: reports.Deliveries, Metrics: []string{"sent", "tls_rate"}, Dimensions: []string{"provider"}, Window: "30d"})
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.Totals["sent"], 120) || !near(res.Totals["tls_rate"], 64.0/120) {
		t.Fatalf("totals %v %v, want 120 sent over both tables and 64 of 120 over TLS", *res.Totals["sent"], *res.Totals["tls_rate"])
	}
	if len(res.Rows) != 3 || res.Rows[0].Dimensions["provider"] != (reports.Value{Key: "gmail", Label: "Gmail"}) || !near(res.Rows[0].Values["sent"], 115) {
		t.Fatalf("rows %+v, want Gmail first with 115", res.Rows)
	}
}

func TestDimensionsAreLabelledAndFiltered(t *testing.T) {
	s := seed(t)
	res, err := s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.Deliveries, Metrics: []string{"sent"}, Dimensions: []string{"source", "ip_pool"}, Window: "24h",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		source, pool reports.Value
		sent         float64
	}{
		{reports.Value{Key: s.key, Label: "Billing"}, reports.Value{Key: "default", Label: "default"}, 15},
		{reports.Value{Key: s.key, Label: "Billing"}, reports.Value{Key: "transactional", Label: "transactional"}, 4},
		{reports.Value{Label: "none"}, reports.Value{Label: "none"}, 1},
	}
	if len(res.Rows) != len(want) {
		t.Fatalf("%d rows, want %d: %+v", len(res.Rows), len(want), res.Rows)
	}
	for i, w := range want {
		r := res.Rows[i]
		if r.Dimensions["source"] != w.source || r.Dimensions["ip_pool"] != w.pool || !near(r.Values["sent"], w.sent) {
			t.Errorf("row %d = %+v %v, want %+v %+v %v", i, r.Dimensions, *r.Values["sent"], w.source, w.pool, w.sent)
		}
	}
	res, err = s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.Deliveries, Metrics: []string{"sent"}, Window: "24h", Filters: map[string][]string{"ip_pool": {"transactional"}},
	})
	if err != nil || !near(res.Totals["sent"], 4) {
		t.Fatalf("pool transactional: %v, %v; want 4", res.Totals, err)
	}
}

func TestTimeSlotsTheLimitAndThePreviousPeriod(t *testing.T) {
	s := seed(t)
	res, err := s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.Deliveries, Metrics: []string{"sent"}, Dimensions: []string{"provider"}, Granularity: reports.GranularityHour,
		Window: "24h", Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	type got struct {
		at    time.Time
		label string
		other bool
		sent  float64
	}
	var rows []got
	for _, r := range res.Rows {
		rows = append(rows, got{r.Time, r.Dimensions["provider"].Label, r.Other, *r.Values["sent"]})
	}
	want := []got{
		{now.Add(-3 * time.Hour), "", true, 5},
		{now.Add(-2 * time.Hour), "Gmail", false, 15},
	}
	if len(rows) != len(want) || rows[0] != want[0] || rows[1] != want[1] {
		t.Fatalf("rows %+v\nwant %+v", rows, want)
	}

	res, err = s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.Deliveries, Metrics: []string{"sent"}, Granularity: reports.GranularityWeek,
		Start: now.Add(-21 * 24 * time.Hour), End: now, ComparePrevious: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || res.Rows[0].Time.Weekday() != time.Monday || !near(res.Rows[0].Values["sent"], 100) || !near(res.Rows[1].Values["sent"], 20) {
		t.Fatalf("weeks %+v, want Monday weeks with 100 and 20", res.Rows)
	}
	if !near(res.PreviousTotals["sent"], 0) {
		t.Errorf("previous period %v, want 0", *res.PreviousTotals["sent"])
	}
}

func TestDefinitionsOutsideTheLimitsAreRefused(t *testing.T) {
	s := seed(t)
	base := func() reports.Definition {
		return reports.Definition{Dataset: reports.Deliveries, Metrics: []string{"sent"}, Window: "24h"}
	}
	for name, c := range map[string]struct {
		change func(*reports.Definition)
		large  bool
	}{
		"unknown dataset":           {func(d *reports.Definition) { d.Dataset = "contacts" }, false},
		"unknown metric":            {func(d *reports.Definition) { d.Metrics = []string{"opens"} }, false},
		"three dimensions":          {func(d *reports.Definition) { d.Dimensions = []string{"provider", "source", "ip_pool"} }, false},
		"a dimension twice":         {func(d *reports.Definition) { d.Dimensions = []string{"source", "source"} }, false},
		"unknown pool":              {func(d *reports.Definition) { d.Filters = map[string][]string{"ip_pool": {"bulk"}} }, false},
		"start after end":           {func(d *reports.Definition) { d.Window, d.Start, d.End = "", now, now.Add(-time.Hour) }, false},
		"5m over two days":          {func(d *reports.Definition) { d.Window, d.Granularity = "7d", reports.Granularity5m }, true},
		"hour over 90 days":         {func(d *reports.Definition) { d.Window, d.Granularity = "90d", reports.GranularityHour }, true},
		"before the retention":      {func(d *reports.Definition) { d.Window, d.Start, d.End = "", now.Add(-400*24*time.Hour), now }, true},
		"previous before retention": {func(d *reports.Definition) { d.Window, d.ComparePrevious = "365d", true }, true},
	} {
		d := base()
		c.change(&d)
		_, err := s.runner.Run(t.Context(), d)
		var bad reports.Invalid
		var large reports.TooLarge
		if c.large && !errors.As(err, &large) || !c.large && !errors.As(err, &bad) {
			t.Errorf("%s: %v (%T), want large %v", name, err, err, c.large)
		}
	}
}

func TestSendingDomainsCountsDistinctDomainsWithoutTheDimension(t *testing.T) {
	s := seed(t)
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, shard, sent) VALUES ($1, 'gmail', 'other.org', 0, 2)`, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{reports.GranularityNone, reports.Granularity5m} {
		res, err := s.runner.Run(t.Context(), reports.Definition{Dataset: reports.Deliveries, Metrics: []string{"sent", "sending_domains"}, Dimensions: []string{"provider"}, Granularity: g, Window: "24h"})
		if err != nil {
			t.Fatal(err)
		}
		if !near(res.Totals["sending_domains"], 2) || !near(res.Totals["sent"], 22) {
			t.Errorf("granularity %q: totals sent %v, sending_domains %v; want 22 and 2", g, *res.Totals["sent"], *res.Totals["sending_domains"])
		}
	}
}

func TestAWindowNotOnTheHourReadsTheFiveMinuteRowsAfterACompaction(t *testing.T) {
	s := seed(t)
	at := now.Add(5 * time.Minute)
	c := &rollups.Compactor{Pool: s.pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Retention: 396 * 24 * time.Hour, Now: func() time.Time { return at }}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, shard, sent) VALUES ($1, 'gmail', 'example.com', 0, 50)`, at.Add(-24*time.Hour+10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	runner := &reports.Runner{Pool: s.pool, Retention: 396 * 24 * time.Hour, Now: func() time.Time { return at }}
	for _, g := range []string{reports.GranularityNone, reports.GranularityHour} {
		res, err := runner.Run(t.Context(), reports.Definition{Dataset: reports.Deliveries, Metrics: []string{"sent"}, Granularity: g, Window: "24h"})
		if err != nil {
			t.Fatal(err)
		}
		if !near(res.Totals["sent"], 70) {
			t.Errorf("granularity %q from %s: sent %v, want 70 with the rows of the first partial hour", g, res.Start, *res.Totals["sent"])
		}
	}

	if _, err := s.pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, shard, sent) VALUES ($1, 'gmail', 'example.com', 0, 3)`, at.Add(-35*time.Minute)); err != nil {
		t.Fatal(err)
	}
	res, err := runner.Run(t.Context(), reports.Definition{Dataset: reports.Deliveries, Metrics: []string{"sent"}, Granularity: reports.GranularityHour, Window: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.Totals["sent"], 73) {
		t.Errorf("a late write into the hour before the current one: sent %v, want 73 before the next compaction", *res.Totals["sent"])
	}
}
