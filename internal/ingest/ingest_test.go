package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/afluem/bounce"
	"github.com/afluem/suppression"

	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
)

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
	if err := database.Migrate(ctx, pool, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	return pool
}

func connection(t *testing.T, q *store.Queries) string {
	t.Helper()
	c, err := q.CreateProviderConnection(t.Context(), store.CreateProviderConnectionParams{
		Provider:   ses.Name,
		AccountID:  new("123456789012"),
		Region:     new("us-east-1"),
		ExternalID: new("afluem-ext-example"),
		QueueUrl:   new("https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c.ID.String()
}

func uuid(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		t.Fatal(err)
	}
	return id
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func event(conn, key string, typ delivery.Type, when string) delivery.Event {
	return delivery.Event{
		Key:               key,
		Source:            ses.Name,
		ConnectionID:      conn,
		At:                at(when),
		ProviderMessageID: "0100019a-msg-1",
		Recipient:         "alice@example.net",
		Type:              typ,
	}
}

func bounced(conn, key, rcpt, code string, suppression bounce.Suppression, when string) delivery.Event {
	e := event(conn, key, delivery.TypeBounced, when)
	e.Recipient = rcpt
	e.ProviderMessageID = "0100019a-msg-" + key
	e.Reply = delivery.Reply{Code: 550, Enhanced: code, Text: "rejected"}
	e.Classification = delivery.Classification{Failure: bounce.FailurePermanent, Suppression: suppression, Code: code, RulesVersion: bounce.RulesVersion}
	return e
}

func newIngester(t *testing.T, pool *pgxpool.Pool) (*Ingester, *Metrics) {
	t.Helper()
	m, err := NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	return New(pool, m), m
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIngest(t *testing.T) {
	pool := startDatabase(t)
	q := store.New(pool)

	t.Run("duplicate is a no-op", func(t *testing.T) {
		in, m := newIngester(t, pool)
		conn := connection(t, q)
		e := event(conn, "k-dup", delivery.TypeDelivered, "2026-11-20T10:00:00Z")
		for range 3 {
			if err := in.Store(t.Context(), e); err != nil {
				t.Fatal(err)
			}
		}
		if n := count(t, pool, "SELECT count(*) FROM delivery_events WHERE connection_id = $1", conn); n != 1 {
			t.Errorf("%d events stored, want 1", n)
		}
		if got := testutil.ToFloat64(m.Ingested.WithLabelValues(ses.Name)); got != 1 {
			t.Errorf("ingested %v", got)
		}
		if got := testutil.ToFloat64(m.Duplicates.WithLabelValues(ses.Name)); got != 2 {
			t.Errorf("duplicates %v", got)
		}
	})

	t.Run("the same key on another connection is another event", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		a, b := connection(t, q), connection(t, q)
		for _, c := range []string{a, b} {
			if err := in.Store(t.Context(), event(c, "k-shared", delivery.TypeAccepted, "2026-11-20T10:00:00Z")); err != nil {
				t.Fatal(err)
			}
		}
		if n := count(t, pool, "SELECT count(*) FROM delivery_events WHERE key = 'k-shared'"); n != 2 {
			t.Errorf("%d events, want 2", n)
		}
	})

	t.Run("message state moves forward only", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		conn := connection(t, q)
		for _, e := range []delivery.Event{
			event(conn, "k1", delivery.TypeDelivered, "2026-11-20T10:00:02Z"),
			event(conn, "k2", delivery.TypeComplained, "2026-11-20T12:00:00Z"),
			event(conn, "k3", delivery.TypeAccepted, "2026-11-20T10:00:00Z"),
			event(conn, "k4", delivery.TypeDelivered, "2026-11-20T10:00:03Z"),
		} {
			if err := in.Store(t.Context(), e); err != nil {
				t.Fatal(err)
			}
		}
		m, err := q.GetMessage(t.Context(), store.GetMessageParams{ConnectionID: uuid(t, conn), ProviderMessageID: "0100019a-msg-1", Recipient: "alice@example.net"})
		if err != nil {
			t.Fatal(err)
		}
		if m.State != string(delivery.StateComplained) || !m.External {
			t.Errorf("state %q external %v", m.State, m.External)
		}
		if !m.FirstEventAt.Time.Equal(at("2026-11-20T10:00:00Z")) || !m.LastEventAt.Time.Equal(at("2026-11-20T12:00:00Z")) {
			t.Errorf("first %v last %v", m.FirstEventAt.Time, m.LastEventAt.Time)
		}
	})

	t.Run("a known Afluem message is not external", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		conn := connection(t, q)
		e := event(conn, "k-own", delivery.TypeAccepted, "2026-11-20T10:00:00Z")
		e.MessageID = "msg_01"
		if err := in.Store(t.Context(), e); err != nil {
			t.Fatal(err)
		}
		m, err := q.GetMessage(t.Context(), store.GetMessageParams{ConnectionID: uuid(t, conn), ProviderMessageID: e.ProviderMessageID, Recipient: e.Recipient})
		if err != nil || m.External {
			t.Fatalf("message %+v, err %v", m, err)
		}
	})

	t.Run("the first event that names a mail field sets it", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		conn := connection(t, q)
		sent := event(conn, "m-send", delivery.TypeAccepted, "2026-11-20T10:00:00Z")
		sent.ProviderMessageID = "0100019a-mail"
		sent.Region, sent.Identity, sent.ConfigurationSet = "us-east-1", "mail.example.net", "prod"
		sent.Mail = delivery.Mail{From: "news@mail.example.net", SentAt: at("2026-11-20T10:00:00Z")}
		later := event(conn, "m-deliv", delivery.TypeDelivered, "2026-11-20T10:00:02Z")
		later.ProviderMessageID = "0100019a-mail"
		later.Mail = delivery.Mail{From: "other@example.net", Subject: "Novembro", HeaderMessageID: "<n@mail.example.net>",
			Headers: []delivery.Header{{Name: "Subject", Value: "Novembro"}}}
		for _, e := range []delivery.Event{sent, later} {
			if err := in.Store(t.Context(), e); err != nil {
				t.Fatal(err)
			}
		}
		var from, subject, mid, region, identity, set, headers string
		var sentAt time.Time
		if err := pool.QueryRow(t.Context(), `SELECT from_address, subject, header_message_id, sent_at, headers::text, region, identity, configuration_set
			FROM messages WHERE provider_message_id = '0100019a-mail'`).Scan(&from, &subject, &mid, &sentAt, &headers, &region, &identity, &set); err != nil {
			t.Fatal(err)
		}
		if from != "news@mail.example.net" || subject != "Novembro" || mid != "<n@mail.example.net>" || !sentAt.Equal(at("2026-11-20T10:00:00Z")) ||
			headers != `[{"name": "Subject", "value": "Novembro"}]` || region != "us-east-1" || identity != "mail.example.net" || set != "prod" {
			t.Errorf("stored %s %s %s %s %s %s %s %s", from, subject, mid, sentAt, headers, region, identity, set)
		}
	})

	t.Run("rollups count each event once, by event time, in any order", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		conn := connection(t, q)
		sentAt := at("2026-11-25T10:01:00Z")
		mk := func(key, rcpt string, typ delivery.Type, when string) delivery.Event {
			e := event(conn, "r-"+key, typ, when)
			e.ProviderMessageID, e.Recipient, e.Identity = "r-msg-"+rcpt, rcpt, "rollup.example"
			e.Mail = delivery.Mail{From: "news@rollup.example", SentAt: sentAt}
			return e
		}
		bounceEv := mk("b", "cid@corp.example.org", delivery.TypeBounced, "2026-11-25T10:06:00Z")
		bounceEv.Classification = delivery.Classification{Failure: bounce.FailurePermanent, Suppression: bounce.SuppressionConsider,
			Code: "5.1.1", Category: bounce.CategoryRecipientUnknown, RulesVersion: bounce.RulesVersion}
		events := []delivery.Event{
			mk("a1", "ana@gmail.com", delivery.TypeAccepted, "2026-11-25T10:01:00Z"),
			mk("d1", "ana@gmail.com", delivery.TypeDelivered, "2026-11-25T10:01:03Z"),
			mk("a2", "bob@yahoo.com", delivery.TypeAccepted, "2026-11-25T10:01:00Z"),
			mk("f2", "bob@yahoo.com", delivery.TypeDeferred, "2026-11-25T10:02:00Z"),
			mk("a3", "cid@corp.example.org", delivery.TypeAccepted, "2026-11-25T10:01:00Z"),
			bounceEv,
		}
		all := append(append([]delivery.Event{}, events...), events...)
		slices.Reverse(all[:6])
		for _, e := range all {
			if err := in.Store(t.Context(), e); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := q.ListRollups(t.Context(), store.ListRollupsParams{
			RangeFrom: pgtype.Timestamptz{Time: at("2026-11-25T00:00:00Z"), Valid: true},
			RangeTo:   pgtype.Timestamptz{Time: at("2026-11-26T00:00:00Z"), Valid: true},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]rollups.Counts{}
		for _, r := range rows {
			k, c := rollups.Row(r)
			got[k.Bucket.Format("15:04")+" "+k.Mailbox+" "+k.SendingDomain] = c
		}
		want := map[string]rollups.Counts{
			"10:00 gmail rollup.example": {Sent: 1, Delivered: 1, Latency: [rollups.Bins]int64{0, 0, 1}},
			"10:00 yahoo rollup.example": {Sent: 1, Deferred: 1},
			"10:00 other rollup.example": {Sent: 1},
			"10:05 other rollup.example": {Returned: 1, ReturnedRecipient: 1, SuppressionsAdded: 1},
		}
		if len(got) != len(want) {
			t.Fatalf("rows %v", got)
		}
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%s: %+v, want %+v", k, got[k], w)
			}
		}
	})

	t.Run("reply rollups count each reply and a bounce deferred first for the same cause, in any order", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		conn := connection(t, q)
		mk := func(key, pm string, typ delivery.Type, when string, code int, enhanced string, cat bounce.Category) delivery.Event {
			e := event(conn, "rr-"+key, typ, when)
			e.ProviderMessageID, e.Recipient, e.Identity = pm, "rr-"+pm+"@gmail.com", "replies.example"
			e.Reply = delivery.Reply{Code: code, Enhanced: enhanced, Text: "reply"}
			e.Classification = delivery.Classification{Failure: bounce.FailureTemporary, Category: cat, Code: enhanced, RulesVersion: bounce.RulesVersion}
			return e
		}
		for _, e := range []delivery.Event{
			mk("d1", "m1", delivery.TypeDeferred, "2026-11-26T10:00:00Z", 452, "4.2.2", bounce.CategoryMailboxFull),
			mk("b1", "m1", delivery.TypeBounced, "2026-11-26T10:20:00Z", 552, "5.2.2", bounce.CategoryMailboxFull),
			mk("d2", "m2", delivery.TypeDeferred, "2026-11-26T10:00:00Z", 421, "4.7.0", bounce.CategoryRateLimited),
			mk("b2", "m2", delivery.TypeBounced, "2026-11-26T10:20:00Z", 552, "5.2.2", bounce.CategoryMailboxFull),
			mk("b3", "m3", delivery.TypeBounced, "2026-11-26T10:20:00Z", 552, "5.2.2", bounce.CategoryMailboxFull),
			mk("d3", "m3", delivery.TypeDeferred, "2026-11-26T10:00:00Z", 452, "4.2.2", bounce.CategoryMailboxFull),
			mk("b4", "m4", delivery.TypeBounced, "2026-11-26T10:20:00Z", 552, "5.2.2", bounce.CategoryMailboxFull),
			mk("d4", "m4", delivery.TypeDeferred, "2026-11-26T10:00:00Z", 452, "4.2.2", bounce.CategoryMailboxFull),
			mk("d5", "m4", delivery.TypeDeferred, "2026-11-26T10:05:00Z", 452, "4.2.2", bounce.CategoryMailboxFull),
		} {
			for range 2 {
				if err := in.Store(t.Context(), e); err != nil {
					t.Fatal(err)
				}
			}
		}
		rows, err := pool.Query(t.Context(), `SELECT code, sum(attempts), sum(deferred_first) FROM reply_rollups WHERE sending_domain = 'replies.example' GROUP BY code ORDER BY code`)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int32][2]int64{}
		for rows.Next() {
			var code int32
			var n, first int64
			if err := rows.Scan(&code, &n, &first); err != nil {
				t.Fatal(err)
			}
			got[code] = [2]int64{n, first}
		}
		want := map[int32][2]int64{421: {1, 0}, 452: {4, 0}, 552: {4, 3}}
		for c, w := range want {
			if got[c] != w {
				t.Errorf("%d: %v, want %v (all %v)", c, got[c], w, got)
			}
		}
	})

	t.Run("suppression", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		conn := connection(t, q)
		complaint := event(conn, "k-fbl", delivery.TypeComplained, "2026-11-20T12:00:00Z")
		complaint.Recipient = "carol@example.net"
		complaint.FeedbackType = "abuse"
		noType := event(conn, "k-fbl2", delivery.TypeComplained, "2026-11-20T12:00:00Z")
		noType.Recipient = "dan@example.net"
		for _, e := range []delivery.Event{
			bounced(conn, "b1", "bob@example.net", "5.1.1", bounce.SuppressionConsider, "2026-11-20T10:00:00Z"),
			bounced(conn, "b2", "policy@example.net", "5.7.1", bounce.SuppressionNo, "2026-11-20T10:00:00Z"),
			bounced(conn, "b3", "unknown@example.net", "5.0.0", bounce.SuppressionUnknown, "2026-11-20T10:00:00Z"),
			complaint,
			noType,
			bounced(conn, "b4", "carol@example.net", "5.1.1", bounce.SuppressionConsider, "2026-11-20T13:00:00Z"),
		} {
			if err := in.Store(t.Context(), e); err != nil {
				t.Fatal(err)
			}
		}
		temporary := bounced(conn, "b5", "full@example.net", "4.2.2", bounce.SuppressionConsider, "2026-11-20T10:00:00Z")
		temporary.Classification.Failure = bounce.FailureTemporary
		if err := in.Store(t.Context(), temporary); err != nil {
			t.Fatal(err)
		}

		want := map[string]string{
			"bob@example.net":     "* hard_bounce dsn:5.1.1",
			"carol@example.net":   "* complaint fbl:abuse, * hard_bounce dsn:5.1.1",
			"dan@example.net":     "* complaint fbl:unknown",
			"policy@example.net":  "",
			"unknown@example.net": "",
			"full@example.net":    "",
		}
		for addr, w := range want {
			if got := active(t, pool, addr); got != w {
				t.Errorf("%s: %q, want %q", addr, got, w)
			}
		}
		for k, w := range map[[2]string]string{
			{"bob@example.net", "hard_bounce"}:   "0100019a-msg-b1",
			{"carol@example.net", "complaint"}:   "0100019a-msg-1",
			{"carol@example.net", "hard_bounce"}: "0100019a-msg-b4",
		} {
			if got := linked(t, pool, k[0], k[1]); got != w {
				t.Errorf("%v linked to %q, want %q", k, got, w)
			}
		}
	})

	t.Run("a revoked suppression returns only on a newer event", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		conn := connection(t, q)
		addr := "lifted@example.net"
		if err := in.Store(t.Context(), bounced(conn, "l1", addr, "5.1.1", bounce.SuppressionConsider, "2026-11-20T10:00:00Z")); err != nil {
			t.Fatal(err)
		}
		key := suppression.Key{Tenant: suppressions.Tenant, Recipient: addr, Topic: suppression.AllMail, Reason: suppression.ReasonHardBounce}
		if _, err := suppressions.New(pool).Revoke(t.Context(), key); err != nil {
			t.Fatal(err)
		}
		if err := in.Store(t.Context(), bounced(conn, "l2", addr, "5.1.2", bounce.SuppressionConsider, "2026-11-20T11:00:00Z")); err != nil {
			t.Fatal(err)
		}
		if got := active(t, pool, addr); got != "" {
			t.Fatalf("an older bounce suppressed again: %q", got)
		}
		if got := linked(t, pool, addr, "hard_bounce"); got != "0100019a-msg-l1" {
			t.Fatalf("an ignored bounce moved the link to %q", got)
		}
		if err := in.Store(t.Context(), bounced(conn, "l3", addr, "5.1.10", bounce.SuppressionConsider, time.Now().Add(time.Minute).UTC().Format(time.RFC3339))); err != nil {
			t.Fatal(err)
		}
		if got := active(t, pool, addr); got != "* hard_bounce dsn:5.1.10" {
			t.Fatalf("a newer bounce did not suppress again: %q", got)
		}
		if got := linked(t, pool, addr, "hard_bounce"); got != "0100019a-msg-l3" {
			t.Fatalf("the newer bounce linked %q", got)
		}
	})

	t.Run("concurrent workers store each event once", func(t *testing.T) {
		in, m := newIngester(t, pool)
		conn := connection(t, q)
		events := []delivery.Event{
			event(conn, "c1", delivery.TypeAccepted, "2026-11-20T10:00:00Z"),
			event(conn, "c2", delivery.TypeDeferred, "2026-11-20T10:01:00Z"),
			event(conn, "c3", delivery.TypeDelivered, "2026-11-20T10:02:00Z"),
			event(conn, "c4", delivery.TypeComplained, "2026-11-20T11:00:00Z"),
		}
		var wg sync.WaitGroup
		errs := make([]error, 8)
		for w := range errs {
			wg.Go(func() {
				for i := range events {
					e := events[(i+w)%len(events)]
					if err := in.Store(t.Context(), e); err != nil {
						errs[w] = err
						return
					}
				}
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
		if n := count(t, pool, "SELECT count(*) FROM delivery_events WHERE connection_id = $1", conn); n != len(events) {
			t.Errorf("%d events, want %d", n, len(events))
		}
		if n := count(t, pool, "SELECT count(*) FROM messages WHERE connection_id = $1 AND state = 'complained'", conn); n != 1 {
			t.Errorf("%d complained messages, want 1", n)
		}
		ingested := testutil.ToFloat64(m.Ingested.WithLabelValues(ses.Name))
		dups := testutil.ToFloat64(m.Duplicates.WithLabelValues(ses.Name))
		if ingested != 4 || dups != 28 {
			t.Errorf("ingested %v, duplicates %v", ingested, dups)
		}
	})

	t.Run("SES fixtures end to end", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		conn := connection(t, q)
		for _, f := range []string{"event-send.json", "event-delivery.json", "event-bounce-permanent.json", "event-complaint.json", "event-open.json", "event-delivery-delay.json", "sns-notification-bounce.json"} {
			body, err := os.ReadFile(filepath.Join("..", "provider", "ses", "testdata", f))
			if err != nil {
				t.Fatal(err)
			}
			events, err := ses.Parse(body, conn)
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			for _, e := range events {
				if err := in.Store(t.Context(), e); err != nil {
					t.Fatalf("%s: %v", f, err)
				}
			}
		}
		states := map[string]string{}
		rows, err := pool.Query(t.Context(), "SELECT recipient || ' ' || provider_message_id, state FROM messages WHERE connection_id = $1", conn)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var k, s string
			if err := rows.Scan(&k, &s); err != nil {
				t.Fatal(err)
			}
			states[k] = s
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		msg1, msg4 := "0100019a-1111-4aaa-8bbb-000000000001-000000", "0100019a-4444-4aaa-8bbb-000000000004-000000"
		for k, w := range map[string]string{
			"alice@example.net " + msg1: "complained",
			"bob@example.net " + msg1:   "bounced",
			"carol@example.net " + msg1: "bounced",
			"dave@example.net " + msg4:  "bounced",
		} {
			if states[k] != w {
				t.Errorf("%s: %q, want %q (all: %v)", k, states[k], w, states)
			}
		}
		var code, category string
		if err := pool.QueryRow(t.Context(), "SELECT reply_enhanced, category FROM delivery_events WHERE connection_id = $1 AND recipient = 'bob@example.net' AND type = 'bounced'", conn).Scan(&code, &category); err != nil {
			t.Fatal(err)
		}
		if code != "5.1.1" || category != string(bounce.CategoryRecipientUnknown) {
			t.Errorf("stored reply %s category %s", code, category)
		}
		if got := active(t, pool, "dave@example.net"); got != "" {
			t.Errorf("a transient bounce suppressed: %q", got)
		}
		var region, identity, set string
		if err := pool.QueryRow(t.Context(), "SELECT region, identity, configuration_set FROM delivery_events WHERE connection_id = $1 AND recipient = 'bob@example.net' AND type = 'accepted'", conn).Scan(&region, &identity, &set); err != nil {
			t.Fatal(err)
		}
		if region != "us-east-1" || identity != "mail.example.net" || set != "afluem-observe" {
			t.Errorf("stored region %q identity %q configuration set %q", region, identity, set)
		}
	})

	t.Run("invalid connection id", func(t *testing.T) {
		in, _ := newIngester(t, pool)
		if err := in.Store(t.Context(), event("not-a-uuid", "k", delivery.TypeAccepted, "2026-11-20T10:00:00Z")); err == nil {
			t.Fatal("stored an event without a valid connection")
		}
	})
}

func active(t *testing.T, pool *pgxpool.Pool, addr string) string {
	t.Helper()
	recs, err := suppressions.New(pool).Records(t.Context(), suppressions.Tenant, addr)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range recs {
		if r.Active(time.Now()) {
			out = append(out, r.Topic+" "+string(r.Reason)+" "+r.Source)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func linked(t *testing.T, pool *pgxpool.Pool, addr, reason string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(t.Context(), `SELECT COALESCE(m.provider_message_id, '') FROM suppression_records s
		LEFT JOIN messages m ON m.id = s.message_id
		WHERE s.recipient = $1 AND s.reason = $2`, addr, reason).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
