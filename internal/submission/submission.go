// Package submission is the SMTP submission listener: applications
// authenticate with an API key as the password after STARTTLS and hand
// over a message, which the instance queues as POST /v1/emails does.
package submission

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"strings"
	"time"

	"github.com/afluem/suppression"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/listeners"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
)

// MaxRecipients is the most RCPT commands one message takes.
const MaxRecipients = 50

// Server takes submissions on one listener.
type Server struct {
	Pool     *pgxpool.Pool
	Enqueuer *mta.Enqueuer
	// Hostname is the name the listener gives in its greeting.
	Hostname string
	// Certificate returns the certificate STARTTLS presents.
	Certificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	Log         *slog.Logger
	Now         func() time.Time
	// Heartbeat is how often the listener records that it listens, for
	// GET /v1/settings/instance.
	Heartbeat time.Duration
	// Requests records each transaction in the request log; nil records
	// none.
	Requests *requestlog.Recorder
}

// Serve accepts connections on l until ctx ends.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	srv := smtp.NewServer(backend{s})
	srv.Domain = s.Hostname
	srv.TLSConfig = &tls.Config{GetCertificate: s.Certificate, MinVersion: tls.VersionTLS12}
	srv.MaxMessageBytes = mta.MaxSize
	srv.MaxRecipients = MaxRecipients
	srv.ReadTimeout = 5 * time.Minute
	srv.WriteTimeout = time.Minute
	srv.ErrorLog = logger{s.Log}
	stop := context.AfterFunc(ctx, func() {
		_ = l.Close()
		_ = srv.Close()
	})
	defer stop()
	listeners.Beat(ctx, s.Pool, l, listeners.Listener{Name: "submission", TLS: "starttls_required", Auth: "required", MaxMessageBytes: mta.MaxSize}, s.Heartbeat, s.Now, s.Log)
	err := srv.Serve(l)
	if ctx.Err() != nil || errors.Is(err, smtp.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("submission: %w", err)
}

type logger struct{ log *slog.Logger }

func (l logger) Printf(format string, v ...any) {
	l.log.Warn("submission", "error", fmt.Sprintf(format, v...))
}
func (l logger) Println(v ...any) { l.log.Warn("submission", "error", fmt.Sprint(v...)) }

type backend struct{ s *Server }

func (b backend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	return &session{s: b.s, conn: c}, nil
}

type session struct {
	s    *Server
	conn *smtp.Conn
	key  *store.ApiKey
	from string
	to   []string

	mech    string
	started time.Time
	lines   []string
	refused *smtp.SMTPError
}

var (
	errSequence = &smtp.SMTPError{Code: 503, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "Send MAIL FROM first"}
	errAuth     = &smtp.SMTPError{Code: 530, EnhancedCode: smtp.EnhancedCode{5, 7, 0}, Message: "Authentication required"}
	errTry      = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Temporary failure, try again later"}
)

func (s *session) AuthMechanisms() []string { return []string{sasl.Plain, sasl.Login} }

func (s *session) Auth(mech string) (sasl.Server, error) {
	check := func(password string) error {
		if s.key != nil {
			return &smtp.SMTPError{Code: 503, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "Already authenticated"}
		}
		started := s.s.Now()
		key, err := apikeys.Verify(context.Background(), store.New(s.s.Pool), password, s.s.Now())
		if errors.Is(err, apikeys.ErrUnauthorized) {
			s.record(started, "AUTH", s.prelude(), smtp.ErrAuthFailed, nil)
			return smtp.ErrAuthFailed
		}
		if err != nil {
			s.s.Log.Error("submission: auth", "error", err)
			s.record(started, "AUTH", s.prelude(), errTry, nil)
			return errTry
		}
		s.key = &key
		return nil
	}
	s.mech = mech
	switch mech {
	case sasl.Plain:
		return sasl.NewPlainServer(func(_, _, password string) error { return check(password) }), nil
	case sasl.Login:
		return newLoginServer(check), nil
	}
	return nil, smtp.ErrAuthUnknownMechanism
}

func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	if s.key == nil {
		s.record(s.s.Now(), "MAIL", append(s.prelude(), "MAIL FROM:<"+from+">"), errAuth, nil)
		return errAuth
	}
	s.from, s.to = from, nil
	s.started, s.refused = s.s.Now(), nil
	s.lines = append(s.prelude(), "MAIL FROM:<"+from+">")
	return nil
}

// prelude is how the session reached MAIL: its greeting, STARTTLS and
// AUTH, with the credentials left out.
func (s *session) prelude() []string {
	lines := []string{"EHLO " + s.conn.Hostname()}
	if _, ok := s.conn.TLSConnectionState(); ok {
		lines = append(lines, "STARTTLS")
	}
	if s.mech != "" {
		lines = append(lines, "AUTH "+s.mech+" "+requestlog.Redacted)
	}
	return lines
}

// reply is the line the client got for err, as go-smtp writes it.
func reply(err error) (int, string) {
	if err == nil {
		return 250, "250 2.0.0 OK: queued"
	}
	var e *smtp.SMTPError
	if !errors.As(err, &e) {
		return errTry.Code, replyLine(errTry)
	}
	return e.Code, replyLine(e)
}

func replyLine(e *smtp.SMTPError) string {
	if e.EnhancedCode == smtp.NoEnhancedCode || e.EnhancedCode == (smtp.EnhancedCode{}) {
		return fmt.Sprintf("%d %s", e.Code, e.Message)
	}
	c := e.EnhancedCode
	return fmt.Sprintf("%d %d.%d.%d %s", e.Code, c[0], c[1], c[2], e.Message)
}

// record adds one command of the session, and what led to it, to the
// request log.
func (s *session) record(started time.Time, op string, lines []string, err error, data []byte, ids ...string) {
	if s.s.Requests == nil {
		return
	}
	status, answer := reply(err)
	limit := s.s.Requests.Limit()
	body := strings.Join(lines, "\n")
	if data != nil {
		body += "\nDATA\n"
		if room := max(limit-len(body), 0); len(data) > room {
			data = data[:room+1]
		}
		body += strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	cut := len(body) > limit
	if cut {
		body = body[:limit]
	}
	e := requestlog.Entry{
		At: started, Source: requestlog.SourceSMTP, Method: "SMTP", Path: "submission", Operation: op,
		Status: status, Duration: s.s.Now().Sub(started), RequestBody: requestlog.SMTPSession(body), RequestCut: cut,
		ResponseBody: answer, RequestHeaders: map[string]string{}, ResponseHeaders: map[string]string{}, MessageIDs: ids,
	}
	if addr := s.conn.Conn().RemoteAddr(); addr != nil {
		if host, _, err := net.SplitHostPort(addr.String()); err == nil {
			e.IP = host
		}
	}
	if s.key != nil {
		e.Actor = requestlog.Actor{Type: requestlog.ActorAPIKey, ID: s.key.ID.String(), Name: s.key.Name}
	}
	e.ID = requestlog.NewID(started)
	s.s.Requests.Record(e)
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if s.key == nil {
		return errAuth
	}
	if s.from == "" {
		return errSequence
	}
	s.lines = append(s.lines, "RCPT TO:<"+to+">")
	d, err := suppressions.New(s.s.Pool).Check(context.Background(), suppression.Request{Tenant: suppressions.Tenant, Recipient: to, Transactional: true})
	if err != nil {
		return s.refuse(&smtp.SMTPError{Code: 501, EnhancedCode: smtp.EnhancedCode{5, 1, 3}, Message: err.Error()})
	}
	if d.Status == suppression.StatusSuppressed && len(d.Matches) > 0 {
		return s.refuse(&smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1}, Message: fmt.Sprintf("%s is suppressed (%s)", to, d.Matches[0].Reason)})
	}
	s.to = append(s.to, to)
	return nil
}

// refuse notes a refused recipient in the transcript and answers it.
func (s *session) refuse(e *smtp.SMTPError) error {
	_, line := reply(e)
	s.lines = append(s.lines, line)
	s.refused = e
	return e
}

func (s *session) Data(r io.Reader) error {
	if s.key == nil {
		return errAuth
	}
	if len(s.to) == 0 {
		return &smtp.SMTPError{Code: 503, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "Send RCPT TO first"}
	}
	var raw bytes.Buffer
	if _, err := io.Copy(&raw, r); err != nil {
		s.record(s.started, "DATA", s.lines, err, raw.Bytes())
		s.from = ""
		return err
	}
	queued, err := s.data(raw.Bytes())
	ids := make([]string, 0, len(queued))
	for _, q := range queued {
		ids = append(ids, q.MessageID)
	}
	s.record(s.started, "DATA", s.lines, err, raw.Bytes(), ids...)
	s.from = ""
	return err
}

func (s *session) data(raw []byte) ([]mta.Queued, error) {
	key, err := store.New(s.s.Pool).GetActiveAPIKeyByPrefix(context.Background(), s.key.Prefix)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && key.ID != s.key.ID) {
		s.key = nil
		return nil, &smtp.SMTPError{Code: 535, EnhancedCode: smtp.EnhancedCode{5, 7, 8}, Message: "The API key was revoked"}
	}
	if err != nil {
		s.s.Log.Error("submission: key", "error", err)
		return nil, errTry
	}
	s.key = &key
	queued, err := s.s.Enqueuer.Enqueue(context.Background(), mta.Message{
		Raw: raw, To: s.to,
		Origin: mta.Origin{Type: "api_key", ID: s.key.ID.String(), MessagesPerHour: int(deref(s.key.MessagesPerHour))},
	})
	return queued, replyOf(err, s.s.Log)
}

// replyOf maps an Enqueue error to the SMTP reply the client gets.
func replyOf(err error, log *slog.Logger) error {
	if limit, ok := errors.AsType[*mta.SourceLimitError](err); ok {
		return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 7, 1}, Message: fmt.Sprintf("%s; retry in %d seconds", limit.Error(), int(math.Ceil(limit.RetryAfter.Seconds())))}
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mta.ErrUnknownDomain), errors.Is(err, mta.ErrFrom):
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1}, Message: oneLine(err)}
	case errors.Is(err, mta.ErrRecipient):
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 3}, Message: oneLine(err)}
	case errors.Is(err, mta.ErrTooLarge):
		return smtp.ErrDataTooLarge
	case errors.Is(err, mta.ErrBareCR):
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 6, 0}, Message: oneLine(err)}
	}
	log.Error("submission: enqueue", "error", err)
	return errTry
}

func oneLine(err error) string { return strings.Join(strings.Fields(err.Error()), " ") }

// Reset ends a transaction; one that refused a recipient and never sent
// DATA is recorded with that refusal.
func (s *session) Reset() {
	s.abandon()
	s.from, s.to = "", nil
}

func (s *session) Logout() error {
	s.abandon()
	return nil
}

func (s *session) abandon() {
	if s.from != "" && s.refused != nil {
		s.record(s.started, "RCPT", s.lines, s.refused, nil)
	}
	s.from, s.refused = "", nil
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
