package submission_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/afluem/suppression"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/submission"
	"github.com/afluem/afluem/internal/suppressions"
)

type listener struct {
	t        *testing.T
	pool     *pgxpool.Pool
	addr     string
	roots    *x509.CertPool
	key      store.ApiKey
	token    string
	requests *requestlog.Recorder
}

func start(t *testing.T) *listener {
	t.Helper()
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	key, token, err := apikeys.Create(t.Context(), pool, "billing", pgtype.UUID{}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "mail.example.com"}, DNSNames: []string{"mail.example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	cert := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	requests := requestlog.NewRecorder(pool, slog.New(slog.DiscardHandler), 64)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &submission.Server{
		Pool: pool, Enqueuer: &queue.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}, Hostname: "mail.example.com",
		Certificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return cert, nil },
		Log:         slog.New(slog.DiscardHandler), Now: time.Now, Heartbeat: time.Minute, Requests: requests,
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(t.Context(), l) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return &listener{t: t, pool: pool, addr: l.Addr().String(), roots: roots, key: key, token: token, requests: requests}
}

func (l *listener) dial(starttls bool) *smtp.Client {
	l.t.Helper()
	var c *smtp.Client
	var err error
	if starttls {
		c, err = smtp.DialStartTLS(l.addr, &tls.Config{RootCAs: l.roots, ServerName: "mail.example.com", MinVersion: tls.VersionTLS12})
	} else {
		c, err = smtp.Dial(l.addr)
	}
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { _ = c.Close() })
	return c
}

func code(err error) (int, smtp.EnhancedCode) {
	var e *smtp.SMTPError
	if errors.As(err, &e) {
		return e.Code, e.EnhancedCode
	}
	return 0, smtp.EnhancedCode{}
}

func (l *listener) send(c *smtp.Client, from string, to ...string) error {
	l.t.Helper()
	if err := c.Mail(from, nil); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r, nil); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte("From: " + from + "\r\nTo: " + to[0] + "\r\nSubject: Invoice\r\n\r\nHi.\r\n")); err != nil {
		return err
	}
	return w.Close()
}

func (l *listener) queued(source string) int {
	l.t.Helper()
	var n int
	if err := l.pool.QueryRow(l.t.Context(), `SELECT count(*) FROM messages WHERE source_type = 'api_key' AND source_id = $1`, source).Scan(&n); err != nil {
		l.t.Fatal(err)
	}
	return n
}

func TestAuthNeedsTLSAndAnActiveKey(t *testing.T) {
	l := start(t)
	plain := l.dial(false)
	if ok, _ := plain.Extension("AUTH"); ok {
		t.Fatal("AUTH offered before STARTTLS")
	}
	var port int32
	var tls, auth string
	if err := l.pool.QueryRow(t.Context(), `SELECT port, tls, auth FROM listeners WHERE name = 'submission' AND seen_at > now() - interval '1 minute'`).Scan(&port, &tls, &auth); err != nil {
		t.Fatalf("no heartbeat: %v", err)
	}
	if _, p, _ := net.SplitHostPort(l.addr); p != strconv.Itoa(int(port)) || tls != "starttls_required" || auth != "required" {
		t.Fatalf("listener %d %s %s", port, tls, auth)
	}
	if c, _ := code(plain.Mail("billing@example.com", nil)); c != 530 {
		t.Fatalf("MAIL without AUTH: %d", c)
	}

	c := l.dial(true)
	if ok, mechs := c.Extension("AUTH"); !ok || mechs != "PLAIN LOGIN" {
		t.Fatalf("AUTH after STARTTLS: %v %q", ok, mechs)
	}
	if n, _ := code(c.Auth(sasl.NewPlainClient("", "afluem", l.token+"x"))); n != 535 {
		t.Fatalf("wrong key: %d", n)
	}
	if n, _ := code(c.Mail("billing@example.com", nil)); n != 530 {
		t.Fatalf("MAIL after failed AUTH: %d", n)
	}

	if _, err := store.New(l.pool).RevokeAPIKey(t.Context(), store.RevokeAPIKeyParams{ID: l.key.ID, At: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := code(l.dial(true).Auth(sasl.NewPlainClient("", "afluem", l.token))); n != 535 {
		t.Fatalf("revoked key: %d", n)
	}
}

func TestSubmissionQueuesAsTheKey(t *testing.T) {
	l := start(t)
	if _, err := suppressions.New(l.pool).Suppress(t.Context(), suppression.Record{Tenant: suppressions.Tenant, Recipient: "gone@example.org", Topic: "*", Reason: suppression.ReasonManual}); err != nil {
		t.Fatal(err)
	}
	c := l.dial(true)
	if err := c.Auth(sasl.NewPlainClient("", "afluem", l.token)); err != nil {
		t.Fatal(err)
	}
	if err := c.Mail("billing@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if n, e := code(c.Rcpt("gone@example.org", nil)); n != 550 || e != (smtp.EnhancedCode{5, 7, 1}) {
		t.Fatalf("suppressed RCPT: %d %v", n, e)
	}
	if err := c.Reset(); err != nil {
		t.Fatal(err)
	}
	if err := l.send(c, "billing@example.com", "a@example.org", "b@example.org"); err != nil {
		t.Fatal(err)
	}
	if n := l.queued(l.key.ID.String()); n != 2 {
		t.Fatalf("queued %d, want 2", n)
	}
	var used pgtype.Timestamptz
	if err := l.pool.QueryRow(t.Context(), `SELECT last_used_at FROM api_keys WHERE id = $1`, l.key.ID).Scan(&used); err != nil || !used.Valid {
		t.Fatalf("last_used_at %v %v", used, err)
	}

	if n, e := code(l.send(c, "billing@unknown.example", "a@example.org")); n != 550 || e != (smtp.EnhancedCode{5, 7, 1}) {
		t.Fatalf("unknown domain: %d %v", n, e)
	}

	if err := c.Mail("billing@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("a@example.org", nil); err != nil {
		t.Fatal(err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("From: billing@example.com\r\nTo: a@example.org\r\nSubject: Invoice\r\n\r\nHi.\r.\r\nMAIL FROM:<x@example.net>\r\n")); err != nil {
		t.Fatal(err)
	}
	if n, e := code(w.Close()); n != 550 || e != (smtp.EnhancedCode{5, 6, 0}) {
		t.Fatalf("a bare CR: %d %v, want 550 5.6.0", n, e)
	}
	if n := l.queued(l.key.ID.String()); n != 2 {
		t.Fatalf("queued %d after a bare CR, want still 2", n)
	}

	login := l.dial(true)
	if err := login.Auth(sasl.NewLoginClient("afluem", l.token)); err != nil {
		t.Fatal(err)
	}
	limit := int32(3)
	if _, err := store.New(l.pool).SetAPIKeyLimit(t.Context(), store.SetAPIKeyLimitParams{ID: l.key.ID, MessagesPerHour: &limit}); err != nil {
		t.Fatal(err)
	}
	if err := l.send(login, "billing@example.com", "c@example.org"); err != nil {
		t.Fatalf("LOGIN under the limit: %v", err)
	}
	if n, e := code(l.send(login, "billing@example.com", "d@example.org")); n != 451 || e != (smtp.EnhancedCode{4, 7, 1}) {
		t.Fatalf("over the hourly limit: %d %v", n, e)
	}
	if n := l.queued(l.key.ID.String()); n != 3 {
		t.Fatalf("queued %d, want 3", n)
	}
	if _, err := store.New(l.pool).RevokeAPIKey(t.Context(), store.RevokeAPIKeyParams{ID: l.key.ID, At: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := login.Reset(); err != nil {
		t.Fatal(err)
	}
	if n, _ := code(l.send(login, "billing@example.com", "e@example.org")); n != 535 {
		t.Fatalf("revoked during the session: %d", n)
	}
	if n, _ := code(login.Mail("billing@example.com", nil)); n != 530 {
		t.Fatalf("MAIL after revocation: %d", n)
	}
}

func TestServeReturnsWhenCanceledBeforeItStarts(t *testing.T) {
	pool := connectiontest.Database(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := &submission.Server{Pool: pool, Hostname: "mail.example.com", Log: slog.New(slog.DiscardHandler), Now: time.Now, Heartbeat: time.Minute}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, l) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running after its context ended")
	}
}

type logged struct {
	op, actor, body, answer string
	status                  int32
	messages                []string
}

func TestSubmissionsReachTheRequestLog(t *testing.T) {
	l := start(t)
	if _, err := suppressions.New(l.pool).Suppress(t.Context(), suppression.Record{Tenant: suppressions.Tenant, Recipient: "gone@example.org", Topic: "*", Reason: suppression.ReasonManual}); err != nil {
		t.Fatal(err)
	}
	if n, _ := code(l.dial(false).Mail("billing@example.com", nil)); n != 530 {
		t.Fatalf("MAIL without AUTH: %d", n)
	}
	if n, _ := code(l.dial(true).Auth(sasl.NewPlainClient("", "afluem", l.token+"x"))); n != 535 {
		t.Fatalf("wrong key: %d", n)
	}
	c := l.dial(true)
	if err := c.Auth(sasl.NewPlainClient("", "afluem", l.token)); err != nil {
		t.Fatal(err)
	}
	if err := c.Mail("billing@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if n, _ := code(c.Rcpt("gone@example.org", nil)); n != 550 {
		t.Fatalf("suppressed RCPT: %d", n)
	}
	if err := c.Reset(); err != nil {
		t.Fatal(err)
	}
	if err := l.send(c, "billing@example.com", "a@example.org"); err != nil {
		t.Fatal(err)
	}
	if err := c.Quit(); err != nil {
		t.Fatal(err)
	}
	l.requests.Flush(t.Context())

	rows, err := l.pool.Query(t.Context(), `SELECT operation, actor_name, coalesce(request_body, ''), coalesce(response_body, ''), status, message_ids
FROM request_logs WHERE source = 'smtp' AND method = 'SMTP' AND path = 'submission' ORDER BY at`)
	if err != nil {
		t.Fatal(err)
	}
	var got []logged
	for rows.Next() {
		var g logged
		if err := rows.Scan(&g.op, &g.actor, &g.body, &g.answer, &g.status, &g.messages); err != nil {
			t.Fatal(err)
		}
		got = append(got, g)
	}
	if len(got) != 4 {
		t.Fatalf("%d entries: %+v", len(got), got)
	}
	if g := got[0]; g.op != "MAIL" || g.status != 530 || g.actor != "" || !strings.Contains(g.body, "MAIL FROM:<billing@example.com>") {
		t.Errorf("MAIL: %+v", g)
	}
	if g := got[1]; g.op != "AUTH" || g.status != 535 || g.actor != "" || g.body != "EHLO localhost\nSTARTTLS\nAUTH PLAIN [redacted]" ||
		!strings.HasPrefix(g.answer, "535 5.7.8") {
		t.Errorf("AUTH: %+v", g)
	}
	if g := got[2]; g.op != "RCPT" || g.status != 550 || g.actor != "billing" || !strings.Contains(g.body, "550 5.7.1 gone@example.org is suppressed") {
		t.Errorf("RCPT: %+v", g)
	}
	if g := got[3]; g.op != "DATA" || g.status != 250 || g.actor != "billing" || len(g.messages) != 1 ||
		!strings.HasSuffix(g.body, "RCPT TO:<a@example.org>\nDATA") || strings.Contains(g.body, l.token) {
		t.Errorf("DATA: %+v", g)
	}
}

func TestSendBodiesKeepTheSubmittedMessage(t *testing.T) {
	for _, keep := range []bool{false, true} {
		l := start(t)
		l.requests.SendBodies = keep
		c := l.dial(true)
		if err := c.Auth(sasl.NewPlainClient("", "afluem", l.token)); err != nil {
			t.Fatal(err)
		}
		if err := l.send(c, "billing@example.com", "a@example.org"); err != nil {
			t.Fatal(err)
		}
		if err := c.Quit(); err != nil {
			t.Fatal(err)
		}
		l.requests.Flush(t.Context())
		var body string
		var cut bool
		if err := l.pool.QueryRow(t.Context(), `SELECT coalesce(request_body, ''), request_truncated FROM request_logs WHERE source = 'smtp' AND operation = 'DATA'`).Scan(&body, &cut); err != nil {
			t.Fatal(err)
		}
		if kept := strings.Contains(body, "DATA\nFrom: billing@example.com"); kept != keep || cut == keep {
			t.Errorf("SendBodies %v: body %q cut %v", keep, body, cut)
		}
	}
}

func TestTheBodyLimitCutsTheSMTPTranscript(t *testing.T) {
	l := start(t)
	l.requests.BodyLimit = 20
	c := l.dial(true)
	if err := c.Auth(sasl.NewPlainClient("", "afluem", l.token)); err != nil {
		t.Fatal(err)
	}
	if err := l.send(c, "billing@example.com", "a@example.org"); err != nil {
		t.Fatal(err)
	}
	if err := c.Quit(); err != nil {
		t.Fatal(err)
	}
	l.requests.Flush(t.Context())
	var body string
	var cut bool
	if err := l.pool.QueryRow(t.Context(), `SELECT coalesce(request_body, ''), request_truncated FROM request_logs WHERE source = 'smtp' AND operation = 'DATA'`).Scan(&body, &cut); err != nil {
		t.Fatal(err)
	}
	if body != "EHLO localhost\nSTART" || !cut {
		t.Errorf("body %q cut %v, want the first 20 bytes, cut", body, cut)
	}
}
