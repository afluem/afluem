package reports_test

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/reports"
	"github.com/afluem/afluem/internal/requestlog"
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

func TestEveryFieldHasALabelAndEveryMetricAGroup(t *testing.T) {
	for _, d := range reports.Catalog() {
		if d.Label == "" || len(d.Granularities()) == 0 {
			t.Errorf("dataset %s", d.Name)
		}
		for _, f := range d.Dimensions {
			if f.Label == "" || f.Unit != "" || f.Group != "" || f.Better != reports.BetterNone {
				t.Errorf("%s dimension %+v", d.Name, f)
			}
		}
		for _, f := range d.Metrics {
			if f.Label == "" || f.Unit == "" || f.Group == "" {
				t.Errorf("%s metric %+v", d.Name, f)
			}
		}
	}
	if g := reports.Catalog()[2].Granularities(); g[0] != reports.GranularityHour || len(g) != 4 {
		t.Errorf("ips granularities %v", g)
	}
}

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

func TestRepliesReadTheFiveMinuteAndHourlyRows(t *testing.T) {
	s := seed(t)
	five := `INSERT INTO reply_rollups (bucket, mailbox, sending_domain, code, enhanced, category, shard, attempts, deferred_first, last_seen_at)
		VALUES ($1, $2, 'example.com', $3, $4, $5, $6, $7, $8, $1)`
	for _, args := range [][]any{
		{now.Add(-2 * time.Hour), "gmail", 421, "4.7.28", "rate_limited", 0, 5, 0},
		{now.Add(-2 * time.Hour), "gmail", 421, "4.7.28", "rate_limited", 1, 3, 0},
		{now.Add(-3 * time.Hour), "outlook", 550, "5.1.1", "recipient", 0, 2, 1},
		{now.Add(-3 * time.Hour), "outlook", 250, "2.0.0", "", 0, 40, 0},
	} {
		if _, err := s.pool.Exec(t.Context(), five, args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO reply_rollups_hourly (hour, mailbox, sending_domain, code, enhanced, category, attempts, deferred_first, last_seen_at)
		VALUES ($1, 'gmail', 'example.com', 421, '4.7.28', 'rate_limited', 10, 0, $1)`, now.Add(-20*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	res, err := s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.Replies, Metrics: []string{"attempts", "deferred_first"}, Dimensions: []string{"code", "provider"}, Window: "30d",
		Filters: map[string][]string{"code": {"4xx", "550"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.Totals["attempts"], 20) || !near(res.Totals["deferred_first"], 1) || len(res.Rows) != 2 ||
		res.Rows[0].Dimensions["code"] != (reports.Value{Key: "421", Label: "421"}) || res.Rows[0].Dimensions["provider"].Label != "Gmail" || !near(res.Rows[0].Values["attempts"], 18) {
		t.Fatalf("totals %v rows %+v", res.Totals, res.Rows)
	}
	res, err = s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.Replies, Metrics: []string{"attempts"}, Dimensions: []string{"category"}, Granularity: reports.Granularity5m, Window: "24h",
		Filters: map[string][]string{"category": {"rate_limited"}},
	})
	if err != nil || !near(res.Totals["attempts"], 8) || len(res.Rows) != 1 {
		t.Fatalf("5m by category: %v %+v", err, res)
	}
	_, err = s.runner.Run(t.Context(), reports.Definition{Dataset: reports.Replies, Metrics: []string{"attempts"}, Window: "24h", Filters: map[string][]string{"code": {"4yz"}}})
	var bad reports.Invalid
	if !errors.As(err, &bad) {
		t.Errorf("a code that is not a number: %v, want Invalid", err)
	}
}

func TestIPsCountByHourAndAddress(t *testing.T) {
	s := seed(t)
	var ip1, ip2 string
	for i, dst := range []*string{&ip1, &ip2} {
		pool := s.defaultPool
		if i == 1 {
			pool = s.txn
		}
		if err := s.pool.QueryRow(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at)
			VALUES ($1::uuid, 'eni-1', $2, '10.0.0.' || $3::text, 'eipalloc-' || $3::text, 'eipassoc-' || $3::text, now()) RETURNING id::text`,
			pool, fmt.Sprintf("192.0.2.%d", 10+i), fmt.Sprint(i)).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	add := `INSERT INTO ip_rollups (ip_id, hour, mailbox, shard, delivered, deferred, returned) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)`
	for _, args := range [][]any{
		{ip1, now.Add(-2 * time.Hour), "gmail", 0, 8, 2, 0},
		{ip1, now.Add(-2 * time.Hour), "gmail", 1, 2, 0, 0},
		{ip1, now.Add(-3 * time.Hour), "yahoo", 0, 1, 0, 1},
		{ip2, now.Add(-3 * time.Hour), "gmail", 0, 0, 4, 0},
	} {
		if _, err := s.pool.Exec(t.Context(), add, args...); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.IPs, Metrics: []string{"attempts", "deferred_rate"}, Dimensions: []string{"ip"}, Window: "24h", SortBy: "deferred_rate",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.Totals["attempts"], 18) || len(res.Rows) != 2 || res.Rows[0].Dimensions["ip"].Key != "192.0.2.11" || !near(res.Rows[0].Values["deferred_rate"], 1) ||
		!near(res.Rows[1].Values["deferred_rate"], 2.0/14) || !res.Start.Equal(now.Add(-24*time.Hour)) {
		t.Fatalf("start %s totals %v rows %+v", res.Start, res.Totals, res.Rows)
	}
	res, err = s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.IPs, Metrics: []string{"delivered"}, Dimensions: []string{"ip_pool"}, Granularity: reports.GranularityHour, Window: "24h",
		Filters: map[string][]string{"provider": {"gmail"}, "ip_pool": {"default"}},
	})
	if err != nil || !near(res.Totals["delivered"], 10) || len(res.Rows) != 1 || res.Rows[0].Dimensions["ip_pool"].Key != "default" {
		t.Fatalf("by pool: %v %+v", err, res)
	}
	_, err = s.runner.Run(t.Context(), reports.Definition{Dataset: reports.IPs, Metrics: []string{"delivered"}, Granularity: reports.Granularity5m, Window: "1h"})
	var bad reports.Invalid
	if !errors.As(err, &bad) {
		t.Errorf("5m slots of an hourly dataset: %v, want Invalid", err)
	}
}

func TestDMARCAndTLSReportsCountOnTheDayTheyCover(t *testing.T) {
	s := seed(t)
	exec := func(sql string, args ...any) string {
		t.Helper()
		var id string
		if err := s.pool.QueryRow(t.Context(), sql+" RETURNING id::text", args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	domain := exec(`INSERT INTO domains (name, dkim_selector, dkim_public_key, dkim_private_key) VALUES ('example.com', 'afl1', 'k', '\x00')`)
	day := now.Truncate(24*time.Hour).AddDate(0, 0, -2)
	report := func(org string, begin time.Time) string {
		return exec(`INSERT INTO dmarc_reports (domain_id, org_name, org_email, report_id, begin_at, end_at, policy, received_at)
			VALUES ($1::uuid, $2, 'dmarc@' || $2, $3, $4, $5, 'p=none', $5)`, domain, org, org+begin.Format("20060102"), begin, begin.Add(24*time.Hour))
	}
	record := `INSERT INTO dmarc_records (report_id, source_ip, count, disposition, dkim, spf, header_from, envelope_from, dkim_domain, spf_domain)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, 'example.com', 'example.com', 'example.com', 'example.com')`
	g1, y1, g2 := report("google.com", day), report("yahoo.com", day), report("google.com", day.AddDate(0, 0, 1))
	for _, args := range [][]any{
		{g1, "192.0.2.10", 90, "none", "pass", "pass"},
		{g1, "198.51.100.7", 10, "quarantine", "fail", "fail"},
		{y1, "192.0.2.10", 20, "none", "pass", "fail"},
		{g2, "192.0.2.10", 50, "none", "pass", "pass"},
	} {
		if _, err := s.pool.Exec(t.Context(), record, args...); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.DMARC, Metrics: []string{"messages", "passed_rate", "quarantined"}, Dimensions: []string{"reporter"},
		Granularity: reports.GranularityDay, Window: "7d",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.Totals["messages"], 170) || !near(res.Totals["passed_rate"], 160.0/170) || !near(res.Totals["quarantined"], 10) || len(res.Rows) != 3 ||
		!res.Rows[0].Time.Equal(day) || res.Rows[0].Dimensions["reporter"].Key != "google.com" || !near(res.Rows[0].Values["messages"], 100) ||
		!res.Rows[2].Time.Equal(day.AddDate(0, 0, 1)) {
		t.Fatalf("totals %v rows %+v", res.Totals, res.Rows)
	}
	res, err = s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.DMARC, Metrics: []string{"messages"}, Dimensions: []string{"source_ip"}, Window: "7d",
		Filters: map[string][]string{"dkim": {"fail"}},
	})
	if err != nil || !near(res.Totals["messages"], 10) || len(res.Rows) != 1 || res.Rows[0].Dimensions["source_ip"].Key != "198.51.100.7" {
		t.Fatalf("failing sources: %v %+v", err, res)
	}

	tls := exec(`INSERT INTO tlsrpt_received (org_name, contact, report_id, begin_at, end_at, received_at) VALUES ('google.com', 'tls@google.com', 'r1', $1, $2, $2)`, day, day.Add(24*time.Hour))
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO tlsrpt_received_policies (report_id, policy_type, policy_domain, successful, failed)
		VALUES ($1::uuid, 'sts', 'mail.example.com', 95, 5), ($1::uuid, 'no-policy-found', 'bounce.example.com', 10, 0)`, tls); err != nil {
		t.Fatal(err)
	}
	res, err = s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.TLSReports, Metrics: []string{"sessions", "failed_rate"}, Dimensions: []string{"policy_type"}, Window: "7d",
	})
	if err != nil || !near(res.Totals["sessions"], 110) || len(res.Rows) != 2 || res.Rows[0].Dimensions["policy_type"].Key != "sts" || !near(res.Rows[0].Values["failed_rate"], 0.05) {
		t.Fatalf("tls: %v %+v", err, res)
	}
	_, err = s.runner.Run(t.Context(), reports.Definition{Dataset: reports.TLSReports, Metrics: []string{"sessions"}, Granularity: reports.GranularityHour, Window: "7d"})
	var bad reports.Invalid
	if !errors.As(err, &bad) {
		t.Errorf("hour slots of a daily dataset: %v, want Invalid", err)
	}
}

func TestRequestsCountTheRequestLog(t *testing.T) {
	s := seed(t)
	parts := &requestlog.Partitions{Pool: s.pool, Log: slog.New(slog.DiscardHandler), Retention: 21 * 24 * time.Hour, Now: func() time.Time { return now }}
	if err := parts.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec := requestlog.NewRecorder(s.pool, slog.New(slog.DiscardHandler), 16)
	billing := requestlog.Actor{Type: requestlog.ActorAPIKey, ID: "k1", Name: "billing"}
	claude := requestlog.Actor{Type: requestlog.ActorMCPClient, ID: "g1", Name: "Claude Code", OnBehalfOf: "ana@example.com"}
	for i, e := range []requestlog.Entry{
		{Source: requestlog.SourceAPIKey, Operation: "sendEmail", Status: 202, Duration: 100 * time.Millisecond, Actor: billing},
		{Source: requestlog.SourceAPIKey, Operation: "sendEmail", Status: 202, Duration: 300 * time.Millisecond, Actor: billing},
		{Source: requestlog.SourceAPIKey, Operation: "sendEmail", Status: 429, Duration: 20 * time.Millisecond, Actor: billing},
		{Source: requestlog.SourceMCP, Operation: "list_domains", Status: 200, Duration: 80 * time.Millisecond, Actor: claude},
		{Source: requestlog.SourceSMTP, Operation: "AUTH", Status: 535, Duration: 500 * time.Millisecond},
	} {
		e.At = now.Add(-time.Hour - time.Duration(i)*time.Second)
		e.ID, e.Method, e.Path = requestlog.NewID(e.At), "POST", "/v1/emails"
		rec.Record(e)
	}
	rec.Flush(t.Context())
	res, err := s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.Requests, Metrics: []string{"requests", "succeeded", "client_errors", "server_errors", "success_rate", "duration_avg"},
		Dimensions: []string{"request_source", "actor"}, Window: "24h",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !near(res.Totals["requests"], 5) || !near(res.Totals["succeeded"], 3) || !near(res.Totals["client_errors"], 1) ||
		!near(res.Totals["server_errors"], 1) || !near(res.Totals["success_rate"], 0.6) || !near(res.Totals["duration_avg"], 0.2) || len(res.Rows) != 3 {
		t.Fatalf("totals %v rows %+v", res.Totals, res.Rows)
	}
	if r := res.Rows[0]; r.Dimensions["actor"] != (reports.Value{Key: "k1", Label: "billing"}) || r.Dimensions["request_source"].Key != "api_key" || !near(r.Values["requests"], 3) {
		t.Fatalf("first row %+v", r)
	}
	res, err = s.runner.Run(t.Context(), reports.Definition{
		Dataset: reports.Requests, Metrics: []string{"requests"}, Dimensions: []string{"status"}, Window: "24h",
		Filters: map[string][]string{"status": {"4xx", "535"}},
	})
	if err != nil || !near(res.Totals["requests"], 2) || len(res.Rows) != 2 {
		t.Fatalf("status filter: %v %+v", err, res)
	}
	_, err = s.runner.Run(t.Context(), reports.Definition{Dataset: reports.Requests, Metrics: []string{"requests"}, Window: "24h", Filters: map[string][]string{"status": {"9xx"}}})
	var bad reports.Invalid
	if !errors.As(err, &bad) {
		t.Errorf("a status that is not a code: %v, want Invalid", err)
	}
}
