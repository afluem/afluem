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
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/mta"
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
}

// Stale is how long after its last heartbeat a listener counts as
// stopped.
const Stale = 90 * time.Second

func (s *Server) see(ctx context.Context, l net.Listener) {
	address, port := "0.0.0.0", 0
	if a, ok := l.Addr().(*net.TCPAddr); ok {
		port = a.Port
		if !a.IP.IsUnspecified() {
			address = a.IP.String()
		}
	}
	err := store.New(s.Pool).SeeListener(ctx, store.SeeListenerParams{
		Name: "submission", Address: address, Port: int32(port), //nolint:gosec // G115: a TCP port fits in int32
		Tls: "starttls_required", Auth: "required", MaxMessageBytes: mta.MaxSize,
		SeenAt: pgtype.Timestamptz{Time: s.Now(), Valid: true},
	})
	if err != nil && ctx.Err() == nil {
		s.Log.Warn("submission: heartbeat", "error", err)
	}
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
	s.see(ctx, l)
	go func() {
		t := time.NewTicker(s.Heartbeat)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.see(ctx, l)
			}
		}
	}()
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

func (b backend) NewSession(*smtp.Conn) (smtp.Session, error) { return &session{s: b.s}, nil }

type session struct {
	s    *Server
	key  *store.ApiKey
	from string
	to   []string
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
		key, err := apikeys.Verify(context.Background(), store.New(s.s.Pool), password, s.s.Now())
		if errors.Is(err, apikeys.ErrUnauthorized) {
			return smtp.ErrAuthFailed
		}
		if err != nil {
			s.s.Log.Error("submission: auth", "error", err)
			return errTry
		}
		s.key = &key
		return nil
	}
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
		return errAuth
	}
	s.from, s.to = from, nil
	return nil
}

func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if s.key == nil {
		return errAuth
	}
	if s.from == "" {
		return errSequence
	}
	d, err := suppressions.New(s.s.Pool).Check(context.Background(), suppression.Request{Tenant: suppressions.Tenant, Recipient: to, Transactional: true})
	if err != nil {
		return &smtp.SMTPError{Code: 501, EnhancedCode: smtp.EnhancedCode{5, 1, 3}, Message: err.Error()}
	}
	if d.Status == suppression.StatusSuppressed && len(d.Matches) > 0 {
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1}, Message: fmt.Sprintf("%s is suppressed (%s)", to, d.Matches[0].Reason)}
	}
	s.to = append(s.to, to)
	return nil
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
		return err
	}
	key, err := store.New(s.s.Pool).GetActiveAPIKeyByPrefix(context.Background(), s.key.Prefix)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && key.ID != s.key.ID) {
		s.key = nil
		return &smtp.SMTPError{Code: 535, EnhancedCode: smtp.EnhancedCode{5, 7, 8}, Message: "The API key was revoked"}
	}
	if err != nil {
		s.s.Log.Error("submission: key", "error", err)
		return errTry
	}
	s.key = &key
	_, err = s.s.Enqueuer.Enqueue(context.Background(), mta.Message{
		Raw: raw.Bytes(), To: s.to,
		Origin: mta.Origin{Type: "api_key", ID: s.key.ID.String(), MessagesPerHour: int(deref(s.key.MessagesPerHour))},
	})
	return replyOf(err, s.s.Log)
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
	}
	log.Error("submission: enqueue", "error", err)
	return errTry
}

func oneLine(err error) string { return strings.Join(strings.Fields(err.Error()), " ") }

func (s *session) Reset() { s.from, s.to = "", nil }

func (s *session) Logout() error { return nil }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
