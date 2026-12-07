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
	queued := func(rcpt, state string, attempts int, age time.Duration) {
		exec(`WITH b AS (INSERT INTO mta_bodies (id, raw) VALUES (gen_random_uuid(), 'x') RETURNING id)
			INSERT INTO mta_queue (recipient, recipient_domain, mailbox, destination, mail_from, sending_domain, pool_id, body_id, state, attempts, created_at)
			SELECT $1, split_part($1, '@', 2), 'other', split_part($1, '@', 2), 'b+x@bounce.example.com', 'example.com', p.id, b.id, $2, $3, $4 FROM ip_pools p, b WHERE p.name = 'default'`,
			rcpt, state, attempts, now.Add(-age))
	}
	queued("eve@corp.example", "queued", 0, time.Minute)
	queued("fay@corp.example", "queued", 2, 50*time.Hour)
	queued("gil@corp.example", "delivered", 1, time.Minute)
	k := rollups.Key{Bucket: now.Truncate(rollups.Bucket), Mailbox: "gmail", SendingDomain: "example.com"}
	if err := rollups.Add(t.Context(), store.New(pool), k, rollups.Counts{Sent: 40}); err != nil {
		t.Fatal(err)
	}

	var snap QueueSnapshot
	a.do(http.MethodGet, "/v1/stats/queue", "", http.StatusOK, &snap)
	if snap.Total != 5 || snap.NeverAttempted != 1 || snap.Retrying != 4 || snap.Expiring24h != 1 || snap.OldestSeconds < 50*3600 {
		t.Fatalf("snapshot %+v", snap)
	}
	if len(snap.AgeBuckets) != 8 || len(snap.Mailboxes) != 3 || snap.Mailboxes[0].Mailbox.Id != "gmail" || snap.Mailboxes[0].Total != 2 {
		t.Fatalf("providers %+v", snap.Mailboxes)
	}
	gmail := snap.Mailboxes[0]
	if gmail.Counts[0] != 1 || gmail.Counts[7] != 0 || gmail.Counts[6] != 1 || gmail.RatePerMinute <= 3 || gmail.PausedAt != nil {
		t.Errorf("gmail %+v", gmail)
	}
	for path, total := range map[string]int{
		"/v1/stats/queue?mailbox=yahoo":                   1,
		"/v1/stats/queue?mailbox=other":                   2,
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

func TestQueueActionsOnTheInstanceQueue(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO provider_connections (provider) VALUES ('afluem')`)
	row := func(rcpt, mailbox string, attempts int, next time.Duration) {
		exec(`WITH b AS (INSERT INTO mta_bodies (id, raw) VALUES (gen_random_uuid(), 'x') RETURNING id)
			INSERT INTO mta_queue (recipient, recipient_domain, mailbox, destination, mail_from, sending_domain, pool_id, body_id, attempts, next_attempt_at)
			SELECT $1, split_part($1, '@', 2), $2::text, CASE WHEN $2::text = 'other' THEN split_part($1, '@', 2) ELSE $2::text END, 'b+x@bounce.example.com', 'example.com', p.id, b.id, $3, now() + make_interval(secs => $4) FROM ip_pools p, b WHERE p.name = 'default'`,
			rcpt, mailbox, attempts, next.Seconds())
	}
	row("ana@gmail.com", "gmail", 2, time.Hour)
	row("bia@gmail.com", "gmail", 1, 10*time.Minute)
	row("cid@gmail.com", "gmail", 0, 0)
	row("dan@yahoo.com", "yahoo", 3, time.Hour)

	var snap QueueSnapshot
	a.do(http.MethodGet, "/v1/stats/queue", "", http.StatusOK, &snap)
	if snap.Total != 4 || snap.Retrying != 3 || snap.NeverAttempted != 1 {
		t.Fatalf("snapshot %d retrying %d never %d", snap.Total, snap.Retrying, snap.NeverAttempted)
	}

	var state QueueState
	a.do(http.MethodPost, "/v1/queues/outlook/pause", "", http.StatusOK, &state)
	if state.PausedAt == nil || state.Mailbox.Id != "outlook" {
		t.Fatalf("paused %+v", state)
	}
	first := *state.PausedAt
	a.do(http.MethodPost, "/v1/queues/outlook/pause", "", http.StatusOK, &state)
	if !state.PausedAt.Equal(first) {
		t.Errorf("pausing again moved paused_at")
	}
	a.do(http.MethodGet, "/v1/stats/queue", "", http.StatusOK, &snap)
	var outlook *QueueMailboxRow
	for i := range snap.Mailboxes {
		if snap.Mailboxes[i].Mailbox.Id == "outlook" {
			outlook = &snap.Mailboxes[i]
		}
	}
	if outlook == nil || outlook.PausedAt == nil || outlook.Total != 0 {
		t.Fatalf("a paused mailbox with nothing waiting: %+v", snap.Mailboxes)
	}
	a.do(http.MethodPost, "/v1/queues/outlook/retry", "", http.StatusConflict, nil)
	var resumed QueueState
	a.do(http.MethodPost, "/v1/queues/outlook/resume", "", http.StatusOK, &resumed)
	if resumed.PausedAt != nil || resumed.Mailbox.Id != "outlook" {
		t.Errorf("resumed %+v", resumed)
	}

	var retried QueueRetry
	a.do(http.MethodPost, "/v1/queues/gmail/retry", "", http.StatusOK, &retried)
	if retried.Retried != 2 || retried.Mailbox.Label == "" {
		t.Fatalf("retried %+v, want the two deferred gmail messages", retried)
	}
	var due int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue WHERE mailbox = 'gmail' AND next_attempt_at <= $1`, time.Now().Add(time.Second)).Scan(&due); err != nil || due != 3 {
		t.Errorf("%d gmail rows due, want 3", due)
	}
	a.do(http.MethodPost, "/v1/queues/nobody/pause", "", http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/queues/nobody/retry", "", http.StatusNotFound, nil)
}
