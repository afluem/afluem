package inbound_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/arf/arftest"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/dmarc/dmarctest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/handoff"
	"github.com/afluem/afluem/internal/inbound"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/listeners/beat"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/tlsrpt"
)

func TestReturnPath(t *testing.T) {
	id := uuid.New()
	for addr, want := range map[string]bool{
		"b+" + id.String() + "@bounce.example.com":                              true,
		"B+" + strings.ToUpper(id.String()) + "@Bounce.Example.com":             true,
		"b+" + id.String() + "@example.com":                                     false,
		"b+" + id.String() + "@bounce.":                                         false,
		"x+" + id.String() + "@bounce.example.com":                              false,
		"b+" + strings.ReplaceAll(id.String(), "-", "") + "@bounce.example.com": false,
		"b+nope@bounce.example.com":                                             false,
		"dmarc@mail.example.com":                                                false,
	} {
		got, domain, ok := inbound.ReturnPath(addr)
		if ok != want || (ok && (got != id || domain != "example.com")) {
			t.Errorf("ReturnPath(%q) = %v %q %v", addr, got, domain, ok)
		}
	}
}

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	addr string
}

func start(t *testing.T) *fixture {
	t.Helper()
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	s := &inbound.Server{
		Port: &handoff.Store{Pool: pool, Hostname: "mail.example.com", Now: time.Now}, Hostname: "mail.example.com", Log: log,
		Listening: func(ctx context.Context, l net.Listener) {
			beat.Beat(ctx, pool, l, inbound.Listener, time.Minute, time.Now, log)
		},
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(t.Context(), l) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return &fixture{t: t, pool: pool, addr: l.Addr().String()}
}

func (f *fixture) enqueue(to ...string) []queue.Queued {
	f.t.Helper()
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	e := &queue.Enqueuer{Pool: f.pool, Secrets: box, Now: time.Now}
	q, err := e.Enqueue(f.t.Context(), queue.Message{Raw: []byte("From: billing@example.com\r\nTo: " + to[0] + "\r\nSubject: Invoice\r\n\r\nHi.\r\n"), To: to, Origin: queue.Origin{Type: "test", ID: "test"}})
	if err != nil {
		f.t.Fatal(err)
	}
	return q
}

func (f *fixture) delivered(q queue.Queued) {
	f.t.Helper()
	var conn string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT connection_id::text FROM messages WHERE id = $1`, q.MessageID).Scan(&conn); err != nil {
		f.t.Fatal(err)
	}
	id := q.ID
	err := pgx.BeginFunc(f.t.Context(), f.pool, func(tx pgx.Tx) error {
		_, err := ingest.StoreIn(f.t.Context(), tx, delivery.Event{
			Key: "delivered:" + id, Source: queue.Source, ConnectionID: conn, At: time.Now(),
			ProviderMessageID: id, MessageID: id, Recipient: q.Recipient, Type: delivery.TypeDelivered, Reply: delivery.Reply{Code: 250},
		})
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) dial() *smtp.Client {
	f.t.Helper()
	c, err := smtp.Dial(f.addr)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = c.Close() })
	return c
}

func code(err error) int {
	var e *smtp.SMTPError
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}

func (f *fixture) send(to, body string) error {
	f.t.Helper()
	c := f.dial()
	if err := c.Mail("", nil); err != nil {
		return err
	}
	if err := c.Rcpt(to, nil); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))); err != nil {
		return err
	}
	return w.Close()
}

func dsn(rcpt, action, status, diagnostic string) string {
	return `From: MAILER-DAEMON@mx.example.org
To: postmaster
Subject: Undelivered Mail Returned to Sender
MIME-Version: 1.0
Content-Type: multipart/report; report-type=delivery-status; boundary="B"

--B
Content-Type: text/plain

The mail system could not deliver your message.

--B
Content-Type: message/delivery-status

Reporting-MTA: dns; mx.example.org

Final-Recipient: rfc822; ` + rcpt + `
Action: ` + action + `
Status: ` + status + `
Remote-MTA: dns; store.example.org
Diagnostic-Code: smtp; ` + diagnostic + `

--B--
`
}

func (f *fixture) message(q queue.Queued) (state string, reply int, enhanced string) {
	f.t.Helper()
	var r *int32
	var e *string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT state, last_reply_code, last_reply_enhanced FROM messages WHERE id = $1`, q.MessageID).Scan(&state, &r, &e); err != nil {
		f.t.Fatal(err)
	}
	if r != nil {
		reply = int(*r)
	}
	if e != nil {
		enhanced = *e
	}
	return state, reply, enhanced
}

func returnPath(q queue.Queued) string { return "b+" + q.ID + "@bounce.example.com" }

func TestInboundStoresAsyncBounces(t *testing.T) {
	f := start(t)
	c := f.dial()
	if err := c.Noop(); err != nil {
		t.Fatal(err)
	}
	var port int32
	var tls, auth string
	var max int64
	if err := f.pool.QueryRow(t.Context(), `SELECT port, tls, auth, max_message_bytes FROM listeners WHERE name = 'smtp'`).Scan(&port, &tls, &auth, &max); err != nil {
		t.Fatalf("no heartbeat: %v", err)
	}
	if _, p, _ := net.SplitHostPort(f.addr); p != strconv.Itoa(int(port)) || tls != "starttls_optional" || auth != "none" || max != inbound.MaxMessageBytes {
		t.Fatalf("listener %d %s %s %d", port, tls, auth, max)
	}

	q := f.enqueue("ana@example.org", "bob@example.org", "eve@example.org")
	ana, bob, eve := q[0], q[1], q[2]
	f.delivered(ana)
	f.delivered(bob)

	if err := c.Mail("", nil); err != nil {
		t.Fatal(err)
	}
	for _, rcpt := range []string{
		"dmarc@example.com",
		"postmaster@example.com",
		"b+" + uuid.NewString() + "@bounce.example.com",
		"b+" + ana.ID + "@bounce.other.example",
	} {
		if n := code(c.Rcpt(rcpt, nil)); n != 550 {
			t.Errorf("RCPT %s: %d", rcpt, n)
		}
	}

	hard := dsn("ana@example.org", "failed", "5.1.1", "550 5.1.1 <ana@example.org>: Recipient address rejected: User unknown")
	hard = strings.Replace(hard, "--B--\n", "--B\nContent-Type: message/rfc822\n\nSubject: Receipt\n\n"+strings.Repeat(strings.Repeat("x", 76)+"\n", 2*inbound.MaxNotificationBytes/77)+"\n--B--\n", 1)
	for range 2 {
		if err := f.send(returnPath(ana), hard); err != nil {
			t.Fatal(err)
		}
	}
	if state, reply, enhanced := f.message(ana); state != "bounced" || reply != 550 || enhanced != "5.1.1" {
		t.Fatalf("ana after the DSN: %s %d %s", state, reply, enhanced)
	}
	var events int
	var text string
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*), max(reply_text) FROM delivery_events WHERE provider_message_id = $1 AND type = 'bounced'`, ana.ID).Scan(&events, &text); err != nil {
		t.Fatal(err)
	}
	if events != 1 || !strings.Contains(text, "User unknown") {
		t.Fatalf("bounce events %d %q", events, text)
	}
	var reason, source string
	if err := f.pool.QueryRow(t.Context(), `SELECT reason, source FROM suppression_records WHERE recipient = 'ana@example.org' AND revoked_at IS NULL`).Scan(&reason, &source); err != nil || reason != "hard_bounce" || source != "dsn:5.1.1" {
		t.Fatalf("suppression %q %q %v", reason, source, err)
	}

	if err := f.send(returnPath(bob), dsn("bob@example.org", "delayed", "4.2.2", "452 4.2.2 Mailbox full")); err != nil {
		t.Fatal(err)
	}
	if err := f.send(returnPath(bob), "From: bob@example.org\nSubject: Out of office\n\nBack on Monday.\n"); err != nil {
		t.Fatalf("an automatic reply: %v", err)
	}
	if state, _, _ := f.message(bob); state != "delivered" {
		t.Fatalf("bob after a delay and an automatic reply: %s", state)
	}

	if err := f.send(returnPath(eve), dsn("someone-else@example.net", "failed", "5.2.2", "552 Mailbox full")); err != nil {
		t.Fatal(err)
	}
	if state, reply, enhanced := f.message(eve); state != "bounced" || reply != 552 || enhanced != "5.2.2" {
		t.Fatalf("eve, a DSN about one address under another name: %s %d %s", state, reply, enhanced)
	}
	var suppressed int
	_ = f.pool.QueryRow(t.Context(), `SELECT count(*) FROM suppression_records WHERE recipient = 'eve@example.org'`).Scan(&suppressed)
	if suppressed != 0 {
		t.Fatal("a mailbox_full bounce suppressed eve")
	}
}

func TestInboundStoresDMARCReports(t *testing.T) {
	f := start(t)
	end := time.Now().UTC().Truncate(time.Hour)
	ours := dmarctest.XML("google.com", "g-1", "example.com", end,
		dmarctest.Row{IP: "203.0.113.7", HeaderFrom: "example.com", Disposition: "none", DKIM: "pass", SPF: "pass", Count: 40},
		dmarctest.Row{IP: "198.51.100.9", HeaderFrom: "example.com", Disposition: "reject", DKIM: "fail", SPF: "fail", Count: 2})
	report := dmarctest.Message("dmarc@mail.example.com", "application/gzip", "google.com!example.com.xml.gz", dmarctest.Gzip(ours))
	for range 2 {
		if err := f.send("DMARC@Mail.Example.com", report); err != nil {
			t.Fatal(err)
		}
	}
	other := dmarctest.Message("dmarc@mail.example.com", "application/zip", "r.zip", dmarctest.Zip("r.xml", dmarctest.XML("yahoo.com", "y-1", "elsewhere.example", end,
		dmarctest.Row{IP: "192.0.2.1", HeaderFrom: "elsewhere.example", Disposition: "none", DKIM: "pass", SPF: "pass", Count: 5})))
	if err := f.send("dmarc@mail.example.com", other); err != nil {
		t.Fatal(err)
	}
	if err := f.send("dmarc@mail.example.com", "From: a@b.example\nSubject: hi\n\nNot a report.\n"); err != nil {
		t.Fatalf("a message without a report: %v", err)
	}
	var reports, records, messages int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(DISTINCT r.id), count(x.*), COALESCE(sum(x.count), 0) FROM dmarc_reports r LEFT JOIN dmarc_records x ON x.report_id = r.id`).Scan(&reports, &records, &messages); err != nil {
		t.Fatal(err)
	}
	if reports != 1 || records != 2 || messages != 42 {
		t.Fatalf("stored %d reports, %d records, %d messages", reports, records, messages)
	}
	c := f.dial()
	if err := c.Mail("", nil); err != nil {
		t.Fatal(err)
	}
	if n := code(c.Rcpt("dmarc@example.com", nil)); n != 550 {
		t.Fatalf("dmarc@ of another name: %d", n)
	}
}

func TestInboundStoresTLSReports(t *testing.T) {
	f := start(t)
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	r := tlsrpt.Report{
		OrganizationName: "google.com", ReportID: "g-1",
		DateRange: tlsrpt.DateRange{Start: day, End: day.Add(24*time.Hour - time.Second)},
		Policies: []tlsrpt.PolicyResult{
			{Policy: tlsrpt.Policy{Type: "sts", Domain: "bounce.example.com"}, Summary: tlsrpt.Summary{Successful: 12, Failed: 1}},
			{Policy: tlsrpt.Policy{Type: "sts", Domain: "elsewhere.example"}, Summary: tlsrpt.Summary{Successful: 5}},
		},
	}
	body, err := tlsrpt.Gzip(r)
	if err != nil {
		t.Fatal(err)
	}
	msg := string(tlsrpt.Message(r, "bounce.example.com", "noreply@google.com", []string{"tlsrpt@mail.example.com"}, body, time.Now()))
	for range 2 {
		if err := f.send("TLSRPT@Mail.Example.com", msg); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.send("tlsrpt@mail.example.com", "From: a@b.example\nSubject: hi\n\nNot a report.\n"); err != nil {
		t.Fatalf("a message without a report: %v", err)
	}
	var reports, policies, ok int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(DISTINCT r.id), count(p.*), COALESCE(sum(p.successful), 0) FROM tlsrpt_received r LEFT JOIN tlsrpt_received_policies p ON p.report_id = r.id`).Scan(&reports, &policies, &ok); err != nil {
		t.Fatal(err)
	}
	if reports != 1 || policies != 1 || ok != 12 {
		t.Fatalf("stored %d reports, %d policies, %d sessions", reports, policies, ok)
	}
	c := f.dial()
	if err := c.Mail("", nil); err != nil {
		t.Fatal(err)
	}
	if n := code(c.Rcpt("tlsrpt@example.com", nil)); n != 550 {
		t.Fatalf("tlsrpt@ of another name: %d", n)
	}
}

func TestInboundStoresComplaints(t *testing.T) {
	f := start(t)
	q := f.enqueue("ana@example.org", "bob@example.org", "eve@example.org")
	ana, bob, eve := q[0], q[1], q[2]
	for _, m := range q {
		f.delivered(m)
	}

	if err := f.send("FBL@mail.example.com", arftest.Report("abuse", "", "", returnPath(ana))); err != nil {
		t.Fatalf("a report to the feedback address: %v", err)
	}
	if err := f.send(returnPath(bob), arftest.Report("abuse", "", "", "")); err != nil {
		t.Fatalf("a report to the return path: %v", err)
	}
	for _, m := range []queue.Queued{ana, bob} {
		if state, _, _ := f.message(m); state != "complained" {
			t.Errorf("%s: %s", m.Recipient, state)
		}
		var reason, source string
		if err := f.pool.QueryRow(t.Context(), `SELECT reason, source FROM suppression_records WHERE recipient = $1 AND revoked_at IS NULL`, m.Recipient).Scan(&reason, &source); err != nil || reason != "complaint" || source != "fbl:abuse" {
			t.Errorf("%s suppression %q %q %v", m.Recipient, reason, source, err)
		}
	}

	if err := f.send("fbl@mail.example.com", arftest.Report("abuse", returnPath(ana), "", "")); err != nil {
		t.Fatal(err)
	}
	var events int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM delivery_events WHERE type = 'complained'`).Scan(&events); err != nil || events != 2 {
		t.Errorf("a second report about ana: %d complaints %v", events, err)
	}

	for name, body := range map[string]string{
		"another domain":    arftest.Report("abuse", "", "", "b+"+eve.ID+"@bounce.example.net"),
		"an unknown return": arftest.Report("abuse", "", "", "b+"+uuid.NewString()+"@bounce.example.com"),
		"no return path":    arftest.Report("abuse", "", "", ""),
		"not a report":      "From: a@example.org\nSubject: Hi\n\nHello.\n",
	} {
		if err := f.send("fbl@mail.example.com", body); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if state, _, _ := f.message(eve); state != "delivered" {
		t.Errorf("eve: %s", state)
	}
	if err := f.send("fbl@example.com", arftest.Report("abuse", "", "", returnPath(eve))); code(err) != 550 {
		t.Errorf("fbl at another host: %v", err)
	}
}
