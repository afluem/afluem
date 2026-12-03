package mta_test

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/store"
)

func TestAThrottledPathPauses(t *testing.T) {
	server := newMX(t, map[string]string{"a@example.org": "421 4.7.28 too much mail from your IP, slow down"})
	now := time.Now().Truncate(time.Second)
	pool, e, d := setup(t, server, localMX, &now)
	first, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"a@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := d.Once(t.Context()); n != 1 || err != nil {
		t.Fatalf("pass: %d %v", n, err)
	}
	if state, _ := messageState(t, pool, first[0].ID); state != "deferred" {
		t.Fatalf("the throttled message is %s", state)
	}
	queued, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"b@example.org", "c@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Once(t.Context()); n != 2 {
		t.Fatalf("claimed %d, want both to learn the pause", n)
	}
	var waiting int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue WHERE id = ANY($1::uuid[]) AND attempts = 0 AND last_error LIKE '%paused%'
		AND next_attempt_at = $2`, []string{queued[0].ID, queued[1].ID}, now.Add(10*time.Minute)).Scan(&waiting); err != nil || waiting != 2 {
		t.Fatalf("%d rows wait for the end of the 10-minute pause without using a try: %v", waiting, err)
	}
	server.mu.Lock()
	sent := len(server.got)
	server.mu.Unlock()
	if sent != 0 {
		t.Fatalf("the MX got %d messages during the pause", sent)
	}

	if _, err := pool.Exec(t.Context(), `DELETE FROM mta_queue WHERE id = $1`, first[0].ID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute)
	if n, _ := d.Once(t.Context()); n != 2 {
		t.Fatalf("claimed %d after the pause, want the two waiting", n)
	}
	for _, q := range queued {
		if state, _ := messageState(t, pool, q.ID); state != "delivered" {
			t.Errorf("%s is %s after the pause", q.Recipient, state)
		}
	}
}

func TestATestSendGoesThroughAPause(t *testing.T) {
	server := newMX(t, map[string]string{"a@example.org": "421 4.7.28 too much mail from your IP, slow down"})
	now := time.Now()
	pool, e, d := setup(t, server, localMX, &now)
	queued, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"a@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	test, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"ana@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := d.DeliverNow(t.Context(), test[0].ID); !ok || err != nil {
		t.Fatalf("DeliverNow: %v %v", ok, err)
	}
	if state, _ := messageState(t, pool, test[0].ID); state != "delivered" {
		t.Fatalf("a test send waited for the pause: %s", state)
	}
	if state, _ := messageState(t, pool, queued[0].ID); state != "deferred" {
		t.Fatalf("the throttled message is %s", state)
	}
	if ok, err := d.DeliverNow(t.Context(), test[0].ID); ok || err != nil {
		t.Errorf("DeliverNow of a row no longer queued: %v %v", ok, err)
	}
}

func TestBackoffRateHalvesAndResets(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	start := time.Now().Truncate(time.Second)
	throttle := func(at time.Time) store.MtaBackoff {
		t.Helper()
		b, err := q.RecordThrottle(t.Context(), store.RecordThrottleParams{
			Provider: "gmail", Mailbox: "gmail", StartRate: 60,
			Now: pgtype.Timestamptz{Time: at, Valid: true}, Until: pgtype.Timestamptz{Time: at.Add(30 * time.Minute), Valid: true},
			ReplyCode: 421, ReplyEnhanced: "4.7.28", ReplyText: "slow down", RemoteMta: "gmail-smtp-in.l.google.com",
		})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	steps := []struct {
		after time.Duration
		rate  int32
		since time.Duration
	}{
		{0, 60, 0},
		{30 * time.Second, 60, 0},
		{2 * time.Minute, 30, 0},
		{2*time.Minute + 30*time.Second, 30, 0},
		{4 * time.Minute, 15, 0},
	}
	for _, s := range steps {
		b := throttle(start.Add(s.after))
		if b.MessagesPerMinute != s.rate || !b.Since.Time.Equal(start.Add(s.since)) || !b.Until.Time.Equal(start.Add(s.after+30*time.Minute)) {
			t.Fatalf("after %v: %d messages a minute since %v until %v", s.after, b.MessagesPerMinute, b.Since.Time.Sub(start), b.Until.Time.Sub(start))
		}
	}
	at := start.Add(4 * time.Minute)
	for range 6 {
		at = at.Add(time.Minute)
		throttle(at)
	}
	if b := throttle(at.Add(time.Minute)); b.MessagesPerMinute != 1 {
		t.Fatalf("the rate went below one: %d", b.MessagesPerMinute)
	}
	later := at.Add(time.Minute + 30*time.Minute + time.Second)
	if b := throttle(later); b.MessagesPerMinute != 60 || !b.Since.Time.Equal(later) || !b.NextSendAt.Time.Equal(later.Add(time.Second)) {
		t.Fatalf("a new backoff after the last ended: %d since %v", b.MessagesPerMinute, b.Since.Time.Sub(later))
	}
}

func TestSessionsPerProviderAreLimited(t *testing.T) {
	server := newMX(t, nil)
	server.hold = 100 * time.Millisecond
	resolver := dns{
		mx: map[string][]*net.MX{
			"gmail.com":      {{Host: "gmail-smtp-in.l.google.com", Pref: 5}},
			"googlemail.com": {{Host: "gmail-smtp-in.l.google.com", Pref: 5}},
		},
		addr: map[string][]net.IPAddr{"gmail-smtp-in.l.google.com": {{IP: net.ParseIP("127.0.0.1")}}},
	}
	now := time.Now()
	_, e, d := setup(t, server, resolver, &now)
	d.PerProvider = 2
	var to []string
	for _, l := range strings.Split("abc", "") {
		to = append(to, l+"@gmail.com", l+"@googlemail.com")
	}
	if _, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: to}); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Once(t.Context()); n != 4 || err != nil {
		t.Fatalf("first pass: %d %v, want 4: twice the 2 sessions of the one address", n, err)
	}
	if n, err := d.Once(t.Context()); n != 2 || err != nil {
		t.Fatalf("second pass: %d %v, want the other 2", n, err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.got) != 6 || server.peak != 2 {
		t.Fatalf("delivered %d with %d sessions at once, want 6 with 2", len(server.got), server.peak)
	}
	if d.Connections("other") != 5 || d.Connections("gmail") != 2 || (&mta.Deliverer{}).Connections("gmail") != 5 || (&mta.Deliverer{}).Connections("yahoo") != 10 || (&mta.Deliverer{}).Connections("proton") != 5 {
		t.Fatal("default session limits")
	}
}

func TestTheInstanceRateLimitsDelivery(t *testing.T) {
	server := newMX(t, nil)
	now := time.Now().Truncate(time.Second)
	pool, e, d := setup(t, server, localMX, &now)
	d.Rate = 2
	if _, err := pool.Exec(t.Context(), `UPDATE mta_rate SET tokens = 0, updated_at = $1`, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"a@example.org", "b@example.org", "c@example.org", "d@example.org", "e@example.org"}}); err != nil {
		t.Fatal(err)
	}
	for i, s := range []struct {
		after time.Duration
		want  int
	}{{0, 2}, {0, 0}, {500 * time.Millisecond, 1}, {time.Minute, 2}, {time.Minute, 0}} {
		now = now.Add(s.after)
		if n, err := d.Once(t.Context()); n != s.want || err != nil {
			t.Fatalf("pass %d: claimed %d, want %d: %v", i, n, s.want, err)
		}
	}
	if _, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"f@example.org", "g@example.org"}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Once(t.Context()); n != 2 {
		t.Fatalf("the tokens of the empty pass were not returned: claimed %d", n)
	}
}

func TestASourceStopsAtItsHourlyLimit(t *testing.T) {
	server := newMX(t, nil)
	now := time.Now().Truncate(time.Second)
	pool, e, _ := setup(t, server, localMX, &now)
	key := mta.Origin{Type: "api_key", ID: "k1", MessagesPerHour: 3}
	send := func(o mta.Origin, to ...string) error {
		_, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: to, Origin: o})
		return err
	}
	if err := send(key, "a@example.org", "b@example.org"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(10 * time.Minute)
	err := send(key, "c@example.org", "d@example.org")
	limit, ok := errors.AsType[*mta.SourceLimitError](err)
	if !ok || limit.Limit != 3 || limit.Sent != 2 || limit.Asked != 2 || limit.RetryAfter != 50*time.Minute {
		t.Fatalf("over the limit: %v", err)
	}
	var queued int
	_ = pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&queued)
	if queued != 2 {
		t.Fatalf("%d rows queued, want the first 2 only", queued)
	}
	if err := send(key, "c@example.org"); err != nil {
		t.Fatalf("the last message of the hour: %v", err)
	}
	if err := send(mta.Origin{Type: "api_key", ID: "k2", MessagesPerHour: 3}, "e@example.org"); err != nil {
		t.Fatalf("another key: %v", err)
	}
	if err := send(mta.Origin{Type: "api_key", ID: "k1"}, "f@example.org"); err != nil {
		t.Fatalf("the same key without a limit: %v", err)
	}
	now = now.Add(50*time.Minute + time.Second)
	if err := send(key, "g@example.org"); err != nil {
		t.Fatalf("after a and b left the hour: %v", err)
	}
	if _, ok := errors.AsType[*mta.SourceLimitError](send(key, "h@example.org")); !ok {
		t.Fatal("c, f and g are the hour's 3")
	}
}

func TestConcurrentSendsShareTheHourlyLimit(t *testing.T) {
	server := newMX(t, nil)
	now := time.Now()
	_, e, _ := setup(t, server, localMX, &now)
	key := mta.Origin{Type: "api_key", ID: "k1", MessagesPerHour: 3}
	var mu sync.Mutex
	var wg sync.WaitGroup
	accepted := 0
	for i := range 12 {
		wg.Go(func() {
			_, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"r" + strconv.Itoa(i) + "@example.org"}, Origin: key})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				accepted++
			} else if _, ok := errors.AsType[*mta.SourceLimitError](err); !ok {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if accepted != 3 {
		t.Fatalf("%d concurrent sends were accepted under a limit of 3", accepted)
	}
}
