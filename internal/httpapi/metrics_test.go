package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestStatsMetrics(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	var conn string
	if err := pool.QueryRow(t.Context(), `INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
		VALUES ('ses', '123456789012', 'us-east-1', 'afl-ext-x', 'https://sqs.us-east-1.amazonaws.com/123456789012/q') RETURNING id`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	insert := func(key, rcpt, state, identity string, at time.Time) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(t.Context(), `INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at, sent_at, identity)
			VALUES ($1, $2, $3, $4, true, $5, $5, $5, $6) RETURNING id`, conn, key, rcpt, state, at, identity).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	event := func(key, rcpt, typ string, at time.Time, category *string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `INSERT INTO delivery_events (connection_id, key, source, type, provider_message_id, recipient, occurred_at, reply_code, category)
			VALUES ($1, $2, 'ses', $3, $4, $5, $6, CASE WHEN $7::text IS NULL THEN NULL ELSE 550 END, $7)`, conn, key+typ+at.String(), typ, key, rcpt, at, category); err != nil {
			t.Fatal(err)
		}
	}
	base := now.Add(-2 * time.Hour)
	insert("m1", "ana@gmail.com", "delivered", "example.com", base)
	event("m1", "ana@gmail.com", "delivered", base.Add(2*time.Second), nil)
	insert("m2", "bia@gmail.com", "delivered", "example.com", base)
	event("m2", "bia@gmail.com", "deferred", base.Add(time.Minute), nil)
	event("m2", "bia@gmail.com", "delivered", base.Add(10*time.Minute), nil)
	unknown := "recipient_unknown"
	bounced := insert("m3", "cid@corp.example.org", "bounced", "news.example.com", base.Add(time.Hour))
	event("m3", "cid@corp.example.org", "bounced", base.Add(time.Hour+time.Second), &unknown)
	if _, err := pool.Exec(t.Context(), `INSERT INTO suppression_records (tenant, recipient, topic, reason, occurred_at, created_at, updated_at, version, message_id)
		VALUES ('default', 'cid@corp.example.org', '*', 'hard_bounce', now(), now(), now(), 1, $1)`, bounced); err != nil {
		t.Fatal(err)
	}
	insert("m4", "dan@yahoo.com", "deferred", "example.com", base.Add(time.Hour))
	insert("old", "eve@gmail.com", "delivered", "example.com", now.Add(-25*time.Hour))

	all := "metrics=sent,delivered,returned,delivered_rate,returned_rate,latency_p50,latency_p95,deferral_attempts,returned_recipient,suppressions_added,sending_domains,peak_per_minute,delivered_tls,attempts_1,latency_1s_5s"

	t.Run("totals, time rows and the previous period", func(t *testing.T) {
		var r MetricsReport
		a.do(http.MethodGet, "/v1/stats/metrics?window=24h&compare=previous_period&"+all, "", http.StatusOK, &r)
		v := r.Totals
		want := map[string]float32{"sent": 4, "delivered": 2, "returned": 1, "delivered_rate": 0.5, "returned_rate": 0.25, "latency_p50": 2, "latency_p95": 600,
			"deferral_attempts": 1, "returned_recipient": 1, "suppressions_added": 1, "sending_domains": 2, "peak_per_minute": 2, "latency_1s_5s": 1}
		for k, w := range want {
			if v[k] == nil || *v[k] != w {
				t.Errorf("%s = %v, want %v", k, deref(v[k]), w)
			}
		}
		if v["delivered_tls"] != nil || v["attempts_1"] != nil {
			t.Errorf("TLS and attempts of observed mail must be null: %v %v", v["delivered_tls"], v["attempts_1"])
		}
		if r.ResolutionSeconds != 3600 || len(r.Rows) != 24 || r.Previous == nil || *(*r.Previous)["sent"] != 1 {
			t.Fatalf("resolution %d rows %d previous %v", r.ResolutionSeconds, len(r.Rows), r.Previous)
		}
		var sum float32
		for _, row := range r.Rows {
			sum += *row.Values["sent"]
		}
		if sum != 4 || *r.Rows[23].Complete {
			t.Errorf("rows sum %v, last complete %v", sum, *r.Rows[23].Complete)
		}
	})

	t.Run("by provider with a limit, other and a trend", func(t *testing.T) {
		var r MetricsReport
		a.do(http.MethodGet, "/v1/stats/metrics?window=24h&metrics=sent,delivered&group_by=provider&limit=1&trend_points=4", "", http.StatusOK, &r)
		if len(r.Rows) != 1 || r.Rows[0].Key.Id != "gmail" || *r.Rows[0].Values["sent"] != 2 || r.Other == nil || *(*r.Other)["sent"] != 2 {
			t.Fatalf("rows %+v other %v", r.Rows, r.Other)
		}
		trend := *r.Rows[0].Trend
		var sum float32
		for _, p := range trend {
			sum += *p
		}
		if len(trend) != 4 || sum != 2 {
			t.Errorf("trend %v", trend)
		}
	})

	t.Run("filters", func(t *testing.T) {
		for path, sent := range map[string]float32{
			"/v1/stats/metrics?metrics=sent&group_by=sending_domain&sending_domain=News.Example.com": 1,
			"/v1/stats/metrics?metrics=sent&provider=other":                                          1,
			"/v1/stats/metrics?metrics=sent&provider=gmail&provider=yahoo":                           3,
			"/v1/stats/metrics?metrics=sent&source=key_01":                                           0,
		} {
			var r MetricsReport
			a.do(http.MethodGet, path, "", http.StatusOK, &r)
			if got := *r.Totals["sent"]; got != sent {
				t.Errorf("%s: %v, want %v", path, got, sent)
			}
		}
		a.do(http.MethodGet, "/v1/stats/metrics?metrics=bogus", "", http.StatusBadRequest, nil)
		a.do(http.MethodGet, "/v1/stats/metrics?metrics=sent&trend_points=30", "", http.StatusBadRequest, nil)
	})
}
