package retention_test

import (
	"bytes"
	"encoding/base64"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/partitions"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/retention"
	"github.com/afluem/afluem/internal/secrets"
)

func message(to string) []byte {
	return []byte("From: News <news@example.com>\r\nTo: " + to + "\r\nSubject: Hi\r\nMessage-ID: <" + to + ">\r\n\r\nHello.\r\n")
}

func TestOnceDeletesWhatIsPastItsRetention(t *testing.T) {
	pool := connectiontest.Database(t)
	ctx := t.Context()
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	d, err := domains.Add(ctx, pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.Add(-40 * 24 * time.Hour)
	if err := partitions.Ensure(ctx, pool, old, partitions.All...); err != nil {
		t.Fatal(err)
	}
	enqueue := func(at time.Time, to string) string {
		e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: func() time.Time { return at }}
		q, err := e.Enqueue(ctx, queue.Message{Raw: message(to), To: []string{to}})
		if err != nil {
			t.Fatal(err)
		}
		return q[0].MessageID
	}
	gone := enqueue(old, "ana@example.org")
	evidence := enqueue(old, "bia@example.org")
	kept := enqueue(now, "tiago.ferraz@example.org")
	if _, err := pool.Exec(ctx, `INSERT INTO delivery_rollups_hourly (hour, mailbox, sending_domain, source_type, source_id, ip_pool, sent)
		VALUES ($1, 'gmail', 'example.com', '', '', '', 9), ($2, 'gmail', 'example.com', '', '', '', 9)`, now.Add(-400*24*time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO engagement_rollups (hour, sending_domain, source_type, source_id, opens) VALUES ($1, 'example.com', '', '', 1), ($2, 'example.com', '', '', 1)`,
		now.Add(-400*24*time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM mta_queue`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{gone, kept} {
		if _, err := pool.Exec(ctx, `INSERT INTO mta_sessions (message_id, started_at, mx, ip, reply_text, duration_ms, transcript)
			VALUES ($1, now(), 'mx.example.org:25', '192.0.2.1', '250 ok', 10, '[]')`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO suppression_records (tenant, recipient, topic, reason, occurred_at, created_at, updated_at, version, message_id)
		VALUES ('', 'bia@example.org', '', 'hard_bounce', $1, $1, $1, 1, $2)`, old, evidence); err != nil {
		t.Fatal(err)
	}
	var report string
	if err := pool.QueryRow(ctx, `INSERT INTO dmarc_reports (domain_id, org_name, org_email, report_id, begin_at, end_at, policy, received_at)
		VALUES ($1, 'example.net', 'dmarc@example.net', 'r1', $2, $2, 'none', $2) RETURNING id`, d.ID, now.Add(-500*24*time.Hour)).Scan(&report); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO dmarc_records (report_id, source_ip, count, disposition, dkim, spf, header_from, envelope_from)
		VALUES ($1, '192.0.2.1', 3, 'none', 'pass', 'pass', 'example.com', 'example.com')`, report); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ip_pools (name) VALUES ('retention') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ips (pool_id, public_address, network_interface_id, state)
		SELECT id, '198.51.100.7', 'eni-0123456789abcdef0', 'active' FROM ip_pools WHERE name = 'retention'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ip_sends (ip_id, hour, shard, sent) SELECT id, h, 0, 1 FROM ips, unnest($1::timestamptz[]) h`,
		[]time.Time{now.Add(-10 * 24 * time.Hour).Truncate(time.Hour), now.Truncate(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO source_hours (source_type, source_id, hour, sent) SELECT 'api_key', 'k1', h, 1 FROM unnest($1::timestamptz[]) h`,
		[]time.Time{now.Add(-3 * time.Hour).Truncate(time.Hour), now.Truncate(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	r := &retention.Retention{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Messages: 30 * 24 * time.Hour,
		Reports: 396 * 24 * time.Hour, RequestLogs: 21 * 24 * time.Hour, Batch: 1, Now: func() time.Time { return now }}
	if _, err := r.Once(ctx); err != nil {
		t.Fatal(err)
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM messages WHERE id = ANY($1::uuid[])`, []string{gone, evidence}); n != 0 {
		t.Errorf("%d messages past the retention stayed, the suppression's evidence among them", n)
	}
	if n := count(`SELECT count(*) FROM messages WHERE id = $1`, kept); n != 1 {
		t.Error("the recent message was deleted")
	}
	if n := count(`SELECT count(*) FROM suppression_records WHERE message_id = $1`, evidence); n != 1 {
		t.Error("the suppression lost its record when its message's day was dropped")
	}
	if n := count(`SELECT count(*) FROM pg_class WHERE relname = $1`, "messages_"+old.UTC().Format("20060102")); n != 0 {
		t.Error("the partition of the old messages' day stayed")
	}
	if n := count(`SELECT count(*) FROM delivery_rollups_hourly`) + count(`SELECT count(*) FROM engagement_rollups`); n != 2 {
		t.Errorf("%d hourly counters, want the recent ones only", n)
	}
	if n := count(`SELECT count(*) FROM pg_class WHERE relname = $1`, "messages_"+now.UTC().Add(partitions.Ahead*partitions.Day).Format("20060102")); n != 1 {
		t.Error("retention did not create the days ahead")
	}
	if n := count(`SELECT count(*) FROM mta_sessions`); n != 1 {
		t.Errorf("%d sessions, want the recent message's only", n)
	}
	if n := count(`SELECT count(*) FROM delivery_events WHERE occurred_at < $1`, now.Add(-30*24*time.Hour)); n != 0 {
		t.Errorf("%d old delivery events stayed", n)
	}
	if n := count(`SELECT count(*) FROM delivery_events`); n == 0 {
		t.Error("the recent delivery events were deleted")
	}
	if n := count(`SELECT count(*) FROM dmarc_reports`) + count(`SELECT count(*) FROM dmarc_records`); n != 0 {
		t.Errorf("%d DMARC rows past AFLUEM_REPORTS_RETENTION stayed", n)
	}
	if n := count(`SELECT count(*) FROM ip_sends`); n != 1 {
		t.Errorf("%d hourly send counts, want today's only", n)
	}
	if n := count(`SELECT count(*) FROM source_hours`); n != 1 {
		t.Errorf("%d hourly source counts, want the current hour's only", n)
	}
	if n := count(`SELECT count(*) FROM mta_bodies WHERE created_at > now() - interval '1 hour'`); n != 3 {
		t.Errorf("%d bodies younger than the grace, want 3 kept", n)
	}
	r.Now = func() time.Time { return now.Add(2 * time.Hour) }
	if _, err := r.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM mta_bodies`); n != 0 {
		t.Errorf("%d bodies no queue row names stayed past the grace", n)
	}
}

func TestOnceDeletesExpiredCredentialsAndOldReportStates(t *testing.T) {
	pool := connectiontest.Database(t)
	ctx := t.Context()
	now := time.Now()
	setup := []string{
		`INSERT INTO users (email, name, role, created_at) VALUES ('ana@example.com', 'Ana', 'admin', now())`,
		`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at)
			SELECT k, id, now(), l, e FROM users, (VALUES ('\x01'::bytea, now(), now() - interval '1 second'), ('\x02'::bytea, now() - interval '8 days', now() + interval '1 day'), ('\x03'::bytea, now(), now() + interval '1 day')) v(k, l, e)`,
		`INSERT INTO signup_codes (email, name, password_hash, code_hash, sent_at, expires_at)
			VALUES ('old@example.com', 'Old', 'x', '\x01', now(), now() - interval '1 second'), ('new@example.com', 'New', 'x', '\x02', now(), now() + interval '1 hour')`,
		`INSERT INTO oauth_clients (id, name, redirect_uris, created_at)
			VALUES ('cli_used', 'Used', ARRAY['https://a.example/cb'], now() - interval '2 days'), ('cli_stale', 'Stale', ARRAY['https://a.example/cb'], now() - interval '2 days')`,
		`INSERT INTO oauth_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, scope, expires_at)
			SELECT k, 'cli_used', id, 'https://a.example/cb', 'c', 'mcp', e FROM users, (VALUES ('\x01'::bytea, now() - interval '1 second'), ('\x02'::bytea, now() + interval '1 minute')) v(k, e)`,
		`INSERT INTO oauth_grants (client_id, user_id, scope, created_at) SELECT 'cli_used', id, 'mcp', now() FROM users`,
		`INSERT INTO oauth_tokens (token_hash, grant_id, kind, expires_at)
			SELECT k, id, 'refresh', e FROM oauth_grants, (VALUES ('\x01'::bytea, now() - interval '1 second'), ('\x02'::bytea, now() + interval '1 day')) v(k, e)`,
		`INSERT INTO tlsrpt_reports (day, domain, status, claimed_at)
			VALUES (current_date - 31, 'old.example', 'sent', now()), (current_date - 1, 'new.example', 'sent', now())`,
	}
	for _, q := range setup {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	r := &retention.Retention{Pool: pool, Batch: 1, Now: func() time.Time { return now }}
	if _, err := r.Once(ctx); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		`SELECT string_agg(encode(token_hash, 'hex'), ',') FROM sessions`:     "03",
		`SELECT string_agg(email, ',') FROM signup_codes`:                     "new@example.com",
		`SELECT string_agg(encode(code_hash, 'hex'), ',') FROM oauth_codes`:   "02",
		`SELECT string_agg(encode(token_hash, 'hex'), ',') FROM oauth_tokens`: "02",
		`SELECT string_agg(id, ',') FROM oauth_clients`:                       "cli_used",
		`SELECT string_agg(domain, ',') FROM tlsrpt_reports`:                  "new.example",
	} {
		var got string
		if err := pool.QueryRow(ctx, query).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q, want %q (%v)", query, got, want, err)
		}
	}
}
