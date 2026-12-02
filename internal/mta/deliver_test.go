package mta_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/secrets"
)

// mx is a receiving server: RCPT answers what replies holds for the
// recipient, 250 otherwise; it keeps what it accepted.
type mx struct {
	ln      net.Listener
	replies map[string]string
	mu      sync.Mutex
	got     []received
	// busy is how many sessions are greeted 421 before the rest; active
	// and peak count sessions open at once; hold keeps each one open.
	busy         int
	active, peak int
	hold         time.Duration
	// badTLS offers STARTTLS and breaks the handshake.
	badTLS bool
	starts int
}

type received struct {
	helo, from, to, remote string
	data                   string
}

func newMX(t *testing.T, replies map[string]string) *mx {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &mx{ln: ln, replies: replies}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go m.session(c)
		}
	}()
	return m
}

func (m *mx) port() int { return m.ln.Addr().(*net.TCPAddr).Port }

func (m *mx) session(c net.Conn) {
	defer func() { _ = c.Close() }()
	r := bufio.NewReader(c)
	say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
	var cur received
	cur.remote = c.RemoteAddr().(*net.TCPAddr).IP.String()
	m.mu.Lock()
	if m.busy > 0 {
		m.busy--
		m.mu.Unlock()
		say("421 4.7.0 try again later")
		return
	}
	m.active++
	m.peak = max(m.peak, m.active)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.active--
		m.mu.Unlock()
	}()
	time.Sleep(m.hold)
	say("220 mx.example.org ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimSpace(line)
		switch up := strings.ToUpper(cmd); {
		case strings.HasPrefix(up, "EHLO"):
			cur.helo = strings.TrimSpace(cmd[4:])
			say("250-mx.example.org")
			if m.badTLS {
				say("250-STARTTLS")
			}
			say("250 8BITMIME")
		case up == "STARTTLS":
			m.mu.Lock()
			m.starts++
			m.mu.Unlock()
			say("220 2.0.0 go ahead")
			_, _ = io.WriteString(c, "not a TLS record\r\n")
			return
		case strings.HasPrefix(up, "MAIL FROM:"):
			cur.from = strings.Trim(cmd[10:], "<> ")
			say("250 2.1.0 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			cur.to = strings.Trim(cmd[8:], "<> ")
			if rep, ok := m.replies[cur.to]; ok {
				say(rep)
				continue
			}
			say("250 2.1.5 ok")
		case up == "DATA":
			say("354 go ahead")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			cur.data = b.String()
			m.mu.Lock()
			m.got = append(m.got, cur)
			m.mu.Unlock()
			say("250 2.0.0 ok queued as Q1")
		case up == "RSET":
			say("250 ok")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("502 5.5.2 unknown")
		}
	}
}

type dns struct {
	mx   map[string][]*net.MX
	addr map[string][]net.IPAddr
}

func (d dns) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if v, ok := d.mx[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (d dns) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if v, ok := d.addr[host]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func sendingIP(t *testing.T, pool *pgxpool.Pool, private string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state)
		SELECT id, 'eni-1', '203.0.113.10', $1, 'eipalloc-1', 'eipassoc-1', now(), now(), 'o1.mail.example.com', 'active' FROM ip_pools WHERE name = 'default'`, private); err != nil {
		t.Fatal(err)
	}
}

func messageState(t *testing.T, pool *pgxpool.Pool, id string) (state string, code *int32) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `SELECT state, last_reply_code FROM messages WHERE provider_message_id = $1`, id).Scan(&state, &code); err != nil {
		t.Fatal(err)
	}
	return state, code
}

func TestDeliverToTheMX(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	server := newMX(t, map[string]string{
		"full@example.org": "452 4.2.2 mailbox full",
		"gone@example.org": "550 5.1.1 no such user",
	})
	resolver := dns{
		mx: map[string][]*net.MX{
			"example.org":    {{Host: "dead.example.org.", Pref: 5}, {Host: "mx.example.org.", Pref: 10}},
			"nullmx.example": {{Host: ".", Pref: 0}},
		},
		addr: map[string][]net.IPAddr{
			"mx.example.org":   {{IP: net.ParseIP("127.0.0.1")}},
			"dead.example.org": {{IP: net.ParseIP("2001:db8::25")}},
			"bare.example":     {{IP: net.ParseIP("127.0.0.1")}},
		},
	}
	now := time.Now()
	clock := func() time.Time { return now }
	e := &mta.Enqueuer{Pool: pool, Secrets: box, Now: clock}
	d := &mta.Deliverer{Pool: pool, Resolver: resolver, Hostname: "mail.example.com", Port: server.port(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Interval: time.Second, Batch: 10, RetryBase: time.Minute, RetryMax: time.Minute, GiveUpAfter: time.Hour, Lease: time.Minute, Now: clock, Jitter: func() float64 { return 0.999 }}

	raw := strings.Replace(raw, "news@news.example.com", "news@example.com", 1)
	queued, err := e.Enqueue(t.Context(), mta.Message{Raw: []byte(raw), To: []string{"ana@example.org", "full@example.org", "gone@example.org", "x@nullmx.example", "y@nowhere.example", "z@bare.example"}})
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]string{}
	for _, q := range queued {
		id[q.Recipient] = q.ID
	}

	if n, err := d.Once(t.Context()); err != nil || n != 6 {
		t.Fatalf("a pool without a ready address: %d %v", n, err)
	}
	var waiting int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue WHERE state = 'queued' AND last_error LIKE 'the pool has no address ready%'`).Scan(&waiting); err != nil || waiting != 6 {
		t.Fatalf("%d rows wait for an address, want 6", waiting)
	}
	if state, _ := messageState(t, pool, id["ana@example.org"]); state != "accepted" {
		t.Errorf("waiting for an address counted as %s", state)
	}

	sendingIP(t, pool, "127.0.0.1")
	now = now.Add(2 * time.Minute)
	if n, err := d.Once(t.Context()); err != nil || n != 6 {
		t.Fatalf("delivery pass: %d %v", n, err)
	}

	for rcpt, want := range map[string]struct {
		state string
		code  int32
	}{
		"ana@example.org":   {"delivered", 250},
		"full@example.org":  {"deferred", 452},
		"gone@example.org":  {"bounced", 550},
		"x@nullmx.example":  {"bounced", 556},
		"y@nowhere.example": {"bounced", 550},
		"z@bare.example":    {"delivered", 250},
	} {
		state, code := messageState(t, pool, id[rcpt])
		if state != want.state || code == nil || *code != want.code {
			t.Errorf("%s: %s %v, want %s %d", rcpt, state, code, want.state, want.code)
		}
	}
	var left []string
	rows, _ := pool.Query(t.Context(), `SELECT recipient FROM mta_queue ORDER BY recipient`)
	for rows.Next() {
		var r string
		_ = rows.Scan(&r)
		left = append(left, r)
	}
	if strings.Join(left, ",") != "full@example.org" {
		t.Errorf("left in the queue %v, want only the deferred one", left)
	}

	server.mu.Lock()
	got := append([]received(nil), server.got...)
	server.mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("the MX accepted %d messages, want 2", len(got))
	}
	for _, g := range got {
		if g.helo != "o1.mail.example.com" || !strings.HasPrefix(g.from, "b+") || !strings.HasSuffix(g.from, "@bounce.example.com") || g.remote != "127.0.0.1" ||
			!strings.Contains(g.data, "DKIM-Signature:") || !strings.Contains(g.data, "Hello Ana.") {
			t.Errorf("received %+v", g)
		}
	}

	var hard int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM suppression_records WHERE recipient = 'gone@example.org' AND revoked_at IS NULL`).Scan(&hard); err != nil {
		t.Fatal(err)
	}
	if hard != 1 {
		t.Errorf("a 5.1.1 bounce added %d suppressions, want 1", hard)
	}

	if n, err := d.Once(t.Context()); err != nil || n != 0 {
		t.Errorf("a deferred row was tried before its retry: %d %v", n, err)
	}
	now = now.Add(2 * time.Minute)
	if n, _ := d.Once(t.Context()); n != 1 {
		t.Errorf("the deferred row was not tried again after its retry: %d", n)
	}
	var attempts int
	if err := pool.QueryRow(t.Context(), `SELECT attempts FROM mta_queue WHERE recipient = 'full@example.org'`).Scan(&attempts); err != nil || attempts != 3 {
		t.Errorf("attempts %d, want 3", attempts)
	}

}

func setup(t *testing.T, server *mx, resolver dns, now *time.Time) (*pgxpool.Pool, *mta.Enqueuer, *mta.Deliverer) {
	t.Helper()
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	sendingIP(t, pool, "127.0.0.1")
	clock := func() time.Time { return *now }
	return pool, &mta.Enqueuer{Pool: pool, Secrets: box, Now: clock}, &mta.Deliverer{
		Pool: pool, Resolver: resolver, Hostname: "mail.example.com", Port: server.port(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Interval: time.Second, Batch: 10,
		RetryBase: time.Minute, RetryMax: time.Hour, GiveUpAfter: 3 * time.Hour, Lease: time.Minute, Now: clock,
		Jitter: func() float64 { return 0.999 },
	}
}

var localMX = dns{
	mx:   map[string][]*net.MX{"example.org": {{Host: "mxa.example.org", Pref: 5}, {Host: "mxb.example.org", Pref: 10}}},
	addr: map[string][]net.IPAddr{"mxa.example.org": {{IP: net.ParseIP("127.0.0.1")}}, "mxb.example.org": {{IP: net.ParseIP("127.0.0.1")}}},
}

func signedFrom() []byte {
	return []byte(strings.Replace(raw, "news@news.example.com", "news@example.com", 1))
}

func TestDeferralsBackOffThenExpire(t *testing.T) {
	server := newMX(t, map[string]string{"full@example.org": "452 4.2.2 mailbox full"})
	now := time.Now()
	pool, e, d := setup(t, server, localMX, &now)
	queued, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"full@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	next := func() time.Duration {
		t.Helper()
		var at time.Time
		if err := pool.QueryRow(t.Context(), `SELECT next_attempt_at FROM mta_queue WHERE id = $1`, queued[0].ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at.Sub(now).Round(time.Second)
	}
	var waits []time.Duration
	for range 3 {
		if n, err := d.Once(t.Context()); n != 1 || err != nil {
			t.Fatalf("pass: %d %v", n, err)
		}
		w := next()
		waits = append(waits, w)
		now = now.Add(w)
	}
	if waits[0] != time.Minute || waits[1] != 2*time.Minute || waits[2] != 4*time.Minute {
		t.Fatalf("waits %v, want 1m, 2m and 4m", waits)
	}

	now = now.Add(3 * time.Hour)
	if n, _ := d.Once(t.Context()); n != 1 {
		t.Fatal("the old row was not tried")
	}
	state, code := messageState(t, pool, queued[0].ID)
	var category string
	if err := pool.QueryRow(t.Context(), `SELECT category FROM delivery_events WHERE provider_message_id = $1 AND type = 'bounced'`, queued[0].ID).Scan(&category); err != nil {
		t.Fatal(err)
	}
	if state != "bounced" || code == nil || *code != 452 || category != "expired" {
		t.Fatalf("expired as %s %v %s", state, code, category)
	}
	var left int
	_ = pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&left)
	if left != 0 {
		t.Errorf("%d rows left after the expiry", left)
	}
}

func TestABusyGreetingTriesTheNextMX(t *testing.T) {
	server := newMX(t, nil)
	server.busy = 1
	now := time.Now()
	pool, e, d := setup(t, server, localMX, &now)
	queued, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"ana@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state, _ := messageState(t, pool, queued[0].ID); state != "delivered" {
		t.Fatalf("after a 421 greeting from the first MX: %s", state)
	}
}

func TestSessionsPerDomainAreLimited(t *testing.T) {
	server := newMX(t, nil)
	server.hold = 100 * time.Millisecond
	now := time.Now()
	_, e, d := setup(t, server, localMX, &now)
	d.PerDomain = 2
	to := []string{"a@example.org", "b@example.org", "c@example.org", "d@example.org", "e@example.org", "f@example.org"}
	if _, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: to}); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Once(t.Context()); n != 6 || err != nil {
		t.Fatalf("pass: %d %v", n, err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.got) != 6 || server.peak != 2 {
		t.Fatalf("delivered %d with %d sessions at once, want 6 with 2", len(server.got), server.peak)
	}
}

func TestAPausedProviderWaits(t *testing.T) {
	server := newMX(t, nil)
	now := time.Now()
	pool, e, d := setup(t, server, localMX, &now)
	if _, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"ana@example.org"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO mta_pauses (mailbox, paused_at) VALUES ('other', now())`); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Once(t.Context()); n != 0 || err != nil {
		t.Fatalf("a paused provider's mail was claimed: %d %v", n, err)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM mta_pauses`); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Once(t.Context()); n != 1 {
		t.Fatal("the mail did not go after the resume")
	}
}

func TestABrokenHandshakeFallsBackToClearText(t *testing.T) {
	server := newMX(t, nil)
	server.badTLS = true
	now := time.Now()
	pool, e, d := setup(t, server, localMX, &now)
	queued, err := e.Enqueue(t.Context(), mta.Message{Raw: signedFrom(), To: []string{"ana@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state, _ := messageState(t, pool, queued[0].ID); state != "delivered" {
		t.Fatalf("after a broken handshake: %s", state)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.starts != 1 || len(server.got) != 1 {
		t.Errorf("%d STARTTLS and %d messages, want 1 and 1", server.starts, len(server.got))
	}
}
