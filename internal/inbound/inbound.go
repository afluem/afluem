// Package inbound is the SMTP listener on port 25: it takes the
// asynchronous bounces that receiving servers send to the VERP return path
// b+<message>@bounce.<domain> of a message the instance sent, and stores
// each failed recipient of the report as a bounce of that message, the
// DMARC aggregate reports receivers send to dmarc@<hostname>, the TLS
// reports (RFC 8460) about mail to the instance sent to tlsrpt@<hostname>,
// and the feedback loop complaints (ARF) mailbox providers send to
// fbl@<hostname> or to the return path.
package inbound

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/bounce"
	"github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/arf"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/listeners"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/tlsrpt"
)

// MaxMessageBytes is the largest message the listener takes.
const MaxMessageBytes = 10 << 20

// MaxRecipients is the most RCPT commands one message takes.
const MaxRecipients = 10

// Server takes inbound mail on one listener.
type Server struct {
	Pool *pgxpool.Pool
	// Hostname is the name the listener gives in its greeting.
	Hostname string
	// Certificate returns the certificate STARTTLS presents.
	Certificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	Log         *slog.Logger
	Now         func() time.Time
	// Heartbeat is how often the listener records that it listens.
	Heartbeat time.Duration
}

// Serve accepts connections on l until ctx ends.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	srv := smtp.NewServer(backend{s})
	srv.Domain = s.Hostname
	srv.TLSConfig = &tls.Config{GetCertificate: s.Certificate, MinVersion: tls.VersionTLS12}
	srv.MaxMessageBytes = MaxMessageBytes
	srv.MaxRecipients = MaxRecipients
	srv.ReadTimeout = 5 * time.Minute
	srv.WriteTimeout = time.Minute
	srv.ErrorLog = logger{s.Log}
	stop := context.AfterFunc(ctx, func() {
		_ = l.Close()
		_ = srv.Close()
	})
	defer stop()
	listeners.Beat(ctx, s.Pool, l, listeners.Listener{Name: "smtp", TLS: "starttls_optional", Auth: "none", MaxMessageBytes: MaxMessageBytes}, s.Heartbeat, s.Now, s.Log)
	err := srv.Serve(l)
	if ctx.Err() != nil || errors.Is(err, smtp.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("inbound: %w", err)
}

type logger struct{ log *slog.Logger }

func (l logger) Printf(format string, v ...any) {
	l.log.Warn("inbound", "error", fmt.Sprintf(format, v...))
}
func (l logger) Println(v ...any) { l.log.Warn("inbound", "error", fmt.Sprint(v...)) }

type backend struct{ s *Server }

func (b backend) NewSession(*smtp.Conn) (smtp.Session, error) { return &session{s: b.s}, nil }

type session struct {
	s        *Server
	messages []store.Message
	dmarc    bool
	feedback bool
	tls      bool
}

// FeedbackAddress is where mailbox providers send the feedback loop
// complaints about the instance's mail.
func FeedbackAddress(hostname string) string { return "fbl@" + hostname }

var (
	errNoUser = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "No such recipient here"}
	errTry    = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Temporary failure, try again later"}
)

func (s *session) Mail(string, *smtp.MailOptions) error {
	s.Reset()
	return nil
}

// Rcpt takes the DMARC report address, the feedback loop address, the TLS
// report address, and the
// return path of a message the instance sent from the same domain.
func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	switch addr := strings.TrimSpace(to); {
	case strings.EqualFold(addr, domains.ReportAddress(s.s.Hostname)):
		s.dmarc = true
		return nil
	case strings.EqualFold(addr, FeedbackAddress(s.s.Hostname)):
		s.feedback = true
		return nil
	case strings.EqualFold(addr, tlsrpt.Address(s.s.Hostname)):
		s.tls = true
		return nil
	}
	m, found, err := s.sent(to)
	if err != nil {
		s.s.Log.Error("inbound: message", "error", err)
		return errTry
	}
	if !found {
		return errNoUser
	}
	s.messages = append(s.messages, m)
	return nil
}

// sent is the message the instance sent with the return path addr.
func (s *session) sent(addr string) (store.Message, bool, error) {
	id, domain, ok := ReturnPath(addr)
	if !ok {
		return store.Message{}, false, nil
	}
	m, err := store.New(s.s.Pool).GetLocalMessage(context.Background(), id.String())
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !strings.EqualFold(deref(m.SendingDomain), domain)) {
		return store.Message{}, false, nil
	}
	if err != nil {
		return store.Message{}, false, err
	}
	return m, true, nil
}

// ReturnPath reads the message id and the sending domain from a VERP
// return path, b+<message>@bounce.<domain>.
func ReturnPath(addr string) (uuid.UUID, string, bool) {
	local, host, ok := strings.Cut(strings.ToLower(strings.TrimSpace(addr)), "@")
	token, isVERP := strings.CutPrefix(local, "b+")
	domain, isBounce := strings.CutPrefix(host, "bounce.")
	if !ok || !isVERP || !isBounce || domain == "" {
		return uuid.UUID{}, "", false
	}
	id, err := uuid.Parse(token)
	if err != nil || len(token) != 36 {
		return uuid.UUID{}, "", false
	}
	return id, domain, true
}

// Data accepts every message: one that is not a readable DSN or feedback
// report, such as an automatic reply, is dropped, since its sender cannot
// correct it.
func (s *session) Data(r io.Reader) error {
	if len(s.messages) == 0 && !s.dmarc && !s.feedback && !s.tls {
		return &smtp.SMTPError{Code: 503, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "Send RCPT TO first"}
	}
	var raw bytes.Buffer
	if _, err := io.Copy(&raw, r); err != nil {
		return err
	}
	if s.dmarc {
		if err := s.reports(raw.Bytes()); err != nil {
			return err
		}
	}
	if s.tls {
		if err := s.tlsReports(raw.Bytes()); err != nil {
			return err
		}
	}
	if s.feedback || len(s.messages) > 0 {
		rep, err := arf.Parse(bytes.NewReader(raw.Bytes()))
		if err == nil {
			return s.complaint(rep)
		}
		if len(s.messages) == 0 {
			s.s.Log.Info("inbound: dropped a message that is not a readable feedback report", "error", err)
		}
	}
	if len(s.messages) == 0 {
		return nil
	}
	dsn, err := bounce.ParseDSN(bytes.NewReader(raw.Bytes()))
	if err != nil {
		s.s.Log.Info("inbound: dropped a message that is not a readable DSN", "error", err)
		return nil
	}
	for _, m := range s.messages {
		rcpt, ok := recipientFor(dsn, m.Recipient)
		if !ok || rcpt.Action != bounce.ActionFailed {
			continue
		}
		if err := s.store(m, rcpt); err != nil {
			s.s.Log.Error("inbound: store the bounce", "error", err)
			return errTry
		}
	}
	return nil
}

// complaint stores a complaint about the messages the report reached by
// their return path, or else about the message whose return path the
// report names; a report about mail the instance did not send is dropped.
func (s *session) complaint(rep *arf.Report) error {
	messages := s.messages
	if len(messages) == 0 {
		m, found, err := s.sent(rep.ReturnPath())
		if err != nil {
			s.s.Log.Error("inbound: message", "error", err)
			return errTry
		}
		if !found {
			s.s.Log.Info("inbound: dropped a feedback report about mail the instance did not send", "user_agent", rep.UserAgent)
			return nil
		}
		messages = []store.Message{m}
	}
	ctx := context.Background()
	for _, m := range messages {
		id := m.ProviderMessageID
		err := pgx.BeginFunc(ctx, s.s.Pool, func(tx pgx.Tx) error {
			_, err := ingest.StoreIn(ctx, tx, delivery.Event{
				Key: "fbl:" + id, Source: mta.Source, ConnectionID: m.ConnectionID.String(), At: s.s.Now(),
				ProviderMessageID: id, MessageID: id, Recipient: m.Recipient, Type: delivery.TypeComplained,
				FeedbackType: rep.FeedbackType, Identity: deref(m.SendingDomain),
				Mail: delivery.Mail{From: deref(m.FromAddress)},
			})
			return err
		})
		if err != nil {
			s.s.Log.Error("inbound: store the complaint", "error", err)
			return errTry
		}
	}
	return nil
}

// reports stores the DMARC reports in raw; a message without a readable
// report is dropped.
func (s *session) reports(raw []byte) error {
	reports, err := dmarc.Parse(bytes.NewReader(raw))
	if err != nil {
		s.s.Log.Info("inbound: dropped a message without a readable DMARC report", "error", err)
		return nil
	}
	n, err := dmarc.Store(context.Background(), s.s.Pool, reports, s.s.Now())
	if err != nil {
		s.s.Log.Error("inbound: store the DMARC reports", "error", err)
		return errTry
	}
	if n < len(reports) {
		s.s.Log.Info("inbound: skipped DMARC reports about other domains or already stored", "skipped", len(reports)-n)
	}
	return nil
}

// tlsReports stores the TLS reports in raw about the instance's inbound; a
// message without a readable report is dropped.
func (s *session) tlsReports(raw []byte) error {
	reports, err := tlsrpt.Parse(bytes.NewReader(raw))
	if err != nil {
		s.s.Log.Info("inbound: dropped a message without a readable TLS report", "error", err)
		return nil
	}
	n, err := tlsrpt.Store(context.Background(), s.s.Pool, s.s.Hostname, domains.Known(s.s.Pool), reports, s.s.Now())
	if err != nil {
		s.s.Log.Error("inbound: store the TLS reports", "error", err)
		return errTry
	}
	if n < len(reports) {
		s.s.Log.Info("inbound: skipped TLS reports about other domains or already stored", "skipped", len(reports)-n)
	}
	return nil
}

// recipientFor is the DSN recipient of the message's recipient, or the
// only recipient of a DSN about one address.
func recipientFor(dsn *bounce.DSN, recipient string) (bounce.Recipient, bool) {
	for _, r := range dsn.Recipients {
		if strings.EqualFold(r.FinalRecipient.Address, recipient) || strings.EqualFold(r.OriginalRecipient.Address, recipient) {
			return r, true
		}
	}
	if len(dsn.Recipients) == 1 {
		return dsn.Recipients[0], true
	}
	return bounce.Recipient{}, false
}

func (s *session) store(m store.Message, rcpt bounce.Recipient) error {
	reply, class := outcome(rcpt)
	id := m.ProviderMessageID
	ctx := context.Background()
	return pgx.BeginFunc(ctx, s.s.Pool, func(tx pgx.Tx) error {
		_, err := ingest.StoreIn(ctx, tx, delivery.Event{
			Key: "dsn:" + id, Source: mta.Source, ConnectionID: m.ConnectionID.String(), At: s.s.Now(),
			ProviderMessageID: id, MessageID: id, Recipient: m.Recipient, Type: delivery.TypeBounced,
			Reply: reply, Classification: class, Identity: deref(m.SendingDomain),
			Mail: delivery.Mail{From: deref(m.FromAddress)},
		})
		return err
	})
}

// outcome is the reply and the classification a DSN recipient reports.
func outcome(rcpt bounce.Recipient) (delivery.Reply, delivery.Classification) {
	reply := delivery.Reply{Text: rcpt.Diagnostic.Text, RemoteMTA: rcpt.RemoteMTA.Name}
	if r := rcpt.Diagnostic.Reply; r != nil {
		reply.Code, reply.Text = r.Code, r.Text()
		if !r.Status.IsZero() {
			reply.Enhanced = r.Status.String()
		}
	}
	if !rcpt.Status.IsZero() {
		reply.Enhanced = rcpt.Status.String()
	}
	res := rcpt.Classify()
	class := delivery.Classification{
		Failure: res.Failure, Category: res.Category, Retry: res.Retry, Suppression: res.Suppression,
		Code: reply.Enhanced, RulesVersion: res.RulesVersion,
	}
	if class.Code == "" && reply.Code != 0 && res.Category != bounce.CategoryUnknown {
		class.Code = strconv.Itoa(reply.Code)
	}
	return reply, class
}

func (s *session) Reset() { s.messages, s.dmarc, s.feedback, s.tls = nil, false, false, false }

func (s *session) Logout() error { return nil }

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
