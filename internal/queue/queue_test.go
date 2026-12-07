package queue_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/afluem/bounce"
	"github.com/afluem/carrier"
	"github.com/afluem/carrier/queuetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/partitions"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

func newQueue(pool *pgxpool.Pool, now func() time.Time) *testQueue {
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	return &testQueue{Node: &queue.Node{
		Pool: pool, ID: testNode, Secrets: box, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Lease: time.Minute,
		RetryBase: time.Minute, RetryMax: time.Hour, GiveUpAfter: 3 * time.Hour, TLSReports: true,
		Jitter: func() float64 { return 0.999 }, Now: now,
	}}
}

// unsigned is the queue without the DKIM signature Claim adds to each
// message, so the conformance suite compares the message it queued.
type unsigned struct{ *testQueue }

func (u unsigned) Claim(ctx context.Context, n int) ([]carrier.Item, error) {
	items, err := u.testQueue.Claim(ctx, n)
	for i, it := range items {
		if raw := it.Message.Raw; bytes.HasPrefix(raw, []byte("DKIM-Signature:")) {
			end := 0
			for {
				line := bytes.Index(raw[end:], []byte("\r\n"))
				end += line + 2
				if end >= len(raw) || (raw[end] != ' ' && raw[end] != '\t') {
					break
				}
			}
			items[i].Message.Raw = raw[end:]
		}
	}
	return items, err
}

func TestQueueConformance(t *testing.T) {
	pool := connectiontest.Database(t)
	defaultPool, err := store.New(pool).GetDefaultIPPool(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	sendingIP(t, pool, "127.0.0.1")
	queuetest.Run(t, func(t *testing.T) queuetest.Harness {
		if _, err := pool.Exec(t.Context(), `TRUNCATE mta_queue`); err != nil {
			t.Fatal(err)
		}
		q := newQueue(pool, time.Now)
		q.Settings.PerDomain, q.Settings.PerMailbox = 1000, 1000
		add := func(ctx context.Context, it carrier.Item) (string, error) {
			id := pgtype.UUID{Bytes: partitions.NewUUIDv7(time.Now()), Valid: true}
			body := pgtype.UUID{Bytes: id.Bytes, Valid: true}
			err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
				if err := store.New(tx).InsertMTABody(ctx, store.InsertMTABodyParams{ID: body, Raw: it.Message.Raw}); err != nil {
					return err
				}
				_, err := store.New(tx).InsertMTAQueue(ctx, store.InsertMTAQueueParams{
					ID: id, Recipient: it.Message.To[0], RecipientDomain: it.Domain, Mailbox: "other", Destination: it.Domain, MailFrom: it.Message.From,
					SendingDomain: "example.com", PoolID: defaultPool.ID, BodyID: body,
				})
				return err
			})
			return id.String(), err
		}
		expire := func(ctx context.Context, id string) error {
			_, err := pool.Exec(ctx, `UPDATE mta_queue SET next_attempt_at = now() - interval '1 second' WHERE id = $1 AND state = 'sending'`, id)
			return err
		}
		return queuetest.Harness{Queue: unsigned{q}, Add: add, Expire: expire}
	})
}

// queued queues one signed message to rcpt and claims it.
func queued(t *testing.T, now *time.Time, rcpt string) (*pgxpool.Pool, *testQueue, carrier.Item) {
	t.Helper()
	start := time.Now()
	pool := connectiontest.Database(t)
	*now = now.Add(time.Since(start))
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	sendingIP(t, pool, "127.0.0.1")
	clock := func() time.Time { return *now }
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: clock}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{rcpt}}); err != nil {
		t.Fatal(err)
	}
	q := newQueue(pool, clock)
	items, err := q.Claim(t.Context(), 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("Claim = %+v, %v", items, err)
	}
	return pool, q, items[0]
}

var sender = netip.MustParseAddr("203.0.113.10")

func session(host string, err *carrier.Error, lines ...carrier.Line) carrier.SessionLog {
	return carrier.SessionLog{Source: sender, Host: host, Remote: "127.0.0.1:2526", Started: time.Now(), Took: 40 * time.Millisecond, Lines: lines, Err: err}
}

func TestRecordDelivered(t *testing.T) {
	now := time.Now()
	pool, q, it := queued(t, &now, "ana@example.org")
	out := carrier.Outcome{
		Status: carrier.StatusDelivered, Source: carrier.Source{Addr: sender},
		Result:   carrier.Result{Reply: carrier.Reply{Code: 250, Enhanced: "2.0.0", Text: "queued as Q1", Remote: "127.0.0.1:2525", QueueID: "Q1"}},
		Sessions: []carrier.SessionLog{session("mxa.example.org", nil, carrier.Line{From: "S", Text: "250 2.1.5 ana@example.org ok", Took: time.Millisecond})},
	}
	if err := q.Record(t.Context(), it, out); err != nil {
		t.Fatal(err)
	}
	if state, code := messageState(t, pool, it.ID); state != "delivered" || code == nil || *code != 250 {
		t.Errorf("message %s %v, want delivered with 250", state, code)
	}
	var mx, ip, text, transcript string
	if err := pool.QueryRow(t.Context(), `SELECT mx, ip, reply_text, transcript::text FROM mta_sessions`).Scan(&mx, &ip, &text, &transcript); err != nil {
		t.Fatal(err)
	}
	if mx != "mxa.example.org:2526" || ip != "203.0.113.10" || text != "250 2.0.0 queued as Q1" || !strings.Contains(transcript, "<recipient>") || strings.Contains(transcript, "ana@example.org") {
		t.Errorf("session %s %s %q %s", mx, ip, text, transcript)
	}
	var rows, delivered int
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM mta_queue), (SELECT coalesce(sum(delivered), 0) FROM ip_rollups)`).Scan(&rows, &delivered); err != nil || rows != 0 || delivered != 1 {
		t.Errorf("rows %d, delivered count %d (%v); want the row gone and the address counted", rows, delivered, err)
	}
}

// TestAFailedSessionWriteLosesNothing fails the write of the sessions,
// the last of an attempt's transaction: the attempt is not stored at all,
// so its retry stores the event, the address's count and the sessions
// once each.
func TestAFailedSessionWriteLosesNothing(t *testing.T) {
	now := time.Now()
	pool, q, it := queued(t, &now, "ana@example.org")
	for _, sql := range []string{
		`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'sessions refused'; END $$`,
		`CREATE TRIGGER refuse BEFORE INSERT ON mta_sessions FOR EACH ROW EXECUTE FUNCTION refuse()`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	out := carrier.Outcome{
		Status: carrier.StatusDelivered, Source: carrier.Source{Addr: sender},
		Result:   carrier.Result{Reply: carrier.Reply{Code: 250, Enhanced: "2.0.0", Text: "queued as Q1", Remote: "127.0.0.1:2525", QueueID: "Q1"}},
		Sessions: []carrier.SessionLog{session("mxa.example.org", nil)},
	}
	stored := func() (rows, events, delivered, sessions int) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM mta_queue), (SELECT count(*) FROM delivery_events WHERE type = 'delivered'),
			(SELECT coalesce(sum(delivered), 0) FROM ip_rollups), (SELECT count(*) FROM mta_sessions)`).Scan(&rows, &events, &delivered, &sessions); err != nil {
			t.Fatal(err)
		}
		return rows, events, delivered, sessions
	}
	if err := q.Record(t.Context(), it, out); err == nil || !strings.Contains(err.Error(), "sessions refused") {
		t.Fatalf("Record with the sessions refused: %v", err)
	}
	if rows, events, delivered, sessions := stored(); rows != 1 || events != 0 || delivered != 0 || sessions != 0 {
		t.Fatalf("after the failure: %d rows, %d events, %d counted, %d sessions; want the row kept and nothing stored", rows, events, delivered, sessions)
	}
	if _, err := pool.Exec(t.Context(), `DROP TRIGGER refuse ON mta_sessions`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := q.Record(t.Context(), it, out); err != nil {
			t.Fatal(err)
		}
	}
	if rows, events, delivered, sessions := stored(); rows != 0 || events != 1 || delivered != 1 || sessions != 1 {
		t.Errorf("after the retries: %d rows, %d events, %d counted, %d sessions; want each stored once", rows, events, delivered, sessions)
	}
}

func TestRecordDeferredBacksOff(t *testing.T) {
	now := time.Now()
	pool, q, it := queued(t, &now, "full@example.org")
	fail := &carrier.Error{Stage: bounce.StageRCPT, Temporary: true, Reply: carrier.Reply{Code: 452, Enhanced: "4.2.2", Text: "mailbox full"},
		Result: bounce.Result{Failure: bounce.FailureTemporary, Category: bounce.CategoryMailboxFull}}
	out := carrier.Outcome{Status: carrier.StatusDeferred, Reason: carrier.ReasonRefused, Err: fail, Source: carrier.Source{Addr: sender}, Sessions: []carrier.SessionLog{session("mxa.example.org", fail)}}
	if err := q.Record(t.Context(), it, out); err != nil {
		t.Fatal(err)
	}
	var next time.Time
	var attempts int
	var last, category string
	if err := pool.QueryRow(t.Context(), `SELECT q.next_attempt_at, q.attempts, q.last_error, s.reply_category FROM mta_queue q, mta_sessions s`).Scan(&next, &attempts, &last, &category); err != nil {
		t.Fatal(err)
	}
	if want := now.Add(time.Minute); next.Sub(want).Abs() > 2*time.Second || attempts != 1 || last != "refused: 452 4.2.2 mailbox full" || category != string(bounce.CategoryMailboxFull) {
		t.Errorf("row next %v attempts %d last %q category %q; want a 1-minute backoff", next, attempts, last, category)
	}
}

func TestRecordWaitsForThePath(t *testing.T) {
	now := time.Now()
	pool, q, it := queued(t, &now, "ana@example.org")
	until := now.Add(10 * time.Minute)
	out := carrier.Outcome{Status: carrier.StatusDeferred, Reason: carrier.ReasonSignalPause, NotBefore: until, Err: &carrier.Error{Stage: bounce.StageConnect, Temporary: true, Err: carrier.ErrPaused}}
	if err := q.Record(t.Context(), it, out); err != nil {
		t.Fatal(err)
	}
	var next time.Time
	var attempts, events int
	if err := pool.QueryRow(t.Context(), `SELECT next_attempt_at, attempts, (SELECT count(*) FROM mta_sessions) FROM mta_queue`).Scan(&next, &attempts, &events); err != nil {
		t.Fatal(err)
	}
	if next.Sub(until).Abs() > 2*time.Second || attempts != 0 || events != 0 {
		t.Errorf("next %v attempts %d sessions %d; want the pause's end on the database's clock, the attempt uncounted, nothing recorded", next, attempts, events)
	}
	if state, _ := messageState(t, pool, it.ID); state != "accepted" {
		t.Errorf("message %s, want still accepted without an event", state)
	}
}

func TestRecordExpires(t *testing.T) {
	for name, err := range map[string]*carrier.Error{
		"deferred": {Stage: bounce.StageConnect, Temporary: true, Session: true, Err: errors.New("connection refused")},
		"paused":   {Stage: bounce.StageConnect, Temporary: true, Err: carrier.ErrPaused},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			pool, q, it := queued(t, &now, "full@example.org")
			now = now.Add(4 * time.Hour)
			if err := q.Record(t.Context(), it, carrier.Outcome{Status: carrier.StatusDeferred, Err: err}); err != nil {
				t.Fatal(err)
			}
			if state, _ := messageState(t, pool, it.ID); state != "bounced" {
				t.Errorf("message %s, want bounced as expired", state)
			}
		})
	}
}

func TestRecordCountsTLS(t *testing.T) {
	now := time.Now()
	pool, q, it := queued(t, &now, "ana@example.org")
	policy := &carrier.TLSPolicy{Type: carrier.PolicySTS, ID: "20261202", MX: []string{"mxa.example.org"}}
	ok := session("mxa.example.org", nil)
	ok.TLSResult, ok.Policy = carrier.TLSSuccess, policy
	bad := session("mxb.example.org", nil)
	bad.TLSResult, bad.Policy = carrier.TLSCertificateNotTrusted, policy
	reused := session("mxa.example.org", nil)
	reused.Reused = true
	out := carrier.Outcome{Status: carrier.StatusDelivered, Source: carrier.Source{Addr: sender}, Sessions: []carrier.SessionLog{bad, ok, reused},
		Result: carrier.Result{Reply: carrier.Reply{Code: 250, Text: "ok"}}}
	if err := q.Record(t.Context(), it, out); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(t.Context(), `SELECT policy_type, policy_id, result, sending_ip, mx_host, sessions FROM tlsrpt_results ORDER BY result`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var typ, id, result, ip, host string
		var n int
		if err := rows.Scan(&typ, &id, &result, &ip, &host, &n); err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.Join([]string{typ, id, result, ip, host}, "|")+"|"+string(rune('0'+n)))
	}
	var connects int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_sessions WHERE transcript::text LIKE '%connect 203.0.113.10 -> 127.0.0.1:2526%'`).Scan(&connects); err != nil || connects != 2 {
		t.Errorf("%d sessions show a connect line (%v), want 2: a reused session has none", connects, err)
	}
	want := []string{"sts|20261202||||1", "sts|20261202|certificate-not-trusted|203.0.113.10|mxb.example.org|1"}
	if strings.Join(got, ";") != strings.Join(want, ";") {
		t.Errorf("TLS results %q, want %q", got, want)
	}

	_, off, it := queued(t, &now, "ana@example.org")
	off.TLSReports = false
	if err := off.Record(t.Context(), it, out); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := off.Pool.QueryRow(t.Context(), `SELECT count(*) FROM tlsrpt_results`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d TLS results with TLSReports off (%v), want none", n, err)
	}
}

func TestClaimWithinTheInstanceRate(t *testing.T) {
	now := time.Now()
	pool, q, _ := queued(t, &now, "ana@example.org")
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: func() time.Time { return now }}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"a@example.org", "b@example.org", "c@example.org"}}); err != nil {
		t.Fatal(err)
	}
	q.Settings.Rate = 2
	if _, err := pool.Exec(t.Context(), `UPDATE mta_rate SET tokens = 0, updated_at = $1`, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	items, err := q.Claim(t.Context(), 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("Claim at 2/s = %d items (%v), want the burst of 2", len(items), err)
	}
	if items, err := q.Claim(t.Context(), 10); err != nil || len(items) != 0 {
		t.Errorf("second Claim at the same instant = %d items (%v), want none", len(items), err)
	}
}

func TestADomainSignalHoldsTheSendingDomain(t *testing.T) {
	now := time.Now()
	pool, q, it := queued(t, &now, "ana@example.org")
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: func() time.Time { return now }}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"bia@example.org", "caio@example.net"}}); err != nil {
		t.Fatal(err)
	}
	fail := &carrier.Error{Stage: bounce.StageRCPT, Temporary: true, Reply: carrier.Reply{Code: 421, Enhanced: "4.7.28", Text: "unusual rate from your DKIM domain"}}
	out := carrier.Outcome{Status: carrier.StatusDeferred, Reason: carrier.ReasonRefused, Err: fail, NotBefore: now.Add(10 * time.Minute),
		Signal: carrier.Signal{Class: carrier.ClassThrottle, Scope: carrier.ScopeDomain, Pause: 10 * time.Minute, Rule: "gmail-rate"}}
	if err := q.Record(t.Context(), it, out); err != nil {
		t.Fatal(err)
	}
	short := out
	short.Signal.Pause = time.Minute
	if err := q.Record(t.Context(), it, short); err != nil {
		t.Fatal(err)
	}
	var rule, reply string
	var until time.Time
	if err := pool.QueryRow(t.Context(), `SELECT rule, reply, until FROM mta_domain_holds WHERE sending_domain = 'example.com' AND provider = 'example.org'`).Scan(&rule, &reply, &until); err != nil {
		t.Fatalf("no hold on the sending domain: %v", err)
	}
	if rule != "gmail-rate" || reply != "421 4.7.28 unusual rate from your DKIM domain" || until.Sub(now.Add(10*time.Minute)).Abs() > 2*time.Second {
		t.Errorf("hold %q %q until %s, want the rule, the reply and the pause's end", rule, reply, until)
	}
	recipients := func() []string {
		items, err := q.Claim(t.Context(), 10)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, it := range items {
			got = append(got, it.Message.To[0])
			if err := q.Record(t.Context(), it, carrier.Outcome{Status: carrier.StatusDelivered, Reason: carrier.ReasonDelivered}); err != nil {
				t.Fatal(err)
			}
		}
		slices.Sort(got)
		return got
	}
	if _, err := domains.Add(t.Context(), pool, box, "example.net", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO mta_queue (id, recipient, recipient_domain, mailbox, destination, mail_from, sending_domain, pool_id, body_id, next_attempt_at, created_at)
		SELECT gen_random_uuid(), 'dan@example.org', recipient_domain, mailbox, destination, mail_from, 'example.net', pool_id, body_id, $1, created_at
		FROM mta_queue WHERE recipient = 'bia@example.org'`, now); err != nil {
		t.Fatal(err)
	}
	other, err := q.Claim(t.Context(), 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range other {
		got = append(got, it.Message.To[0])
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"caio@example.net", "dan@example.org"}) {
		t.Errorf("claimed %q during the hold, want the other provider and the other sending domain", got)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM mta_queue WHERE recipient IN ('caio@example.net', 'dan@example.org')`); err != nil {
		t.Fatal(err)
	}
	elapse(t, pool, 10*time.Minute+time.Second)
	if got := recipients(); !slices.Equal(got, []string{"ana@example.org", "bia@example.org"}) {
		t.Errorf("claimed %q after the hold, want the held domain again", got)
	}
}

func TestAnAddressSignalHoldsNoDomain(t *testing.T) {
	now := time.Now()
	pool, q, it := queued(t, &now, "ana@example.org")
	fail := &carrier.Error{Stage: bounce.StageRCPT, Temporary: true, Reply: carrier.Reply{Code: 421, Enhanced: "4.7.28", Text: "unusual rate from your IP"}}
	for _, sig := range []carrier.Signal{
		{Class: carrier.ClassThrottle, Scope: carrier.ScopeIP, Pause: 10 * time.Minute, Rule: "gmail-rate"},
		{Class: carrier.ClassAuthentication, Scope: carrier.ScopeDomain, Rule: "gmail-authentication"},
	} {
		if err := q.Record(t.Context(), it, carrier.Outcome{Status: carrier.StatusDeferred, Reason: carrier.ReasonRefused, Err: fail, Signal: sig}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_domain_holds`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d holds, want none for an address signal or one without a pause", n)
	}
}

func TestClaimCapsADestinationInSending(t *testing.T) {
	now := time.Now()
	pool, q, _ := queued(t, &now, "ana@example.org")
	q.Settings.PerDomain, q.Settings.PerMailbox = 2, 100
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: func() time.Time { return now }}
	backlog := []string{"b@example.org", "c@example.org", "d@example.org", "f@example.org", "g@example.org", "h@example.org"}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: backlog}); err != nil {
		t.Fatal(err)
	}
	elapse(t, pool, time.Second)
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"x@example.net", "y@example.net"}}); err != nil {
		t.Fatal(err)
	}
	claim := func() map[string]int {
		items, err := q.Claim(t.Context(), 10)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int{}
		for _, it := range items {
			got[strings.SplitN(it.Message.To[0], "@", 2)[1]]++
		}
		return got
	}
	if got := claim(); got["example.org"] != 3 || got["example.net"] != 2 {
		t.Errorf("claimed %v, want 3 of example.org (4 in sending with the first, 2 x 2 connections x 1 address) and both of example.net", got)
	}
	if got := claim(); len(got) != 0 {
		t.Errorf("claimed %v with example.org at its limit, want none", got)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state, node_id)
		SELECT id, 'eni-2', '203.0.113.11', '127.0.0.2', 'eipalloc-2', 'eipassoc-2', now(), now(), 'o2.mail.example.com', 'active', $1 FROM ip_pools WHERE name = 'default'`, testNode); err != nil {
		t.Fatal(err)
	}
	if got := claim(); got["example.org"] != 3 {
		t.Errorf("claimed %v with a second sending address, want the other 3 of example.org", got)
	}
}

func TestAStaleClaimsDeferralChangesNothing(t *testing.T) {
	now := time.Now()
	pool, q, old := queued(t, &now, "ana@example.org")
	if old.Claim == "" {
		t.Fatal("Claim set no Item.Claim")
	}
	now = now.Add(2 * time.Minute)
	if _, err := pool.Exec(t.Context(), `UPDATE mta_queue SET next_attempt_at = now() - interval '1 second' WHERE state = 'sending'`); err != nil {
		t.Fatal(err)
	}
	items, err := q.Claim(t.Context(), 10)
	if err != nil || len(items) != 1 || items[0].Claim == old.Claim {
		t.Fatalf("Claim after the lease = %+v, %v; want the row again under a new token", items, err)
	}
	now = now.Add(4 * time.Hour)
	fail := &carrier.Error{Stage: bounce.StageRCPT, Temporary: true, Reply: carrier.Reply{Code: 451, Enhanced: "4.3.0", Text: "try later"}}
	if err := q.Record(t.Context(), old, carrier.Outcome{Status: carrier.StatusDeferred, Reason: carrier.ReasonRefused, Err: fail}); err != nil {
		t.Fatal(err)
	}
	var state string
	var claim *string
	var events int
	if err := pool.QueryRow(t.Context(), `SELECT state, claim, (SELECT count(*) FROM delivery_events WHERE type IN ('deferred', 'bounced')) FROM mta_queue`).Scan(&state, &claim, &events); err != nil {
		t.Fatal(err)
	}
	if state != "sending" || claim == nil || *claim != items[0].Claim || events != 0 {
		t.Errorf("after the stale deferral: %s under %v with %d events; want the new claim's row untouched, neither expired nor recorded", state, claim, events)
	}
	if err := q.Record(t.Context(), old, carrier.Outcome{Status: carrier.StatusDelivered, Reason: carrier.ReasonDelivered}); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows after the stale claim's delivery (%v), want it ended", left, err)
	}
}

func TestABacklogAtItsCapDoesNotHideOtherDestinations(t *testing.T) {
	now := time.Now()
	pool, q, _ := queued(t, &now, "ana@example.org")
	q.Settings.PerDomain, q.Settings.PerMailbox = 2, 2
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: func() time.Time { return now }}
	var backlog []string
	for i := range 20 {
		backlog = append(backlog, fmt.Sprintf("u%d@example.org", i))
	}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: backlog}); err != nil {
		t.Fatal(err)
	}
	elapse(t, pool, time.Second)
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"x@example.net"}}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if items, err := q.Claim(t.Context(), 1); err != nil || len(items) != 1 || !strings.HasSuffix(items[0].Message.To[0], "@example.org") {
			t.Fatalf("Claim(1) = %+v, %v; want one more of example.org below its cap", items, err)
		}
	}
	items, err := q.Claim(t.Context(), 1)
	if err != nil || len(items) != 1 || items[0].Message.To[0] != "x@example.net" {
		t.Errorf("Claim(1) with example.org at its cap = %+v, %v; want x@example.net behind the 20 rows of example.org", items, err)
	}
}

func TestALeaseRunsOnTheDatabaseClock(t *testing.T) {
	now := time.Now()
	pool, _, _ := queued(t, &now, "ana@example.org")
	var left time.Duration
	if err := pool.QueryRow(t.Context(), `SELECT (extract(epoch FROM next_attempt_at - now()) * 1e9)::bigint FROM mta_queue WHERE state = 'sending'`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left <= 55*time.Second || left > time.Minute {
		t.Fatalf("the lease ends %v after the database's now(), want about a minute", left)
	}
	ahead := newQueue(pool, func() time.Time { return time.Now().Add(10 * time.Minute) })
	if items, err := ahead.Claim(t.Context(), 10); err != nil || len(items) != 0 {
		t.Fatalf("a node 10 minutes ahead claimed %d rows, %v under a live lease", len(items), err)
	}
}

func TestQueuedAtRunsOnTheDatabaseClock(t *testing.T) {
	now := time.Now().Add(2 * time.Hour)
	pool, _, _ := queued(t, &now, "ana@example.org")
	var off time.Duration
	if err := pool.QueryRow(t.Context(), `SELECT (extract(epoch FROM created_at - now()) * 1e9)::bigint FROM mta_queue`).Scan(&off); err != nil {
		t.Fatal(err)
	}
	if off.Abs() > time.Minute {
		t.Fatalf("a row queued by a process 2 hours ahead is %v from the database's now(), want the database's time", off)
	}
}

// TestRecordALegacyRow records a row whose id is not UUIDv7, as rows
// queued before migration 00068 are: its sessions land under the message
// stored for it, or under the message the attempt's event created when
// none is stored.
func TestRecordALegacyRow(t *testing.T) {
	for _, stored := range []bool{true, false} {
		t.Run(fmt.Sprintf("stored=%v", stored), func(t *testing.T) {
			now := time.Now()
			pool := connectiontest.Database(t)
			box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
			if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
				t.Fatal(err)
			}
			sendingIP(t, pool, "127.0.0.1")
			e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: func() time.Time { return now }}
			if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org"}}); err != nil {
				t.Fatal(err)
			}
			var legacy string
			if err := pool.QueryRow(t.Context(), `UPDATE mta_queue SET id = gen_random_uuid() RETURNING id::text`).Scan(&legacy); err != nil {
				t.Fatal(err)
			}
			change := `UPDATE messages SET provider_message_id = $1`
			if !stored {
				change = `DELETE FROM messages WHERE $1::text <> ''`
			}
			if _, err := pool.Exec(t.Context(), change, legacy); err != nil {
				t.Fatal(err)
			}
			q := newQueue(pool, func() time.Time { return now })
			items, err := q.Claim(t.Context(), 10)
			if err != nil || len(items) != 1 || items[0].ID != legacy {
				t.Fatalf("Claim = %+v, %v; want the legacy row", items, err)
			}
			out := carrier.Outcome{
				Status: carrier.StatusDelivered, Source: carrier.Source{Addr: sender},
				Result:   carrier.Result{Reply: carrier.Reply{Code: 250, Enhanced: "2.0.0", Text: "ok"}},
				Sessions: []carrier.SessionLog{session("mxa.example.org", nil)},
			}
			if err := q.Record(t.Context(), items[0], out); err != nil {
				t.Fatal(err)
			}
			if state, _ := messageState(t, pool, legacy); state != "delivered" {
				t.Errorf("message %s, want delivered", state)
			}
			var messages, sessions, orphans, rows int
			if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM messages), (SELECT count(*) FROM mta_sessions),
				(SELECT count(*) FROM mta_sessions s WHERE NOT EXISTS (SELECT 1 FROM messages m WHERE m.id = s.message_id AND m.provider_message_id = $1)),
				(SELECT count(*) FROM mta_queue)`, legacy).Scan(&messages, &sessions, &orphans, &rows); err != nil {
				t.Fatal(err)
			}
			if messages != 1 || sessions != 1 || orphans != 0 || rows != 0 {
				t.Errorf("%d messages, %d sessions, %d under another message, %d queue rows; want 1, 1, 0 and 0", messages, sessions, orphans, rows)
			}
		})
	}
}

func TestExpireBouncesRowsNoNodeClaims(t *testing.T) {
	now := time.Now()
	pool, _, it := queued(t, &now, "ana@example.org")
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: func() time.Time { return now }}
	young, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"bia@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE mta_queue SET state = 'queued', last_error = 'route: no address', created_at = now() - interval '4 hours' WHERE id = $1`, it.ID); err != nil {
		t.Fatal(err)
	}
	expiry := &queue.Expiry{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), GiveUpAfter: 3 * time.Hour, Now: time.Now}
	if n, err := expiry.Expire(t.Context(), 100); err != nil || n != 1 {
		t.Fatalf("expired %d: %v, want the old row", n, err)
	}
	if state, _ := messageState(t, pool, it.ID); state != "bounced" {
		t.Fatalf("the old message is %s, want bounced", state)
	}
	var category, text string
	if err := pool.QueryRow(t.Context(), `SELECT category, coalesce(reply_text, '') FROM delivery_events WHERE provider_message_id = $1 AND type = 'bounced'`, it.ID).Scan(&category, &text); err != nil {
		t.Fatal(err)
	}
	if category != "expired" || !strings.Contains(text, "route: no address") {
		t.Fatalf("bounce %s %q, want expired with the last error", category, text)
	}
	if state, _ := messageState(t, pool, young[0].ID); state != "accepted" {
		t.Fatalf("a young message is %s", state)
	}
	if n, err := expiry.Expire(t.Context(), 100); err != nil || n != 0 {
		t.Fatalf("a second pass expired %d: %v", n, err)
	}
}
