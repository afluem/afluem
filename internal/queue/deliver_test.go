package queue_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/afluem/carrier/carriertest"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/mtasts/ststest"
	"github.com/afluem/afluem/internal/partitions"
	"github.com/afluem/afluem/internal/queue"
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
	// badTLS offers STARTTLS and breaks the handshake; tls offers it with
	// a self-signed certificate.
	badTLS bool
	tls    *tls.Config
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
			if m.badTLS || (m.tls != nil && !isTLS(c)) {
				say("250-STARTTLS")
			}
			say("250 8BITMIME")
		case up == "STARTTLS":
			m.mu.Lock()
			m.starts++
			m.mu.Unlock()
			say("220 2.0.0 go ahead")
			if m.tls == nil {
				_, _ = io.WriteString(c, "not a TLS record\r\n")
				return
			}
			tc := tls.Server(c, m.tls)
			if err := tc.Handshake(); err != nil {
				return
			}
			c, r = tc, bufio.NewReader(tc)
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

func isTLS(c net.Conn) bool {
	_, ok := c.(*tls.Conn)
	return ok
}

func selfSigned(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "mx.example.org"}, DNSNames: []string{"mx.example.org"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
}

type recorded struct {
	tls        *string
	code       *int32
	category   *string
	replyText  string
	mx, ip     string
	next       *time.Time
	transcript []queue.TranscriptLine
}

func sessions(t *testing.T, pool *pgxpool.Pool, id string) []recorded {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT s.tls, s.reply_code, s.reply_category, s.reply_text, s.mx, s.ip, s.next_attempt_at, s.transcript
		FROM mta_sessions s JOIN messages m ON m.id = s.message_id WHERE m.provider_message_id = $1 ORDER BY s.started_at, s.id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []recorded
	for rows.Next() {
		var r recorded
		var raw []byte
		if err := rows.Scan(&r.tls, &r.code, &r.category, &r.replyText, &r.mx, &r.ip, &r.next, &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &r.transcript); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func lines(tr []queue.TranscriptLine) string {
	var b strings.Builder
	for _, l := range tr {
		b.WriteString(l.From + " " + l.Text + "\n")
	}
	return b.String()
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

func (d dns) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	v, ok := d.addr[strings.TrimSuffix(host, ".")]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []netip.Addr
	for _, a := range v {
		addr, _ := netip.AddrFromSlice(a.IP)
		addr = addr.Unmap()
		if network == "ip" || (network == "ip4") == addr.Is4() {
			out = append(out, addr)
		}
	}
	return out, nil
}

// testNode is the delivery node of the tests: it owns the addresses
// sendingIP adds.
const testNode = "node-1"

func sendingIP(t *testing.T, pool *pgxpool.Pool, private string) {
	t.Helper()
	addNode(t, pool, testNode)
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state, node_id)
		SELECT id, 'eni-1', '203.0.113.10', $1, 'eipalloc-1', 'eipassoc-1', now(), now(), 'o1.mail.example.com', 'active', $2 FROM ip_pools WHERE name = 'default'`, private, testNode); err != nil {
		t.Fatal(err)
	}
}

// addNode records a live delivery node.
func addNode(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO mta_nodes (id, instance, started_at, seen_at) VALUES ($1, gen_random_uuid(), now(), now())
		ON CONFLICT (id) DO UPDATE SET seen_at = now()`, id); err != nil {
		t.Fatal(err)
	}
}

// elapse moves what the queue keeps d into the past, as if d went by on
// the database's clock, which claims compare due times and leases with.
func elapse(t *testing.T, pool *pgxpool.Pool, d time.Duration) {
	t.Helper()
	for _, sql := range []string{
		`UPDATE mta_queue SET next_attempt_at = next_attempt_at - make_interval(secs => $1), created_at = created_at - make_interval(secs => $1)`,
		`UPDATE mta_domain_holds SET since = since - make_interval(secs => $1), until = until - make_interval(secs => $1)`,
		`UPDATE mta_rate SET updated_at = updated_at - make_interval(secs => $1)`,
	} {
		if _, err := pool.Exec(t.Context(), sql, d.Seconds()); err != nil {
			t.Fatal(err)
		}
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
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: clock}
	d := &deliverer{Pool: pool, Node: testNode, Secrets: box, Resolver: resolver, Hostname: "mail.example.com", Port: server.port(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Interval: time.Second, Batch: 10, RetryBase: time.Minute, RetryMax: time.Minute, GiveUpAfter: time.Hour, Lease: time.Minute, Now: clock, Jitter: func() float64 { return 0.999 }, Destination: carriertest.AnyDestination}

	raw := strings.Replace(raw, "news@news.example.com", "news@example.com", 1)
	queued, err := e.Enqueue(t.Context(), queue.Message{Raw: []byte(raw), To: []string{"ana@example.org", "full@example.org", "gone@example.org", "x@nullmx.example", "y@nowhere.example", "z@bare.example"}})
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]string{}
	for _, q := range queued {
		id[q.Recipient] = q.ID
	}

	if n, err := d.Once(t.Context()); err != nil || n != 0 {
		t.Fatalf("the node claimed %d rows of a pool where it owns no ready address: %v", n, err)
	}
	if state, _ := messageState(t, pool, id["ana@example.org"]); state != "accepted" {
		t.Errorf("waiting for an address counted as %s", state)
	}

	sendingIP(t, pool, "127.0.0.1")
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
	elapse(t, pool, 2*time.Minute)
	if n, _ := d.Once(t.Context()); n != 1 {
		t.Errorf("the deferred row was not tried again after its retry: %d", n)
	}
	var attempts int
	if err := pool.QueryRow(t.Context(), `SELECT attempts FROM mta_queue WHERE recipient = 'full@example.org'`).Scan(&attempts); err != nil || attempts != 2 {
		t.Errorf("attempts %d, want 2", attempts)
	}

}

func setup(t *testing.T, server *mx, resolver dns, now *time.Time) (*pgxpool.Pool, *queue.Enqueuer, *deliverer) {
	t.Helper()
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	sendingIP(t, pool, "127.0.0.1")
	if err := partitions.Ensure(t.Context(), pool, *now, partitions.All...); err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return *now }
	return pool, &queue.Enqueuer{Pool: pool, Secrets: box, Now: clock}, &deliverer{
		Pool: pool, Node: testNode, Secrets: box, Resolver: resolver, Hostname: "mail.example.com", Port: server.port(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Interval: time.Second, Batch: 10,
		RetryBase: time.Minute, RetryMax: time.Hour, GiveUpAfter: 3 * time.Hour, Lease: time.Minute, Now: clock,
		Jitter: func() float64 { return 0.999 }, Destination: carriertest.AnyDestination,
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
	queued, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"full@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	next := func() time.Duration {
		t.Helper()
		var wait float64
		if err := pool.QueryRow(t.Context(), `SELECT extract(epoch FROM next_attempt_at - now()) FROM mta_queue WHERE id = $1`, queued[0].ID).Scan(&wait); err != nil {
			t.Fatal(err)
		}
		return time.Duration(wait * float64(time.Second)).Round(time.Second)
	}
	var waits []time.Duration
	for range 3 {
		if n, err := d.Once(t.Context()); n != 1 || err != nil {
			t.Fatalf("pass: %d %v", n, err)
		}
		w := next()
		waits = append(waits, w)
		elapse(t, pool, w)
	}
	if waits[0] != time.Minute || waits[1] != 2*time.Minute || waits[2] != 4*time.Minute {
		t.Fatalf("waits %v, want 1m, 2m and 4m", waits)
	}

	elapse(t, pool, 3*time.Hour)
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
	queued, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org"}})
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
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: to}); err != nil {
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
}

func TestAPausedProviderWaits(t *testing.T) {
	server := newMX(t, nil)
	now := time.Now()
	pool, e, d := setup(t, server, localMX, &now)
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org"}}); err != nil {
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
	queued, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org"}})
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
	if server.starts != 1 || len(server.got) != 1 {
		t.Errorf("%d STARTTLS and %d messages, want 1 and 1", server.starts, len(server.got))
	}
	server.mu.Unlock()
	got := sessions(t, pool, queued[0].ID)
	if len(got) != 2 {
		t.Fatalf("%d sessions, want the broken one and the clear-text one", len(got))
	}
	if got[0].tls != nil || got[0].code != nil || !strings.Contains(lines(got[0].transcript), "S TLS handshake failed") {
		t.Errorf("broken session: tls %v, code %v\n%s", got[0].tls, got[0].code, lines(got[0].transcript))
	}
	if got[1].tls != nil || got[1].code == nil || *got[1].code != 250 || strings.Contains(lines(got[1].transcript), "C STARTTLS") {
		t.Errorf("clear-text session: tls %v, code %v\n%s", got[1].tls, got[1].code, lines(got[1].transcript))
	}
}

func TestSessionsAreRecorded(t *testing.T) {
	server := newMX(t, map[string]string{"full@example.org": "452 4.2.2 FULL@example.org is over quota"})
	server.tls = selfSigned(t)
	now := time.Now()
	pool, e, d := setup(t, server, localMX, &now)
	queued, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org", "full@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, q := range queued {
		ids[q.Recipient] = q.ID
	}
	var bodies int
	if err := pool.QueryRow(t.Context(), `SELECT count(DISTINCT body_id) FROM mta_queue`).Scan(&bodies); err != nil || bodies != 1 {
		t.Fatalf("%d bodies for one message to two recipients, want 1: %v", bodies, err)
	}
	if n, err := d.Once(t.Context()); err != nil || n != 2 {
		t.Fatalf("one pass took %d of the 2 recipients: %v", n, err)
	}

	ok := sessions(t, pool, ids["ana@example.org"])
	if len(ok) != 1 {
		t.Fatalf("%d sessions for a delivered message, want 1", len(ok))
	}
	s := ok[0]
	if s.tls == nil || *s.tls != "TLS 1.3" || s.code == nil || *s.code != 250 || s.next != nil {
		t.Errorf("delivered session: tls %v, code %v, next %v", s.tls, s.code, s.next)
	}
	if !strings.HasPrefix(s.mx, "mxa.example.org:") || s.ip != "203.0.113.10" || !strings.HasPrefix(s.replyText, "250 ") {
		t.Errorf("delivered session: mx %q, ip %q, reply %q", s.mx, s.ip, s.replyText)
	}
	tr := lines(s.transcript)
	for _, want := range []string{"C connect 203.0.113.10 -> 127.0.0.1:", "C EHLO o1.mail.example.com", "C STARTTLS", "S TLS 1.3 ", "certificate not verified", "C RCPT TO:<ana@example.org>", "C <message, ", "S 250 2.0.0 ok queued as Q1"} {
		if !strings.Contains(tr, want) {
			t.Errorf("transcript lacks %q:\n%s", want, tr)
		}
	}

	full := sessions(t, pool, ids["full@example.org"])
	if len(full) != 1 {
		t.Fatalf("%d sessions for a deferred message, want 1", len(full))
	}
	s = full[0]
	if s.code == nil || *s.code != 452 || s.category == nil || s.next == nil || !s.next.After(now) {
		t.Errorf("deferred session: code %v, category %v, next %v", s.code, s.category, s.next)
	}
	if s.replyText != "452 4.2.2 <recipient> is over quota" {
		t.Errorf("reply %q, want the address hidden", s.replyText)
	}
	tr = lines(s.transcript)
	if !strings.Contains(tr, "S 452 4.2.2 <recipient> is over quota") || !strings.Contains(tr, "C RCPT TO:<full@example.org>") {
		t.Errorf("transcript:\n%s", tr)
	}

	var mailbox string
	var delivered, deferred, returned int
	if err := pool.QueryRow(t.Context(), `SELECT mailbox, sum(delivered)::int, sum(deferred)::int, sum(returned)::int FROM ip_rollups GROUP BY mailbox`).Scan(&mailbox, &delivered, &deferred, &returned); err != nil {
		t.Fatalf("the rollup of the address and provider: %v", err)
	}
	if mailbox != "other" || delivered != 1 || deferred != 1 || returned != 0 {
		t.Errorf("rollup %s %d %d %d, want other 1 1 0", mailbox, delivered, deferred, returned)
	}
}

func TestAWarmingAddressStopsAtItsDailyLimit(t *testing.T) {
	server := newMX(t, nil)
	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	pool, e, d := setup(t, server, localMX, &now)
	d.Warmup = ips.Warmup{1, 5}
	if _, err := pool.Exec(t.Context(), `UPDATE ips SET state = 'warming', warmup_started_at = $1`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"a@example.org", "b@example.org"}}); err != nil {
		t.Fatal(err)
	}
	if n, err := d.Once(t.Context()); n != 1 || err != nil {
		t.Fatalf("pass: %d %v, want 1: the claim puts back the message over the limit", n, err)
	}
	count := func(query string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(t.Context(), query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	var wait float64
	var note string
	if err := pool.QueryRow(t.Context(), `SELECT extract(epoch FROM next_attempt_at - now()), last_error FROM mta_queue`).Scan(&wait, &note); err != nil {
		t.Fatalf("the message over the limit did not wait in the queue: %v", err)
	}
	if math.Abs(wait-(9*time.Hour).Seconds()) > 2 || !strings.HasPrefix(note, "route: ") || !strings.Contains(note, "warm-up limit") {
		t.Fatalf("waits %.0fs, want the 9 hours to the next UTC day: %q", wait, note)
	}
	if got := count(`SELECT count(*) FROM delivery_events WHERE type = 'deferred'`); got != 0 {
		t.Errorf("%d deferred events for a message the warm-up held", got)
	}
	if got := count(`SELECT coalesce(sum(sent), 0) FROM ip_sends`); got != 1 {
		t.Errorf("%d attempts counted, want 1", got)
	}

	now = time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	elapse(t, pool, 9*time.Hour)
	if n, _ := d.Once(t.Context()); n != 1 {
		t.Fatal("the held message was not tried on the next day")
	}
	if got := count(`SELECT count(*) FROM mta_queue`); got != 0 {
		t.Fatalf("%d rows left on the second day", got)
	}

	if _, err := pool.Exec(t.Context(), `UPDATE ips SET state = 'active'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"c@example.org", "d@example.org", "e@example.org", "f@example.org", "g@example.org", "h@example.org"}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Once(t.Context()); n != 6 {
		t.Fatal("the active address did not take the batch")
	}
	if left, sent := count(`SELECT count(*) FROM mta_queue`), count(`SELECT coalesce(sum(sent), 0) FROM ip_sends`); left != 0 || sent != 8 {
		t.Errorf("an active address left %d rows and counted %d attempts, want 0 and 8", left, sent)
	}
}

type policies struct{ p *mtasts.Policy }

func (p policies) Lookup(context.Context, string) (*mtasts.Policy, error) { return p.p, nil }

func TestAnEnforcedMTASTSPolicy(t *testing.T) {
	roots, valid := ststest.Certificate(t, "mxa.example.org", "mxb.example.org")
	enforce := &mtasts.Policy{ID: "one", Mode: mtasts.ModeEnforce, MX: []string{"*.example.org"}, MaxAge: time.Hour}
	deliver := func(t *testing.T, server *mx, p *mtasts.Policy) (string, []recorded) {
		t.Helper()
		now := time.Now()
		pool, e, d := setup(t, server, localMX, &now)
		d.Policies, d.RootCAs = policies{p}, roots
		queued, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Once(t.Context()); err != nil {
			t.Fatal(err)
		}
		state, _ := messageState(t, pool, queued[0].ID)
		if got := tlsResults(t, pool); len(got) != 0 {
			t.Errorf("counted without TLS reports: %v", got)
		}
		return state, sessions(t, pool, queued[0].ID)
	}

	t.Run("a valid certificate", func(t *testing.T) {
		server := newMX(t, nil)
		server.tls = valid
		state, got := deliver(t, server, enforce)
		if state != "delivered" || len(got) != 1 {
			t.Fatalf("%s, %d sessions", state, len(got))
		}
		text := lines(got[0].transcript)
		for _, want := range []string{"C MTA-STS policy one of example.org enforced", "certificate verified"} {
			if !strings.Contains(text, want) {
				t.Errorf("no %q in\n%s", want, text)
			}
		}
	})
	t.Run("a certificate it cannot verify", func(t *testing.T) {
		server := newMX(t, nil)
		server.tls = selfSigned(t)
		state, got := deliver(t, server, enforce)
		server.mu.Lock()
		defer server.mu.Unlock()
		if state != "deferred" || len(server.got) != 0 || len(got) != 2 {
			t.Fatalf("%s, %d messages, %d sessions: want deferred, none in clear text, one session per MX", state, len(server.got), len(got))
		}
	})
	t.Run("no STARTTLS", func(t *testing.T) {
		server := newMX(t, nil)
		state, _ := deliver(t, server, enforce)
		server.mu.Lock()
		defer server.mu.Unlock()
		if state != "deferred" || len(server.got) != 0 {
			t.Fatalf("%s, %d messages", state, len(server.got))
		}
	})
	t.Run("only the hosts the policy names", func(t *testing.T) {
		server := newMX(t, nil)
		server.tls = valid
		state, got := deliver(t, server, &mtasts.Policy{ID: "two", Mode: mtasts.ModeEnforce, MX: []string{"mxb.example.org"}})
		if state != "delivered" || len(got) != 1 || !strings.HasPrefix(got[0].mx, "mxb.example.org:") {
			t.Fatalf("%s, %d sessions %+v", state, len(got), got)
		}
	})
	t.Run("no host the policy names", func(t *testing.T) {
		server := newMX(t, nil)
		server.tls = valid
		now := time.Now()
		pool, e, d := setup(t, server, localMX, &now)
		d.Policies, d.RootCAs = policies{&mtasts.Policy{ID: "three", Mode: mtasts.ModeEnforce, MX: []string{"*.mail.example.org"}}}, roots
		queued, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Once(t.Context()); err != nil {
			t.Fatal(err)
		}
		var lastError string
		if err := pool.QueryRow(t.Context(), `SELECT COALESCE(reply_text, '') FROM delivery_events WHERE provider_message_id = $1 AND type = 'deferred'`, queued[0].ID).Scan(&lastError); err != nil {
			t.Fatal(err)
		}
		if state, _ := messageState(t, pool, queued[0].ID); state != "deferred" || !strings.Contains(lastError, "no mail host matches the enforced TLS policy: example.org names *.mail.example.org") {
			t.Fatalf("%s %q", state, lastError)
		}
		server.mu.Lock()
		defer server.mu.Unlock()
		if server.starts != 0 || len(server.got) != 0 {
			t.Errorf("connected: %d STARTTLS", server.starts)
		}
	})
	t.Run("testing mode", func(t *testing.T) {
		server := newMX(t, nil)
		server.tls = selfSigned(t)
		state, got := deliver(t, server, &mtasts.Policy{ID: "four", Mode: mtasts.ModeTesting, MX: []string{"other.example"}})
		if state != "delivered" || len(got) != 1 || strings.Contains(lines(got[0].transcript), "MTA-STS") {
			t.Fatalf("%s, %d sessions", state, len(got))
		}
	})
}

func tlsResults(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT domain, policy_type, policy_id, result, sending_ip, mx_host, sessions, day = (now() AT TIME ZONE 'UTC')::date
		FROM tlsrpt_results ORDER BY policy_type, result, mx_host`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var domain, typ, id, result, ip, host string
		var n int64
		var today bool
		if err := rows.Scan(&domain, &typ, &id, &result, &ip, &host, &n, &today); err != nil {
			t.Fatal(err)
		}
		if !today {
			t.Errorf("%s counted on another day", domain)
		}
		out = append(out, fmt.Sprintf("%s %s %s %q %s %s %d", domain, typ, id, result, ip, host, n))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTLSResultsAreCounted(t *testing.T) {
	roots, valid := ststest.Certificate(t, "mxa.example.org", "mxb.example.org")
	_, expired := ststest.CertificateUntil(t, time.Now().Add(-time.Hour), "mxa.example.org", "mxb.example.org")
	_, elsewhere := ststest.Certificate(t, "mx.other.example")
	test := func(mx ...string) *mtasts.Policy {
		return &mtasts.Policy{ID: "t1", Mode: mtasts.ModeTesting, MX: mx}
	}
	enforce := &mtasts.Policy{ID: "e1", Mode: mtasts.ModeEnforce, MX: []string{"*.example.org"}}
	for _, c := range []struct {
		name   string
		server func(*mx)
		policy *mtasts.Policy
		roots  bool
		want   []string
	}{
		{"TLS without a policy", func(m *mx) { m.tls = valid }, nil, true,
			[]string{`example.org no-policy-found  ""   1`}},
		{"TLS without a policy needs no valid certificate", func(m *mx) { m.tls = valid }, nil, false,
			[]string{`example.org no-policy-found  ""   1`}},
		{"no STARTTLS", func(*mx) {}, nil, true,
			[]string{`example.org no-policy-found  "starttls-not-supported" 203.0.113.10 mxa.example.org 1`}},
		{"a broken handshake, then clear text", func(m *mx) { m.badTLS = true }, nil, true,
			[]string{`example.org no-policy-found  "validation-failure" 203.0.113.10 mxa.example.org 1`}},
		{"a busy greeting is no TLS result", func(m *mx) { m.tls, m.busy = valid, 1 }, nil, true,
			[]string{`example.org no-policy-found  ""   1`}},
		{"testing, valid", func(m *mx) { m.tls = valid }, test("*.example.org"), true,
			[]string{`example.org sts t1 ""   1`}},
		{"testing, untrusted", func(m *mx) { m.tls = valid }, test("*.example.org"), false,
			[]string{`example.org sts t1 "certificate-not-trusted" 203.0.113.10 mxa.example.org 1`}},
		{"testing, expired", func(m *mx) { m.tls = expired }, test("*.example.org"), true,
			[]string{`example.org sts t1 "certificate-expired" 203.0.113.10 mxa.example.org 1`}},
		{"testing, another name", func(m *mx) { m.tls = elsewhere }, test("*.example.org"), false,
			[]string{`example.org sts t1 "certificate-host-mismatch" 203.0.113.10 mxa.example.org 1`}},
		{"testing, an MX the policy does not name", func(m *mx) { m.tls = valid }, test("mx.other.example"), true,
			[]string{`example.org sts t1 "validation-failure" 203.0.113.10 mxa.example.org 1`}},
		{"enforce, untrusted", func(m *mx) { m.tls = valid }, enforce, false, []string{
			`example.org sts e1 "certificate-not-trusted" 203.0.113.10 mxa.example.org 1`,
			`example.org sts e1 "certificate-not-trusted" 203.0.113.10 mxb.example.org 1`,
		}},
		{"enforce, valid", func(m *mx) { m.tls = valid }, enforce, true,
			[]string{`example.org sts e1 ""   1`}},
		{"a policy in mode none is no policy", func(m *mx) { m.tls = valid }, &mtasts.Policy{ID: "n1", Mode: mtasts.ModeNone}, false,
			[]string{`example.org no-policy-found  ""   1`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			server := newMX(t, nil)
			c.server(server)
			now := time.Now()
			pool, e, d := setup(t, server, dns{
				mx:   map[string][]*net.MX{"example.org": {{Host: "mxa.example.org", Pref: 5}, {Host: "mxb.example.org", Pref: 10}}},
				addr: localMX.addr,
			}, &now)
			d.RootCAs, d.TLSReports = x509.NewCertPool(), true
			if c.roots {
				d.RootCAs = roots
			}
			if c.policy != nil {
				d.Policies = policies{c.policy}
			}
			if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@Example.org"}}); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Once(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := tlsResults(t, pool); !slices.Equal(got, c.want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}
}

type rollupRow struct {
	sourceType, sourceID, pool      string
	sent, delivered, tls, attempts1 int64
}

func deliveryRollups(t *testing.T, pool *pgxpool.Pool) []rollupRow {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT source_type, source_id, ip_pool, sum(sent)::bigint, sum(delivered)::bigint, sum(delivered_tls)::bigint, sum(attempts_1)::bigint
		FROM delivery_rollups GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []rollupRow
	for rows.Next() {
		var r rollupRow
		if err := rows.Scan(&r.sourceType, &r.sourceID, &r.pool, &r.sent, &r.delivered, &r.tls, &r.attempts1); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestRollupsSplitBySourceAndPoolAndCountTLSAndAttempts(t *testing.T) {
	deliverOne := func(t *testing.T, withTLS bool, origin queue.Origin) ([]rollupRow, string) {
		t.Helper()
		now := time.Now()
		server := newMX(t, nil)
		if withTLS {
			server.tls = selfSigned(t)
		}
		pool, e, d := setup(t, server, localMX, &now)
		var defaultPool string
		if err := pool.QueryRow(t.Context(), `SELECT id::text FROM ip_pools WHERE name = 'default'`).Scan(&defaultPool); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org"}, Origin: origin}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Once(t.Context()); err != nil {
			t.Fatal(err)
		}
		return deliveryRollups(t, pool), defaultPool
	}
	t.Run("over TLS from a source", func(t *testing.T) {
		got, pool := deliverOne(t, true, queue.Origin{Type: "api_key", ID: "key_1"})
		want := []rollupRow{{sourceType: "api_key", sourceID: "key_1", pool: pool, sent: 1, delivered: 1, tls: 1, attempts1: 1}}
		if !slices.Equal(got, want) {
			t.Errorf("rollups %+v\nwant    %+v", got, want)
		}
	})
	t.Run("in clear text without a source", func(t *testing.T) {
		got, pool := deliverOne(t, false, queue.Origin{})
		want := []rollupRow{{pool: pool, sent: 1, delivered: 1, tls: 0, attempts1: 1}}
		if !slices.Equal(got, want) {
			t.Errorf("rollups %+v\nwant    %+v", got, want)
		}
	})
}
