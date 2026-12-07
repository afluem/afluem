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
	"io"
	"log/slog"
	"net"
	"strings"

	"github.com/afluem/bounce"
	"github.com/emersion/go-smtp"
	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/arf"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/listeners"
	"github.com/afluem/afluem/internal/port"
)

// MaxMessageBytes is the largest message the listener takes, and the
// most of a DMARC or TLS report message it reads.
const MaxMessageBytes = 10 << 20

// MaxNotificationBytes is the most of a bounce or a feedback report the
// listener reads: their report parts come first, so the rest, often a
// copy of the original message, is received and discarded.
const MaxNotificationBytes = 1 << 20

// MaxRecipients is the most RCPT commands one message takes.
const MaxRecipients = 10

// Server takes inbound mail on one listener.
type Server struct {
	// Port finds the messages the bounces name and stores what the
	// listener takes.
	Port port.Inbound
	// Hostname is the name the listener gives in its greeting.
	Hostname string
	// Certificate returns the certificate STARTTLS presents.
	Certificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	Log         *slog.Logger
	// Listening, when set, is called once the listener listens, to record
	// it in the instance settings as Listener; it returns at once.
	Listening func(ctx context.Context, l net.Listener)
}

// Listener describes the inbound listener in the instance settings.
var Listener = listeners.Listener{Name: "smtp", TLS: "starttls_optional", Auth: "none", MaxMessageBytes: MaxMessageBytes}

// Serve accepts connections on l until ctx ends.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	srv := listeners.SMTP{Name: "inbound", Hostname: s.Hostname, Certificate: s.Certificate, MaxMessageBytes: MaxMessageBytes, MaxRecipients: MaxRecipients, Log: s.Log}
	var listening func()
	if s.Listening != nil {
		listening = func() { s.Listening(ctx, l) }
	}
	return srv.Serve(ctx, l, backend{s}, listening)
}

type backend struct{ s *Server }

func (b backend) NewSession(*smtp.Conn) (smtp.Session, error) { return &session{s: b.s}, nil }

type session struct {
	s        *Server
	messages []port.Sent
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
	case strings.EqualFold(addr, port.DMARCAddress(s.s.Hostname)):
		s.dmarc = true
		return nil
	case strings.EqualFold(addr, FeedbackAddress(s.s.Hostname)):
		s.feedback = true
		return nil
	case strings.EqualFold(addr, port.TLSReportAddress(s.s.Hostname)):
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
func (s *session) sent(addr string) (port.Sent, bool, error) {
	id, domain, ok := ReturnPath(addr)
	if !ok {
		return port.Sent{}, false, nil
	}
	return s.s.Port.Sent(context.Background(), id, domain)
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
// correct it. It keeps MaxNotificationBytes of a message to a return path
// or the feedback address, and MaxMessageBytes of one to a report address.
func (s *session) Data(r io.Reader) error {
	if len(s.messages) == 0 && !s.dmarc && !s.feedback && !s.tls {
		return &smtp.SMTPError{Code: 503, EnhancedCode: smtp.EnhancedCode{5, 5, 1}, Message: "Send RCPT TO first"}
	}
	limit := int64(MaxNotificationBytes)
	if s.dmarc || s.tls {
		limit = MaxMessageBytes
	}
	var raw bytes.Buffer
	if _, err := io.Copy(&raw, io.LimitReader(r, limit)); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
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
		messages = []port.Sent{m}
	}
	for _, m := range messages {
		if err := s.s.Port.Complaint(context.Background(), m, rep.FeedbackType); err != nil {
			s.s.Log.Error("inbound: store the complaint", "error", err)
			return errTry
		}
	}
	return nil
}

// reports stores the DMARC reports in raw; a message without a readable
// report is dropped.
func (s *session) reports(raw []byte) error {
	return s.handOver("DMARC", s.s.Port.DMARCReports, raw)
}

// tlsReports stores the TLS reports in raw about the instance's inbound; a
// message without a readable report is dropped.
func (s *session) tlsReports(raw []byte) error {
	return s.handOver("TLS", s.s.Port.TLSReports, raw)
}

func (s *session) handOver(kind string, store func(context.Context, []byte) (int, int, error), raw []byte) error {
	n, read, err := store(context.Background(), raw)
	switch {
	case errors.Is(err, port.ErrUnreadable):
		s.s.Log.Info("inbound: dropped a message without a readable "+kind+" report", "error", err)
		return nil
	case err != nil:
		s.s.Log.Error("inbound: store the "+kind+" reports", "error", err)
		return errTry
	case n < read:
		s.s.Log.Info("inbound: skipped "+kind+" reports about other domains or already stored", "skipped", read-n)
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

func (s *session) store(m port.Sent, rcpt bounce.Recipient) error {
	reply, class := outcome(rcpt)
	return s.s.Port.Bounce(context.Background(), m, reply, class)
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
	return reply, delivery.Classify(rcpt.Classify(), reply.Enhanced, reply.Code)
}

func (s *session) Reset() { s.messages, s.dmarc, s.feedback, s.tls = nil, false, false, false }

func (s *session) Logout() error { return nil }
