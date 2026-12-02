package smtp

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/afluem/bounce"

	"github.com/afluem/afluem/internal/delivery"
)

// relay is an in-process SMTP submission server: STARTTLS, AUTH PLAIN
// and a reply per recipient local part.
type relay struct {
	t        *testing.T
	ln       net.Listener
	cert     tls.Certificate
	noTLS    bool
	badTLS   bool
	mu       sync.Mutex
	conns    int
	auth     []string
	mailFrom []string
	data     []string
	tlsAt    []bool
}

func newRelay(t *testing.T, noTLS bool) (*relay, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "relay.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{t: t, ln: ln, cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, noTLS: noTLS}
	t.Cleanup(func() { _ = ln.Close() })
	go r.serve()
	return r, roots
}

func (r *relay) serve() {
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conns++
		r.mu.Unlock()
		go r.session(c)
	}
}

func (r *relay) session(c net.Conn) {
	defer func() { _ = c.Close() }()
	rd := bufio.NewReader(c)
	w := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
	secure := false
	w("220 relay.test ESMTP")
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch {
		case verb == "EHLO":
			switch {
			case secure:
				w("250-relay.test\r\n250-AUTH LOGIN PLAIN\r\n250 8BITMIME")
			case r.noTLS:
				w("250-relay.test\r\n250 8BITMIME")
			default:
				w("250-relay.test\r\n250 STARTTLS")
			}
		case verb == "STARTTLS" && r.badTLS:
			w("220 2.0.0 Ready to start TLS")
			_, _ = c.Write([]byte("not a TLS record\r\n"))
			return
		case verb == "STARTTLS" && !r.noTLS:
			w("220 2.0.0 Ready to start TLS")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{r.cert}, MinVersion: tls.VersionTLS12})
			if err := tc.Handshake(); err != nil {
				return
			}
			c, rd, secure = tc, bufio.NewReader(tc), true
			w = func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		case verb == "AUTH":
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, "AUTH PLAIN "))
			r.mu.Lock()
			r.auth = append(r.auth, string(raw))
			r.mu.Unlock()
			if string(raw) == "\x00afluem\x00secret-example" {
				w("235 2.7.0 Authentication successful")
			} else {
				w("535 5.7.8 Authentication credentials invalid")
			}
		case verb == "MAIL":
			r.mu.Lock()
			r.mailFrom = append(r.mailFrom, line)
			r.tlsAt = append(r.tlsAt, secure)
			r.mu.Unlock()
			w("250 2.1.0 Ok")
		case verb == "RCPT":
			switch {
			case strings.Contains(line, "<temp@"):
				w("451 4.3.0 Try again later")
			case strings.Contains(line, "<nobody@"):
				w("550 5.1.1 <nobody@example.net>: Recipient address rejected: User unknown")
			case strings.Contains(line, "<slow@"):
				time.Sleep(2 * time.Second)
				return
			default:
				w("250 2.1.5 Ok")
			}
		case verb == "DATA":
			w("354 End data with <CR><LF>.<CR><LF>")
			var b strings.Builder
			for {
				l, err := rd.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			r.mu.Lock()
			r.data = append(r.data, b.String())
			r.mu.Unlock()
			w("250 2.0.0 Ok: queued as 4ZK1x52VZ3z9tN")
		case verb == "RSET", verb == "NOOP":
			w("250 2.0.0 Ok")
		case verb == "QUIT":
			w("221 2.0.0 Bye")
			return
		default:
			w("502 5.5.2 Error: command not recognized")
		}
	}
}

func (r *relay) transport(t *testing.T, roots *x509.CertPool, mod func(*Config)) *Transport {
	t.Helper()
	_, port, _ := net.SplitHostPort(r.ln.Addr().String())
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Host:           "127.0.0.1",
		Port:           p,
		Username:       "afluem",
		Password:       "secret-example",
		TLS:            &tls.Config{RootCAs: roots, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12},
		HELO:           "afluem.test",
		CommandTimeout: 500 * time.Millisecond,
	}
	if mod != nil {
		mod(&cfg)
	}
	tr, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	return tr
}

func message(to string) delivery.Message {
	return delivery.Message{
		ID:   "0193-outbox",
		From: "b+0193-outbox@bounce.example.com",
		To:   []string{to},
		Raw:  []byte("From: news@example.com\r\nTo: " + to + "\r\nSubject: Hello\r\n\r\nHello\r\n.leading dot\r\n"),
	}
}

func TestSendAccepted(t *testing.T) {
	r, roots := newRelay(t, false)
	tr := r.transport(t, roots, nil)

	reply, err := tr.Send(t.Context(), message("alice@example.net"))
	if err != nil {
		t.Fatal(err)
	}
	if reply.Code != 250 || reply.Enhanced != "2.0.0" || reply.ProviderMessageID != "4ZK1x52VZ3z9tN" || reply.RemoteMTA == "" {
		t.Fatalf("reply %+v", reply)
	}
	if _, err := tr.Send(t.Context(), message("bob@example.net")); err != nil {
		t.Fatal(err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns != 1 {
		t.Errorf("%d connections, want 1 reused session", r.conns)
	}
	if len(r.auth) != 1 || r.auth[0] != "\x00afluem\x00secret-example" {
		t.Errorf("auth %q", r.auth)
	}
	if len(r.mailFrom) != 2 || r.mailFrom[0] != "MAIL FROM:<b+0193-outbox@bounce.example.com>" || !r.tlsAt[0] {
		t.Errorf("MAIL FROM %q over TLS %v", r.mailFrom, r.tlsAt)
	}
	if len(r.data) != 2 || !strings.Contains(r.data[0], "\r\n..leading dot\r\n") || !strings.HasPrefix(r.data[0], "From: news@example.com\r\n") {
		t.Errorf("data %q", r.data)
	}
}

func TestSendTemporaryReplyRetries(t *testing.T) {
	r, roots := newRelay(t, false)
	tr := r.transport(t, roots, nil)

	reply, err := tr.Send(t.Context(), message("temp@example.net"))
	var se *delivery.SendError
	if !errors.As(err, &se) || !se.Temporary {
		t.Fatalf("err %v, want a temporary SendError", err)
	}
	if reply.Code != 451 || reply.Enhanced != "4.3.0" || se.Classification.Failure != bounce.FailureTemporary {
		t.Fatalf("reply %+v, classification %+v", reply, se.Classification)
	}
	if _, err := tr.Send(t.Context(), message("alice@example.net")); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns != 1 {
		t.Errorf("%d connections, want the session kept after RSET", r.conns)
	}
}

func TestSendPermanentReplyFails(t *testing.T) {
	r, roots := newRelay(t, false)
	tr := r.transport(t, roots, nil)

	reply, err := tr.Send(t.Context(), message("nobody@example.net"))
	var se *delivery.SendError
	if !errors.As(err, &se) || se.Temporary {
		t.Fatalf("err %v, want a permanent SendError", err)
	}
	c := se.Classification
	if reply.Code != 550 || reply.Enhanced != "5.1.1" || c.Failure != bounce.FailurePermanent ||
		c.Category != bounce.CategoryRecipientUnknown || c.Code != "5.1.1" || c.RulesVersion != bounce.RulesVersion {
		t.Fatalf("reply %+v, classification %+v", reply, c)
	}
}

func TestSendRefusesRelayWithoutSTARTTLS(t *testing.T) {
	r, roots := newRelay(t, true)
	tr := r.transport(t, roots, nil)

	_, err := tr.Send(t.Context(), message("alice@example.net"))
	var se *delivery.SendError
	if !errors.As(err, &se) || !se.Temporary || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err %v, want a temporary refusal naming STARTTLS", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.mailFrom) != 0 || len(r.auth) != 0 {
		t.Errorf("sent MAIL FROM %q or AUTH %q in clear text", r.mailFrom, r.auth)
	}
}

func TestSendRefusedAuthenticationIsTemporary(t *testing.T) {
	r, roots := newRelay(t, false)
	tr := r.transport(t, roots, func(c *Config) { c.Password = "wrong" })

	reply, err := tr.Send(t.Context(), message("alice@example.net"))
	var se *delivery.SendError
	if !errors.As(err, &se) || !se.Temporary || reply.Code != 0 || se.Reply.Code != 535 {
		t.Fatalf("reply %+v, err %v, want a temporary 535", reply, err)
	}
}

func TestSendTimeoutRetries(t *testing.T) {
	r, roots := newRelay(t, false)
	tr := r.transport(t, roots, func(c *Config) { c.CommandTimeout = 200 * time.Millisecond })

	start := time.Now()
	_, err := tr.Send(t.Context(), message("slow@example.net"))
	var se *delivery.SendError
	if !errors.As(err, &se) || !se.Temporary {
		t.Fatalf("err %v, want a temporary SendError", err)
	}
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("err %v is not a timeout", err)
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("took %s, want the command timeout to end it", d)
	}
}

func TestNewValidates(t *testing.T) {
	for _, c := range []Config{{}, {Host: "relay", Port: 70000}, {Host: "relay", Username: "u"}} {
		if _, err := New(c); err == nil {
			t.Errorf("New(%+v) accepted", c)
		}
	}
	tr, err := New(Config{Host: "relay.example.com"})
	if err != nil || tr.cfg.Port != DefaultPort || tr.cfg.TLS.ServerName != "relay.example.com" || tr.cfg.TLS.MinVersion != tls.VersionTLS12 {
		t.Fatalf("defaults %+v, err %v", tr, err)
	}
}

func TestOpportunisticTLSRecordsTheSessionAndWhetherTheCertificateHolds(t *testing.T) {
	for _, trusted := range []bool{true, false} {
		r, roots := newRelay(t, false)
		var lines []string
		var version string
		var verified bool
		tr := r.transport(t, roots, func(c *Config) {
			c.Username, c.Password, c.StartTLS = "", "", TLSOpportunistic
			if !trusted {
				c.TLS = nil
			}
			c.Trace = func(from, text string, _ time.Duration) { lines = append(lines, from+" "+text) }
			c.OnTLS = func(state tls.ConnectionState, ok bool) { version, verified = TLSVersion(state), ok }
		})
		if _, err := tr.Send(t.Context(), message("ana@example.net")); err != nil {
			t.Fatal(err)
		}
		if !r.tlsAt[0] || version != "TLS 1.3" || verified != trusted {
			t.Errorf("trusted=%v: tls %v %s verified %v", trusted, r.tlsAt, version, verified)
		}
		joined := strings.Join(lines, "\n")
		for _, want := range []string{"S 220 relay.test ESMTP", "C EHLO afluem.test", "C STARTTLS", "S TLS 1.3 ", "C MAIL FROM:<b+0193-outbox@bounce.example.com>", "C <message, ", "S 250 2.0.0 Ok: queued as 4ZK1x52VZ3z9tN"} {
			if !strings.Contains(joined, want) {
				t.Errorf("trusted=%v: the trace lacks %q:\n%s", trusted, want, joined)
			}
		}
	}
}

func TestOpportunisticTLSGoesOnInClearWithoutSTARTTLS(t *testing.T) {
	r, roots := newRelay(t, true)
	tr := r.transport(t, roots, func(c *Config) { c.Username, c.Password, c.StartTLS = "", "", TLSOpportunistic })
	if _, err := tr.Send(t.Context(), message("ana@example.net")); err != nil {
		t.Fatal(err)
	}
	if r.tlsAt[0] {
		t.Error("TLS without STARTTLS")
	}
}

func TestAFailedHandshakeIsMarked(t *testing.T) {
	r, roots := newRelay(t, false)
	r.badTLS = true
	tr := r.transport(t, roots, func(c *Config) { c.Username, c.Password, c.StartTLS = "", "", TLSOpportunistic })
	_, err := tr.Send(t.Context(), message("ana@example.net"))
	var se *delivery.SendError
	if !errors.Is(err, ErrTLSHandshake) || !errors.As(err, &se) || !se.Temporary || !se.Session {
		t.Fatalf("a broken handshake: %v", err)
	}
}

func TestAuthenticationNeedsRequiredTLS(t *testing.T) {
	if _, err := New(Config{Host: "relay.example.com", Username: "afluem", Password: "x", StartTLS: TLSOpportunistic}); err == nil {
		t.Error("credentials over opportunistic TLS")
	}
}

func TestTraceHidesCredentials(t *testing.T) {
	r, roots := newRelay(t, false)
	var lines []string
	tr := r.transport(t, roots, func(c *Config) {
		c.Trace = func(from, text string, _ time.Duration) { lines = append(lines, from+" "+text) }
	})
	if _, err := tr.Send(t.Context(), message("ana@example.net")); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, base64.StdEncoding.EncodeToString([]byte("\x00afluem\x00secret-example"))) || !strings.Contains(joined, "C AUTH PLAIN <credentials>") {
		t.Errorf("trace %s", joined)
	}
}
