package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

func TestStatsQueue(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO provider_connections (id, provider, account_id, region, external_id, queue_url)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ses', '123456789012', 'us-east-1', 'afl-ext-q', 'https://sqs.us-east-1.amazonaws.com/123456789012/q')`)
	now := time.Now().UTC()
	deferred := func(pm, rcpt, domain, state string, age time.Duration) {
		exec(`INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at, sent_at, mailbox, sending_domain)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3, true, $4, $4, $4, 'x', $5)`, pm, rcpt, state, now.Add(-age), domain)
	}
	deferred("d1", "ana@gmail.com", "example.com", "deferred", 2*time.Minute)
	deferred("d2", "bia@gmail.com", "example.com", "deferred", 3*time.Hour)
	deferred("d3", "cid@yahoo.com", "news.example.com", "deferred", 30*time.Minute)
	deferred("ok", "dan@gmail.com", "example.com", "delivered", time.Minute)
	exec(`INSERT INTO sends (id, key, connection_id, version, subject, html, text, from_address)
		VALUES ('00000000-0000-0000-0000-0000000000a1', 'k1', '00000000-0000-0000-0000-000000000001', 1, 's', 'h', 't', 'News <news@example.com>')`)
	outbox := func(rcpt, state string, attempts int, age time.Duration) {
		exec(`INSERT INTO outbox (connection_id, send_id, recipient, state, attempts, next_attempt_at, created_at)
			VALUES ('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-0000000000a1', $1, $2, $3, now(), $4)`, rcpt, state, attempts, now.Add(-age))
	}
	outbox("eve@corp.example", "queued", 0, time.Minute)
	outbox("fay@corp.example", "retry", 2, 50*time.Hour)
	outbox("gil@corp.example", "accepted", 1, time.Minute)
	k := rollups.Key{Bucket: now.Truncate(rollups.Bucket), Mailbox: "gmail", SendingDomain: "example.com"}
	if err := rollups.Add(t.Context(), store.New(pool), k, rollups.Counts{Sent: 40}); err != nil {
		t.Fatal(err)
	}

	var snap QueueSnapshot
	a.do(http.MethodGet, "/v1/stats/queue", "", http.StatusOK, &snap)
	if snap.Total != 5 || snap.NeverAttempted != 1 || snap.Retrying != 4 || snap.Expiring24h != 1 || snap.OldestSeconds < 50*3600 {
		t.Fatalf("snapshot %+v", snap)
	}
	if len(snap.AgeBuckets) != 8 || len(snap.Providers) != 3 || snap.Providers[0].Provider.Id != "gmail" || snap.Providers[0].Total != 2 {
		t.Fatalf("providers %+v", snap.Providers)
	}
	gmail := snap.Providers[0]
	if gmail.Counts[0] != 1 || gmail.Counts[7] != 0 || gmail.Counts[6] != 1 || gmail.RatePerMinute <= 3 || gmail.LimitPerMinute != nil || gmail.PausedAt != nil {
		t.Errorf("gmail %+v", gmail)
	}
	for path, total := range map[string]int{
		"/v1/stats/queue?provider=yahoo":                  1,
		"/v1/stats/queue?provider=other":                  2,
		"/v1/stats/queue?sending_domain=News.Example.com": 1,
		"/v1/stats/queue?sending_domain=example.com":      4,
		"/v1/stats/queue?source=key_01":                   0,
	} {
		var s QueueSnapshot
		a.do(http.MethodGet, path, "", http.StatusOK, &s)
		if s.Total != total {
			t.Errorf("%s: %d, want %d", path, s.Total, total)
		}
	}
}
