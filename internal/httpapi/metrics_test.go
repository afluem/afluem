package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

func TestStatsMetrics(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	q := store.New(pool)
	now := time.Now().UTC()
	add := func(at time.Time, mailbox, domain string, c rollups.Counts) {
		t.Helper()
		k := rollups.Key{Bucket: at.Truncate(rollups.Bucket), Mailbox: mailbox, SendingDomain: domain}
		if err := rollups.Add(t.Context(), q, k, c); err != nil {
			t.Fatal(err)
		}
	}
	base := now.Add(-2 * time.Hour)
	add(base, "gmail", "example.com", rollups.Counts{Sent: 6, Delivered: 5, Deferred: 1, Latency: [rollups.Bins]int64{0, 0, 5}})
	add(base, "gmail", "news.example.com", rollups.Counts{Sent: 2})
	add(base.Add(time.Hour), "other", "news.example.com", rollups.Counts{Sent: 3, Returned: 1, ReturnedRecipient: 1, SuppressionsAdded: 1})
	add(base.Add(time.Hour), "yahoo", "example.com", rollups.Counts{Sent: 1, Delivered: 1, Latency: [rollups.Bins]int64{1}})
	add(now.Add(-25*time.Hour), "gmail", "example.com", rollups.Counts{Sent: 4})

	t.Run("totals, time rows and the previous period", func(t *testing.T) {
		var r MetricsReport
		a.do(http.MethodGet, "/v1/stats/metrics?window=24h&compare=previous_period&metrics=sent,delivered,deferred,returned,delivered_rate,returned_recipient,suppressions_added,sending_domains,peak_per_minute,latency_p50,delivered_tls,attempts_1", "", http.StatusOK, &r)
		v := r.Totals
		for k, w := range map[string]float32{"sent": 12, "delivered": 6, "deferred": 1, "returned": 1, "delivered_rate": 0.5,
			"returned_recipient": 1, "suppressions_added": 1, "sending_domains": 2, "peak_per_minute": 1.6} {
			if v[k] == nil || *v[k] != w {
				t.Errorf("%s = %v, want %v", k, store.Deref(v[k]), w)
			}
		}
		if v["latency_p50"] == nil || *v["latency_p50"] < 2 || *v["latency_p50"] > 5 {
			t.Errorf("p50 %v, want inside [2, 5)", store.Deref(v["latency_p50"]))
		}
		if v["delivered_tls"] != nil || v["attempts_1"] != nil {
			t.Error("TLS and attempts are not in the rollups and must be null")
		}
		if r.ResolutionSeconds != 3600 || len(r.Rows) != 24 || r.Previous == nil || *(*r.Previous)["sent"] != 4 {
			t.Fatalf("resolution %d rows %d previous %v", r.ResolutionSeconds, len(r.Rows), r.Previous)
		}
		var sum float32
		for _, row := range r.Rows {
			sum += *row.Values["sent"]
		}
		if sum != 12 || *r.Rows[23].Complete {
			t.Errorf("rows sum %v, last complete %v", sum, *r.Rows[23].Complete)
		}
	})

	t.Run("by mailbox with a limit, other and a trend", func(t *testing.T) {
		var r MetricsReport
		a.do(http.MethodGet, "/v1/stats/metrics?window=24h&metrics=sent,peak_per_minute&group_by=mailbox&limit=1&trend_points=4", "", http.StatusOK, &r)
		if len(r.Rows) != 1 || r.Rows[0].Key.Id != "gmail" || r.Rows[0].Key.Label != "Gmail" || *r.Rows[0].Values["sent"] != 8 ||
			r.Rows[0].Values["peak_per_minute"] != nil || r.Other == nil || *(*r.Other)["sent"] != 4 {
			t.Fatalf("rows %+v other %v", r.Rows, r.Other)
		}
		var sum float32
		for _, p := range *r.Rows[0].Trend {
			sum += *p
		}
		if len(*r.Rows[0].Trend) != 4 || sum != 8 {
			t.Errorf("trend %v", *r.Rows[0].Trend)
		}
	})

	t.Run("filters", func(t *testing.T) {
		for path, sent := range map[string]float32{
			"/v1/stats/metrics?metrics=sent&group_by=sending_domain&sending_domain=News.Example.com": 5,
			"/v1/stats/metrics?metrics=sent&mailbox=other":                                           3,
			"/v1/stats/metrics?metrics=sent&mailbox=gmail&mailbox=yahoo":                             9,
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

	t.Run("sources and pools", func(t *testing.T) {
		var defaultPool string
		if err := pool.QueryRow(t.Context(), `SELECT id::text FROM ip_pools WHERE name = 'default'`).Scan(&defaultPool); err != nil {
			t.Fatal(err)
		}
		k := rollups.Key{Bucket: base.Truncate(rollups.Bucket), Mailbox: "gmail", SendingDomain: "example.com",
			Origin: delivery.Origin{SourceType: "api_key", SourceID: "key_01", Pool: defaultPool}}
		if err := rollups.Add(t.Context(), q, k, rollups.Counts{Sent: 7}); err != nil {
			t.Fatal(err)
		}
		for path, sent := range map[string]float32{
			"/v1/stats/metrics?metrics=sent&source=key_01":                    7,
			"/v1/stats/metrics?metrics=sent&ip_pool=default":                  7,
			"/v1/stats/metrics?metrics=sent&ip_pool=bulk":                     0,
			"/v1/stats/metrics?metrics=sent&ip_pool=default&mailbox=yahoo":    0,
			"/v1/stats/metrics?metrics=sent&source=key_01&group_by=mailbox":   7,
			"/v1/stats/metrics?metrics=sent&ip_pool=default&group_by=ip_pool": 7,
		} {
			var r MetricsReport
			a.do(http.MethodGet, path, "", http.StatusOK, &r)
			if got := *r.Totals["sent"]; got != sent {
				t.Errorf("%s: %v, want %v", path, got, sent)
			}
		}
		var r MetricsReport
		a.do(http.MethodGet, "/v1/stats/metrics?window=24h&metrics=sent&group_by=source", "", http.StatusOK, &r)
		if len(r.Rows) != 2 || r.Rows[0].Key.Id != "" || r.Rows[0].Key.Label != "none" || *r.Rows[0].Values["sent"] != 12 ||
			r.Rows[1].Key.Id != "key_01" || *r.Rows[1].Values["sent"] != 7 {
			t.Fatalf("by source %+v", r.Rows)
		}
		r = MetricsReport{}
		a.do(http.MethodGet, "/v1/stats/metrics?window=24h&metrics=sent&group_by=ip_pool", "", http.StatusOK, &r)
		if len(r.Rows) != 2 || r.Rows[1].Key.Id != "default" || r.Rows[1].Key.Label != "default" || *r.Rows[1].Values["sent"] != 7 {
			t.Fatalf("by pool %+v", r.Rows)
		}
	})
}
