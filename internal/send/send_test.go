package send

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/afluem/suppression"

	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func startDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:18.7-trixie@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328", postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, pg)
	if err != nil {
		t.Fatal(err)
	}
	url, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := database.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	return pool
}

func sendConnection(t *testing.T, pool *pgxpool.Pool, provider string) store.ProviderConnection {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(), `INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url, mode, ses_configuration_set, bounce_domain, send_rate)
		VALUES ($1, '123456789012', 'us-east-1', 'afluem-ext-example', 'https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events', 'send', 'afluem-events', 'bounce.example.com', 1000)
		RETURNING id`, provider).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	c, err := store.New(pool).LockSendConnection(t.Context(), uuidOf(t, id))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newsletter(conn string) Send {
	return Send{
		Key:          "newsletter:nl_1:v3",
		ConnectionID: conn,
		Version:      3,
		Subject:      "Hello {first_name}",
		HTML:         "<p>Hi {first_name}</p>",
		Text:         "Hi {first_name}",
		From:         "Example News <news@example.com>",
		Topic:        "product-updates",
	}
}

func enqueueTx(t *testing.T, pool *pgxpool.Pool, s Send, rs []Recipient) Result {
	t.Helper()
	var res Result
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		var err error
		res, err = Enqueue(t.Context(), tx, s, rs)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDueAt(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		s    Send
		tz   string
		want time.Time
	}{
		{"now", Send{}, "", now},
		{"scheduled", Send{ScheduledAt: at}, "America/Sao_Paulo", at},
		{"local", Send{ScheduledAt: at, LocalTime: true}, "America/Sao_Paulo", time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)},
		{"local east", Send{ScheduledAt: at, LocalTime: true}, "Asia/Tokyo", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)},
		{"local without zone", Send{ScheduledAt: at, LocalTime: true}, "", at},
		{"local unknown zone", Send{ScheduledAt: at, LocalTime: true}, "Mars/Olympus", at},
		{"passed", Send{ScheduledAt: now.Add(-time.Hour)}, "", now},
		{"local passed", Send{ScheduledAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), LocalTime: true}, "Europe/Lisbon", now},
	} {
		if got := DueAt(tc.s, tc.tz, now); !got.Equal(tc.want) {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestPlanSendsNewContactsInSteps(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s := Send{Steps: Steps{Size: 2, Interval: time.Hour}}
	rows, addrs, err := plan(s, []Recipient{
		{Address: "Old@Example.net"},
		{Address: "n1@example.net", New: true},
		{Address: "old@example.net"},
		{Address: "n2@example.net", New: true},
		{Address: "n3@example.net", New: true},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(addrs, ",") != "old@example.net,n1@example.net,n2@example.net,n3@example.net" {
		t.Fatalf("addresses %v", addrs)
	}
	want := []time.Time{now, now, now, now.Add(time.Hour)}
	for i, r := range rows {
		if !r.NextAttemptAt.Equal(want[i]) {
			t.Errorf("%s due %s, want %s", r.Recipient, r.NextAttemptAt, want[i])
		}
	}
	if _, _, err := plan(s, []Recipient{{Address: "Ana <ana@example.net>"}}, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("accepted an address with a name: %v", err)
	}
	if _, _, err := plan(s, []Recipient{{Address: "ana@example.net", UnsubscribeURL: "http://x"}}, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("accepted an http unsubscribe URL: %v", err)
	}
}

func TestEnqueueDropsSuppressedAndIsIdempotent(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "ses")
	list := suppressions.New(pool)
	for _, r := range []suppression.Record{
		{Recipient: "bounced@example.net", Topic: suppression.AllMail, Reason: suppression.ReasonHardBounce, Source: "dsn:5.1.1"},
		{Recipient: "lifted@example.net", Topic: suppression.AllMail, Reason: suppression.ReasonManual},
		{Recipient: "marketing@example.net", Topic: suppression.AllMarketing, Reason: suppression.ReasonComplaint},
		{Recipient: "left@example.net", Topic: "product-updates", Reason: suppression.ReasonUnsubscribe},
		{Recipient: "other@example.net", Topic: "events", Reason: suppression.ReasonUnsubscribe},
	} {
		r.Tenant = suppressions.Tenant
		if _, err := list.Suppress(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := list.Revoke(t.Context(), suppression.Key{Tenant: suppressions.Tenant, Recipient: "lifted@example.net", Topic: suppression.AllMail, Reason: suppression.ReasonManual}); err != nil {
		t.Fatal(err)
	}
	s := newsletter(conn.ID.String())
	rs := []Recipient{
		{Address: "alice@example.net", Fields: map[string]string{"first_name": "Alice"}, UnsubscribeURL: "https://afluem.example.com/u/a"},
		{Address: "Bounced@example.net"},
		{Address: "lifted@example.net"},
		{Address: "marketing@example.net"},
		{Address: "left@example.net"},
		{Address: "other@example.net"},
	}
	res := enqueueTx(t, pool, s, rs)
	if res.Queued != 3 || res.Suppressed != 3 || res.Duplicates != 0 || res.SendID == "" {
		t.Fatalf("first enqueue %+v", res)
	}
	again := enqueueTx(t, pool, s, append(rs, Recipient{Address: "carol@example.net"}))
	if again.SendID != res.SendID || again.Queued != 1 || again.Suppressed != 3 || again.Duplicates != 3 {
		t.Fatalf("second enqueue %+v", again)
	}
	if n := count(t, pool, `SELECT count(*) FROM outbox WHERE send_id = $1 AND state = 'queued'`, uuidOf(t, res.SendID)); n != 4 {
		t.Errorf("%d outbox rows, want 4", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM outbox WHERE recipient IN ('bounced@example.net', 'marketing@example.net', 'left@example.net')`); n != 0 {
		t.Error("a suppressed address reached the outbox")
	}
	if n := count(t, pool, `SELECT count(*) FROM sends`); n != 1 {
		t.Errorf("%d sends, want 1", n)
	}

	other := s
	other.Version = 4
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := Enqueue(t.Context(), tx, other, rs)
		return err
	})
	if !errors.Is(err, ErrKeyReused) {
		t.Errorf("reused key: %v", err)
	}
	bad := s
	bad.Text = ""
	err = pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := Enqueue(t.Context(), tx, bad, rs)
		return err
	})
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("send without text: %v", err)
	}
}

// fakeTransport answers by the recipient's local part: temp is deferred,
// nobody is refused, anything else is accepted.
type fakeTransport struct {
	mu   sync.Mutex
	sent []delivery.Message
}

func (f *fakeTransport) Name() string { return "fake" }

func (f *fakeTransport) Send(_ context.Context, m delivery.Message) (delivery.Reply, error) {
	f.mu.Lock()
	f.sent = append(f.sent, m)
	f.mu.Unlock()
	switch {
	case strings.HasPrefix(m.To[0], "temp@"):
		r := delivery.Reply{Code: 451, Enhanced: "4.3.0", Text: "Try again later"}
		return r, &delivery.SendError{Reply: r, Temporary: true, Err: errors.New("451")}
	case strings.HasPrefix(m.To[0], "nobody@"):
		r := delivery.Reply{Code: 550, Enhanced: "5.1.1", Text: "User unknown"}
		return r, &delivery.SendError{Reply: r, Err: errors.New("550")}
	}
	return delivery.Reply{Code: 250, Text: "Ok", ProviderMessageID: "pm-" + m.ID}, nil
}

func (f *fakeTransport) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func testConfig() Config {
	return Config{
		BatchSize: 50, PollInterval: 10 * time.Millisecond, Concurrency: 4, Rate: 1000, DomainRate: 1000,
		RetryBase: time.Minute, RetryMax: time.Hour, GiveUpAfter: 72 * time.Hour, SendingTimeout: 10 * time.Minute,
		PauseWindow: 24 * time.Hour, PauseMinSent: 10, PauseBounceRate: 0.05, PauseComplaintRate: 0.001,
	}
}

func newTestDispatcher(t *testing.T, pool *pgxpool.Pool, cfg Config, tr delivery.Transport) (*Dispatcher, *Metrics) {
	t.Helper()
	m, err := NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	d := NewDispatcher(pool, cfg, func(context.Context, store.ProviderConnection) (delivery.Transport, error) { return tr, nil }, &Builder{}, m, quiet)
	d.Jitter = func() float64 { return 0 }
	return d, m
}

func TestDispatchRecordsEachOutcome(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "ses")
	enqueueTx(t, pool, newsletter(conn.ID.String()), []Recipient{
		{Address: "alice@example.net", Fields: map[string]string{"first_name": "Alice"}},
		{Address: "temp@example.net"},
		{Address: "nobody@example.net"},
	})
	tr := &fakeTransport{}
	d, m := newTestDispatcher(t, pool, testConfig(), tr)
	start := time.Now()
	n, err := d.Dispatch(t.Context(), conn)
	if err != nil || n != 3 {
		t.Fatalf("dispatched %d, %v", n, err)
	}

	var state, pm string
	var outboxID string
	if err := pool.QueryRow(t.Context(), `SELECT id::text, state, provider_message_id FROM outbox WHERE recipient = 'alice@example.net'`).Scan(&outboxID, &state, &pm); err != nil {
		t.Fatal(err)
	}
	if state != StateAccepted || pm != "pm-"+outboxID {
		t.Errorf("alice: %s %s", state, pm)
	}
	var external bool
	var msgState, linked string
	if err := pool.QueryRow(t.Context(), `SELECT external, state, outbox_id::text FROM messages WHERE provider_message_id = $1 AND recipient = 'alice@example.net'`, pm).Scan(&external, &msgState, &linked); err != nil {
		t.Fatal(err)
	}
	if external || msgState != "accepted" || linked != outboxID {
		t.Errorf("message external=%v state=%s outbox=%s", external, msgState, linked)
	}
	var from, subject, mid, headers string
	if err := pool.QueryRow(t.Context(), `SELECT from_address, subject, header_message_id, headers::text FROM messages WHERE provider_message_id = $1`, pm).
		Scan(&from, &subject, &mid, &headers); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(from, "@") || !strings.HasPrefix(subject, "Hello") || strings.Contains(subject, "=?") ||
		mid != "<"+outboxID+"@example.com>" || !strings.Contains(headers, `"Feedback-ID"`) {
		t.Errorf("sent mail from=%q subject=%q message-id=%q headers=%s", from, subject, mid, headers)
	}
	if n := count(t, pool, `SELECT COALESCE(sum(sent), 0) FROM delivery_rollups`); n != 0 {
		t.Errorf("an SES send counted %d sent in the rollups; its Send event counts it", n)
	}

	var attempts int
	var next time.Time
	var code int
	if err := pool.QueryRow(t.Context(), `SELECT state, attempts, next_attempt_at, last_reply_code FROM outbox WHERE recipient = 'temp@example.net'`).Scan(&state, &attempts, &next, &code); err != nil {
		t.Fatal(err)
	}
	if state != StateRetry || attempts != 1 || code != 451 || next.Before(start.Add(29*time.Second)) || next.After(time.Now().Add(time.Minute)) {
		t.Errorf("temp: %s attempts %d next %s code %d", state, attempts, next, code)
	}
	var lastErr string
	if err := pool.QueryRow(t.Context(), `SELECT state, last_reply_code, last_error FROM outbox WHERE recipient = 'nobody@example.net'`).Scan(&state, &code, &lastErr); err != nil {
		t.Fatal(err)
	}
	if state != StateFailed || code != 550 {
		t.Errorf("nobody: %s %d %s", state, code, lastErr)
	}
	if testutil.ToFloat64(m.Accepted.WithLabelValues("ses")) != 1 || testutil.ToFloat64(m.Retried.WithLabelValues("ses")) != 1 || testutil.ToFloat64(m.Failed.WithLabelValues("ses")) != 1 {
		t.Error("counters do not show one accepted, one retried, one failed")
	}

	tr.mu.Lock()
	var alice delivery.Message
	for _, s := range tr.sent {
		if s.To[0] == "alice@example.net" {
			alice = s
		}
	}
	tr.mu.Unlock()
	if alice.From != "b+"+outboxID+"@bounce.example.com" || !strings.Contains(string(alice.Raw), "Subject: Hello Alice\r\n") {
		t.Errorf("built message from %s:\n%s", alice.From, alice.Raw)
	}

	metrics, err := ingest.NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if err := ingest.New(pool, metrics).Store(t.Context(), delivery.Event{
		Key: "k1", Source: "ses", ConnectionID: conn.ID.String(), At: time.Now(), ProviderMessageID: pm,
		Recipient: "alice@example.net", Type: delivery.TypeDelivered,
	}); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT external, state FROM messages WHERE provider_message_id = $1`, pm).Scan(&external, &msgState); err != nil {
		t.Fatal(err)
	}
	if external || msgState != "delivered" {
		t.Errorf("after the SES event: external=%v state=%s", external, msgState)
	}

	if n, err := d.Dispatch(t.Context(), conn); err != nil || n != 0 {
		t.Errorf("dispatched %d rows that are not due, %v", n, err)
	}
}

func TestDispatchGivesUp(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "ses")
	enqueueTx(t, pool, newsletter(conn.ID.String()), []Recipient{{Address: "temp@example.net"}})
	if _, err := pool.Exec(t.Context(), `UPDATE outbox SET created_at = now() - interval '73 hours'`); err != nil {
		t.Fatal(err)
	}
	d, m := newTestDispatcher(t, pool, testConfig(), &fakeTransport{})
	if _, err := d.Dispatch(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	var state, lastErr string
	if err := pool.QueryRow(t.Context(), `SELECT state, last_error FROM outbox`).Scan(&state, &lastErr); err != nil {
		t.Fatal(err)
	}
	if state != StateFailed || !strings.HasPrefix(lastErr, "gave up after 72h0m0s") || testutil.ToFloat64(m.Failed.WithLabelValues("ses")) != 1 {
		t.Errorf("%s: %s", state, lastErr)
	}
}

func TestReapReturnsStuckRows(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "ses")
	enqueueTx(t, pool, newsletter(conn.ID.String()), []Recipient{{Address: "a@example.net"}, {Address: "b@example.net"}})
	if _, err := pool.Exec(t.Context(), `UPDATE outbox SET state = 'sending', attempts = 1, claimed_at = now() - interval '11 minutes' WHERE recipient = 'a@example.net'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE outbox SET state = 'sending', attempts = 1, claimed_at = now() WHERE recipient = 'b@example.net'`); err != nil {
		t.Fatal(err)
	}
	d, _ := newTestDispatcher(t, pool, testConfig(), &fakeTransport{})
	d.Now = func() time.Time { return time.Now().Add(time.Hour) }
	n, err := d.Reap(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("reaped %d, %v", n, err)
	}
	if got := count(t, pool, `SELECT count(*) FROM outbox WHERE state = 'retry' AND recipient = 'a@example.net' AND claimed_at IS NULL`); got != 1 {
		t.Error("the stuck row is not back in retry")
	}
	if got := count(t, pool, `SELECT count(*) FROM outbox WHERE state = 'sending' AND recipient = 'b@example.net'`); got != 1 {
		t.Error("a row still within the timeout was reaped")
	}
}

func TestCheckPausesStopsAConnection(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "ses")
	healthy := sendConnection(t, pool, "ses")
	for _, c := range []string{conn.ID.String(), healthy.ID.String()} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at)
			SELECT $1, 'pm-' || g, 'r' || g || '@example.net', 'accepted', false, now(), now() FROM generate_series(1, 20) g`, c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO delivery_events (connection_id, key, source, type, provider_message_id, recipient, occurred_at)
		SELECT $1, 'b' || g, 'ses', 'bounced', 'pm-' || g, 'r' || g || '@example.net', now() FROM generate_series(1, 2) g`, conn.ID); err != nil {
		t.Fatal(err)
	}
	enqueueTx(t, pool, newsletter(conn.ID.String()), []Recipient{{Address: "a@example.net"}})

	tr := &fakeTransport{}
	d, m := newTestDispatcher(t, pool, testConfig(), tr)
	if err := d.CheckPauses(t.Context()); err != nil {
		t.Fatal(err)
	}
	var reason string
	if err := pool.QueryRow(t.Context(), `SELECT send_paused_reason FROM provider_connections WHERE id = $1 AND send_paused_at IS NOT NULL`, conn.ID).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if reason != "bounce rate 10% over the limit 5% in 24h0m0s (2 of 20)" {
		t.Errorf("reason %q", reason)
	}
	if got := count(t, pool, `SELECT count(*) FROM provider_connections WHERE id = $1 AND send_paused_at IS NULL`, healthy.ID); got != 1 {
		t.Error("the healthy connection was paused")
	}
	if testutil.ToFloat64(m.Paused.WithLabelValues("ses")) != 1 {
		t.Error("paused counter")
	}
	if err := d.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if tr.count() != 0 {
		t.Error("a paused connection sent mail")
	}
}

func TestDispatchersShareTheOutbox(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "ses")
	var rs []Recipient
	for i := range 60 {
		rs = append(rs, Recipient{Address: "r" + string(rune('a'+i%26)) + strings.Repeat("x", i/26) + "@example.net"})
	}
	enqueueTx(t, pool, newsletter(conn.ID.String()), rs)
	tr := &fakeTransport{}
	cfg := testConfig()
	cfg.BatchSize = 7
	var wg sync.WaitGroup
	for range 3 {
		d, _ := newTestDispatcher(t, pool, cfg, tr)
		wg.Go(func() {
			if err := d.Tick(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if tr.count() != 60 {
		t.Errorf("sent %d messages, want each of 60 once", tr.count())
	}
	seen := map[string]bool{}
	for _, m := range tr.sent {
		if seen[m.ID] {
			t.Errorf("%s sent twice", m.ID)
		}
		seen[m.ID] = true
	}
	if got := count(t, pool, `SELECT count(*) FROM outbox WHERE state = 'accepted'`); got != 60 {
		t.Errorf("%d accepted rows", got)
	}
}

func TestDispatchSpendsTheConnectionsTokens(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "ses")
	if _, err := pool.Exec(t.Context(), `UPDATE provider_connections SET send_rate = 3 WHERE id = $1`, conn.ID); err != nil {
		t.Fatal(err)
	}
	var rs []Recipient
	for _, a := range []string{"a", "b", "c", "d", "e", "f"} {
		rs = append(rs, Recipient{Address: a + "@example.net"})
	}
	enqueueTx(t, pool, newsletter(conn.ID.String()), rs)
	d, _ := newTestDispatcher(t, pool, testConfig(), &fakeTransport{})
	now := time.Now()
	d.Now = func() time.Time { return now }
	if n, err := d.Dispatch(t.Context(), conn); err != nil || n != 3 {
		t.Fatalf("first claim %d, %v; want a burst of 3", n, err)
	}
	if n, err := d.Dispatch(t.Context(), conn); err != nil || n != 0 {
		t.Fatalf("second claim at the same instant %d, %v; want 0", n, err)
	}
	now = now.Add(time.Second)
	if n, err := d.Dispatch(t.Context(), conn); err != nil || n != 3 {
		t.Fatalf("claim a second later %d, %v; want 3", n, err)
	}
}

func TestDomainLimitDefersRows(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "ses")
	enqueueTx(t, pool, newsletter(conn.ID.String()), []Recipient{{Address: "a@example.net"}, {Address: "b@example.net"}, {Address: "c@example.org"}})
	cfg := testConfig()
	cfg.DomainRate = 1
	cfg.Concurrency = 1
	tr := &fakeTransport{}
	d, _ := newTestDispatcher(t, pool, cfg, tr)
	if _, err := d.Dispatch(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	if tr.count() != 2 {
		t.Errorf("sent %d, want one per domain", tr.count())
	}
	if got := count(t, pool, `SELECT count(*) FROM outbox WHERE state = 'queued' AND attempts = 0 AND next_attempt_at > now()`); got != 1 {
		t.Error("the second message to example.net is not deferred without an attempt")
	}
}

func TestBackoffRatePauseReason(t *testing.T) {
	d := &Dispatcher{cfg: testConfig(), Jitter: func() float64 { return 0 }}
	for attempts, want := range map[int]time.Duration{1: 30 * time.Second, 2: time.Minute, 3: 2 * time.Minute, 8: 30 * time.Minute, 60: 30 * time.Minute} {
		if got := d.Backoff(attempts); got != want {
			t.Errorf("Backoff(%d) = %s, want %s", attempts, got, want)
		}
	}
	d.Jitter = func() float64 { return 0.999999 }
	if got := d.Backoff(1); got < 59*time.Second || got > time.Minute {
		t.Errorf("Backoff(1) with full jitter = %s", got)
	}

	f := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		c    store.ProviderConnection
		want float64
	}{
		{store.ProviderConnection{}, 10},
		{store.ProviderConnection{MaxSendRate: f(14)}, 10},
		{store.ProviderConnection{MaxSendRate: f(1)}, 0.8},
		{store.ProviderConnection{SendRate: f(50), MaxSendRate: f(14)}, 14},
		{store.ProviderConnection{SendRate: f(5)}, 5},
	} {
		if got := Rate(tc.c, 10); got != tc.want {
			t.Errorf("Rate(%+v) = %v, want %v", tc.c, got, tc.want)
		}
	}

	cfg := testConfig()
	if r := PauseReason(9, 9, 9, cfg); r != "" {
		t.Errorf("paused below the minimum volume: %s", r)
	}
	if r := PauseReason(100, 5, 0, cfg); r != "" {
		t.Errorf("paused at the limit: %s", r)
	}
	if r := PauseReason(1000, 0, 2, cfg); r != "complaint rate 0.2% over the limit 0.1% in 24h0m0s (2 of 1000)" {
		t.Errorf("complaint reason %q", r)
	}
}

func uuidOf(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestDispatchCountsRelaySendsInTheRollups(t *testing.T) {
	pool := startDatabase(t)
	conn := sendConnection(t, pool, "smtp")
	enqueueTx(t, pool, newsletter(conn.ID.String()), []Recipient{{Address: "alice@gmail.com"}, {Address: "bob@corp.example.org"}})
	d, _ := newTestDispatcher(t, pool, testConfig(), &fakeTransport{})
	if _, err := d.Dispatch(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT COALESCE(sum(sent), 0) FROM delivery_rollups WHERE mailbox = 'gmail' AND sending_domain = 'example.com'`); n != 1 {
		t.Errorf("gmail sent %d, want 1", n)
	}
	if n := count(t, pool, `SELECT COALESCE(sum(sent), 0) FROM delivery_rollups`); n != 2 {
		t.Errorf("sent %d, want 2", n)
	}
}
