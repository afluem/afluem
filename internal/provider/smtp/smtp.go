// Package smtp is the generic SMTP plugin: a send-only transport that
// submits mail to a relay, such as Postfix, on port 587 with STARTTLS
// required and AUTH PLAIN. It has nothing to read, so it has no event
// source.
package smtp

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/afluem/bounce"

	"github.com/afluem/afluem/internal/delivery"
)

// Name is the provider name of the plugin.
const Name = "smtp"

// Defaults of Config.
const (
	DefaultPort           = 587
	DefaultPoolSize       = 2
	DefaultDialTimeout    = 10 * time.Second
	DefaultCommandTimeout = 30 * time.Second
	DefaultDataTimeout    = 2 * time.Minute
	DefaultIdleTimeout    = 30 * time.Second
)

// Config is how a transport reaches its relay. Zero durations and sizes
// take the defaults.
type Config struct {
	Host string
	Port int
	// Username and Password authenticate with AUTH PLAIN after STARTTLS;
	// an empty Username skips authentication.
	Username string
	Password string
	// TLS configures STARTTLS; nil verifies the relay's certificate for
	// Host with TLS 1.2 or later.
	TLS *tls.Config
	// HELO is the name sent in EHLO; empty means the host name of the
	// process.
	HELO string
	// PoolSize is how many sessions the transport keeps open at most.
	PoolSize int
	// DialTimeout bounds the TCP connection; CommandTimeout bounds each
	// command and its reply; DataTimeout bounds the message body and the
	// reply after it.
	DialTimeout    time.Duration
	CommandTimeout time.Duration
	DataTimeout    time.Duration
	// IdleTimeout is how long an unused session stays open.
	IdleTimeout time.Duration
	// Dial, when set, is the address to connect to instead of Host and
	// Port, such as one address of an MX host; Host still names the
	// server for TLS.
	Dial string
	// LocalAddr, when set, is the local address the connection leaves
	// from, such as the private address of a sending address.
	LocalAddr net.Addr
	// NoTLS skips STARTTLS. Only the instance's own delivery to an MX uses
	// it, until it starts TLS where the server offers it; a relay always
	// needs TLS, and a username needs TLS.
	NoTLS bool
}

// Transport implements delivery.Transport over a pool of SMTP sessions.
type Transport struct {
	cfg    Config
	addr   string
	slots  chan struct{}
	mu     sync.Mutex
	idle   []*session
	closed bool
}

var _ delivery.Transport = (*Transport)(nil)

// New returns a Transport for cfg. It opens no connection; the first Send
// does.
func New(cfg Config) (*Transport, error) {
	if cfg.Host == "" {
		return nil, errors.New("smtp: a relay needs a host")
	}
	if cfg.Port == 0 {
		cfg.Port = DefaultPort
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("smtp: port %d is out of range", cfg.Port)
	}
	if cfg.Username != "" && cfg.Password == "" {
		return nil, errors.New("smtp: a username needs a password")
	}
	if cfg.Username != "" && cfg.NoTLS {
		return nil, errors.New("smtp: authentication needs TLS")
	}
	if cfg.PoolSize <= 0 {
		cfg.PoolSize = DefaultPoolSize
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = DefaultDialTimeout
	}
	if cfg.CommandTimeout <= 0 {
		cfg.CommandTimeout = DefaultCommandTimeout
	}
	if cfg.DataTimeout <= 0 {
		cfg.DataTimeout = DefaultDataTimeout
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	if cfg.TLS == nil {
		cfg.TLS = &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	}
	if cfg.HELO == "" {
		cfg.HELO = "localhost"
		if h, err := os.Hostname(); err == nil && h != "" {
			cfg.HELO = h
		}
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	if cfg.Dial != "" {
		addr = cfg.Dial
	}
	return &Transport{
		cfg:   cfg,
		addr:  addr,
		slots: make(chan struct{}, cfg.PoolSize),
	}, nil
}

// Name returns "smtp".
func (t *Transport) Name() string { return Name }

// Send submits m in one SMTP transaction. A 2xx reply after the data is
// acceptance, and the queue ID in "queued as X" becomes
// Reply.ProviderMessageID. Any failure is a *delivery.SendError: a 5xx
// reply to MAIL, RCPT or the data is permanent; a 4xx reply, a timeout, a
// broken connection and a session that cannot be set up (no STARTTLS,
// authentication refused) are temporary, because the message itself may
// still go out once the relay recovers or is fixed.
func (t *Transport) Send(ctx context.Context, m delivery.Message) (delivery.Reply, error) {
	if len(m.To) == 0 {
		return delivery.Reply{}, &delivery.SendError{Err: errors.New("smtp: no recipient")}
	}
	select {
	case t.slots <- struct{}{}:
	case <-ctx.Done():
		return delivery.Reply{}, &delivery.SendError{Temporary: true, Err: ctx.Err()}
	}
	defer func() { <-t.slots }()

	s := t.take()
	if s != nil && !s.reset(ctx, t.cfg.CommandTimeout) {
		s.close()
		s = nil
	}
	if s == nil {
		var err error
		if s, err = t.dial(ctx); err != nil {
			return delivery.Reply{}, err
		}
	}
	reply, err := s.transaction(ctx, t.cfg, m)
	if err != nil {
		var se *delivery.SendError
		if errors.As(err, &se) && se.Reply.Code != 0 && s.reset(ctx, t.cfg.CommandTimeout) {
			t.put(s)
		} else {
			s.close()
		}
		return reply, err
	}
	t.put(s)
	return reply, nil
}

// Close ends every idle session with QUIT; sessions in use close when
// their Send returns.
func (t *Transport) Close() error {
	t.mu.Lock()
	idle := t.idle
	t.idle, t.closed = nil, true
	t.mu.Unlock()
	for _, s := range idle {
		s.quit(t.cfg.CommandTimeout)
	}
	return nil
}

func (t *Transport) take() *session {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.idle) > 0 {
		s := t.idle[len(t.idle)-1]
		t.idle = t.idle[:len(t.idle)-1]
		if time.Since(s.used) < t.cfg.IdleTimeout {
			return s
		}
		go s.quit(t.cfg.CommandTimeout)
	}
	return nil
}

func (t *Transport) put(s *session) {
	s.used = time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || len(t.idle) >= t.cfg.PoolSize {
		go s.quit(t.cfg.CommandTimeout)
		return
	}
	t.idle = append(t.idle, s)
}

type session struct {
	conn net.Conn
	text *textproto.Conn
	ext  map[string]string
	used time.Time
}

func (t *Transport) dial(ctx context.Context) (*session, error) {
	d := net.Dialer{Timeout: t.cfg.DialTimeout, LocalAddr: t.cfg.LocalAddr}
	conn, err := d.DialContext(ctx, "tcp", t.addr)
	if err != nil {
		return nil, &delivery.SendError{Temporary: true, Session: true, Err: fmt.Errorf("smtp: connect to %s: %w", t.addr, err)}
	}
	s := &session{conn: conn, text: textproto.NewConn(conn)}
	if err := s.setup(ctx, t.cfg); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// setup reads the greeting, says EHLO, starts TLS, says EHLO again and
// authenticates. Every failure is temporary: it says nothing about the
// message.
func (s *session) setup(ctx context.Context, cfg Config) error {
	temporary := func(stage bounce.Stage, err error) error {
		se := sendError(stage, s.conn.RemoteAddr().String(), err)
		se.Temporary, se.Session = true, true
		return se
	}
	if _, _, err := s.read(ctx, cfg.CommandTimeout, 220); err != nil {
		return temporary(bounce.StageConnect, err)
	}
	if err := s.ehlo(ctx, cfg); err != nil {
		return temporary(bounce.StageHELO, err)
	}
	if cfg.NoTLS {
		return nil
	}
	if _, ok := s.ext["STARTTLS"]; !ok {
		return &delivery.SendError{Temporary: true, Session: true, Err: errors.New("smtp: the relay does not offer STARTTLS, which is required")}
	}
	if _, _, err := s.cmd(ctx, cfg.CommandTimeout, 220, "STARTTLS"); err != nil {
		return temporary(bounce.StageHELO, err)
	}
	tlsConn := tls.Client(s.conn, cfg.TLS)
	hctx, cancel := context.WithTimeout(ctx, cfg.CommandTimeout)
	defer cancel()
	if err := tlsConn.HandshakeContext(hctx); err != nil {
		return &delivery.SendError{Temporary: true, Session: true, Err: fmt.Errorf("smtp: TLS handshake: %w", err)}
	}
	s.conn = tlsConn
	s.text = textproto.NewConn(tlsConn)
	if err := s.ehlo(ctx, cfg); err != nil {
		return temporary(bounce.StageHELO, err)
	}
	if cfg.Username == "" {
		return nil
	}
	if !strings.Contains(" "+strings.ToUpper(s.ext["AUTH"])+" ", " PLAIN ") {
		return &delivery.SendError{Temporary: true, Session: true, Err: errors.New("smtp: the relay does not offer AUTH PLAIN")}
	}
	token := base64.StdEncoding.EncodeToString([]byte("\x00" + cfg.Username + "\x00" + cfg.Password))
	if _, _, err := s.cmd(ctx, cfg.CommandTimeout, 235, "AUTH PLAIN %s", token); err != nil {
		return temporary(bounce.StageHELO, err)
	}
	return nil
}

func (s *session) ehlo(ctx context.Context, cfg Config) error {
	_, msg, err := s.cmd(ctx, cfg.CommandTimeout, 250, "EHLO %s", cfg.HELO)
	if err != nil {
		return err
	}
	s.ext = map[string]string{}
	lines := strings.Split(msg, "\n")
	for _, line := range lines[1:] {
		k, v, _ := strings.Cut(strings.TrimSpace(line), " ")
		s.ext[strings.ToUpper(k)] = v
	}
	return nil
}

var queuedAs = regexp.MustCompile(`(?i)\bqueued as ([A-Za-z0-9._-]+)`)

func (s *session) transaction(ctx context.Context, cfg Config, m delivery.Message) (delivery.Reply, error) {
	remote := s.conn.RemoteAddr().String()
	if strings.ContainsAny(m.From, "\r\n<>") {
		return delivery.Reply{}, &delivery.SendError{Err: errors.New("smtp: invalid envelope sender")}
	}
	if _, _, err := s.cmd(ctx, cfg.CommandTimeout, 250, "MAIL FROM:<%s>", m.From); err != nil {
		se := sendError(bounce.StageMAIL, remote, err)
		return se.Reply, se
	}
	for _, rcpt := range m.To {
		if strings.ContainsAny(rcpt, "\r\n<>") {
			return delivery.Reply{}, &delivery.SendError{Err: errors.New("smtp: invalid recipient")}
		}
		if _, _, err := s.cmd(ctx, cfg.CommandTimeout, 25, "RCPT TO:<%s>", rcpt); err != nil {
			se := sendError(bounce.StageRCPT, remote, err)
			return se.Reply, se
		}
	}
	if _, _, err := s.cmd(ctx, cfg.CommandTimeout, 354, "DATA"); err != nil {
		se := sendError(bounce.StageDATA, remote, err)
		return se.Reply, se
	}
	stop := s.deadline(ctx, cfg.DataTimeout)
	w := s.text.DotWriter()
	_, err := w.Write(m.Raw)
	if err == nil {
		err = w.Close()
	}
	stop()
	if err != nil {
		se := sendError(bounce.StageMessage, remote, err)
		return se.Reply, se
	}
	code, msg, err := s.read(ctx, cfg.DataTimeout, 250)
	if err != nil {
		se := sendError(bounce.StageMessage, remote, err)
		return se.Reply, se
	}
	reply := replyOf(code, msg, remote)
	if mm := queuedAs.FindStringSubmatch(msg); mm != nil {
		reply.ProviderMessageID = mm[1]
	}
	return reply, nil
}

func (s *session) reset(ctx context.Context, timeout time.Duration) bool {
	_, _, err := s.cmd(ctx, timeout, 250, "RSET")
	return err == nil
}

func (s *session) quit(timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, _, _ = s.cmd(ctx, timeout, 221, "QUIT")
	s.close()
}

func (s *session) close() { _ = s.conn.Close() }

func (s *session) cmd(ctx context.Context, timeout time.Duration, expect int, format string, args ...any) (int, string, error) {
	stop := s.deadline(ctx, timeout)
	defer stop()
	if err := s.text.PrintfLine(format, args...); err != nil {
		return 0, "", err
	}
	return s.text.ReadResponse(expect)
}

func (s *session) read(ctx context.Context, timeout time.Duration, expect int) (int, string, error) {
	stop := s.deadline(ctx, timeout)
	defer stop()
	return s.text.ReadResponse(expect)
}

// deadline bounds the next command by timeout and ends it when ctx is
// done; the returned function lifts both.
func (s *session) deadline(ctx context.Context, timeout time.Duration) func() {
	at := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(at) {
		at = d
	}
	_ = s.conn.SetDeadline(at)
	stop := context.AfterFunc(ctx, func() { _ = s.conn.SetDeadline(time.Now()) })
	return func() {
		stop()
		_ = s.conn.SetDeadline(time.Time{})
	}
}

// sendError maps a failed command: a 4xx reply is temporary, a 5xx reply
// permanent, and a timeout or a broken connection temporary. A reply is
// classified with the bounce library at stage.
func sendError(stage bounce.Stage, remote string, err error) *delivery.SendError {
	var te *textproto.Error
	if !errors.As(err, &te) {
		return &delivery.SendError{Temporary: true, Err: fmt.Errorf("smtp: %s: %w", stageName(stage), err)}
	}
	reply := replyOf(te.Code, te.Msg, remote)
	se := &delivery.SendError{Reply: reply, Temporary: te.Code < 500, Err: fmt.Errorf("smtp: %s: %w", stageName(stage), err)}
	if r, perr := bounce.NewReply(te.Code, te.Msg); perr == nil {
		res := bounce.ClassifyReply(r, stage)
		se.Classification = delivery.Classification{
			Failure:      res.Failure,
			Category:     res.Category,
			Retry:        res.Retry,
			Suppression:  res.Suppression,
			Code:         reply.Enhanced,
			RulesVersion: res.RulesVersion,
		}
		if se.Classification.Code == "" && res.Category != bounce.CategoryUnknown {
			se.Classification.Code = strconv.Itoa(te.Code)
		}
		se.Temporary = res.Failure != bounce.FailurePermanent
	}
	return se
}

func replyOf(code int, msg, remote string) delivery.Reply {
	out := delivery.Reply{Code: code, Text: msg, RemoteMTA: remote}
	if r, err := bounce.NewReply(code, msg); err == nil {
		out.Text = r.Text()
		if !r.Status.IsZero() {
			out.Enhanced = r.Status.String()
		}
	}
	return out
}

func stageName(s bounce.Stage) string {
	if s == bounce.StageMessage {
		return "end of data"
	}
	return strings.ToUpper(string(s))
}

// ErrorOf maps a failed command at stage as Send does: a 4xx reply is
// temporary, a 5xx reply permanent unless the bounce library finds it
// temporary, and an error without a reply temporary.
func ErrorOf(stage bounce.Stage, remote string, err error) *delivery.SendError {
	return sendError(stage, remote, err)
}
