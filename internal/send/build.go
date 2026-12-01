package send

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/delivery"
)

// Item is what Build renders: one outbox row with its send and the
// settings of its connection.
type Item struct {
	// OutboxID is the outbox row; it is the local part of Message-ID and
	// of the VERP return path.
	OutboxID     string
	SendID       string
	ConnectionID string
	Recipient    string
	Fields       map[string]string
	// UnsubscribeURL, when set, becomes List-Unsubscribe with one-click
	// List-Unsubscribe-Post (RFC 8058) and fills {unsubscribe_url}.
	UnsubscribeURL string
	Headers        map[string]string

	Subject string
	HTML    string
	Text    string
	From    string
	ReplyTo string
	Topic   string

	// BounceDomain, when set, makes the envelope sender
	// b+<OutboxID>@<BounceDomain> (VERP), so a bounce names the outbox row
	// it answers; when empty the envelope sender is the From address.
	BounceDomain string
}

// Signer signs a built message, such as with DKIM. It returns the message
// with its signature header fields added.
type Signer interface {
	Sign(raw []byte) ([]byte, error)
}

// Builder renders outbox rows into messages.
type Builder struct {
	// Signer signs each message; nil leaves signing to the relay or the
	// provider, as Amazon SES Easy DKIM does.
	Signer Signer
	// Now returns the Date of each message; nil means time.Now.
	Now func() time.Time
}

var mergeField = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)

// reserved are the header fields Build writes; Item.Headers cannot set
// them.
var reserved = []string{
	"Bcc", "Cc", "Content-Transfer-Encoding", "Content-Type", "Date", "Feedback-Id", "From",
	"List-Unsubscribe", "List-Unsubscribe-Post", "Message-Id", "Mime-Version", "Reply-To",
	"Return-Path", "Sender", "Subject", "To",
}

// Build renders it into an RFC 5322 message: multipart/alternative with
// the plain text then the HTML, both UTF-8 and quoted-printable, each with
// its merge fields replaced (values HTML-escaped in the HTML); a merge
// field without a value stays as written. The header carries Message-ID
// <OutboxID@sending domain>, List-Unsubscribe and List-Unsubscribe-Post
// when there is an unsubscribe URL, and Feedback-ID
// <send>:<connection>:<topic>:afluem.
func (b *Builder) Build(it Item) (delivery.Message, error) {
	from, err := mail.ParseAddress(it.From)
	if err != nil {
		return delivery.Message{}, fmt.Errorf("send: from: %w", err)
	}
	_, domain, ok := strings.Cut(from.Address, "@")
	if !ok || domain == "" {
		return delivery.Message{}, errors.New("send: from has no domain")
	}
	to, err := mail.ParseAddress(it.Recipient)
	if err != nil {
		return delivery.Message{}, fmt.Errorf("send: recipient: %w", err)
	}
	if it.OutboxID == "" {
		return delivery.Message{}, errors.New("send: an outbox id is required")
	}
	values := make(map[string]string, len(it.Fields)+1)
	for k, v := range it.Fields {
		values[k] = v
	}
	if it.UnsubscribeURL != "" {
		if !strings.HasPrefix(it.UnsubscribeURL, "https://") || strings.ContainsAny(it.UnsubscribeURL, "\r\n<> ") {
			return delivery.Message{}, errors.New("send: the unsubscribe URL is not an https URL")
		}
		if _, set := values["unsubscribe_url"]; !set {
			values["unsubscribe_url"] = it.UnsubscribeURL
		}
	}

	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	var h header
	h.add("From", from.String())
	h.add("To", (&mail.Address{Address: to.Address}).String())
	if it.ReplyTo != "" {
		rt, err := mail.ParseAddress(it.ReplyTo)
		if err != nil {
			return delivery.Message{}, fmt.Errorf("send: reply-to: %w", err)
		}
		h.add("Reply-To", rt.String())
	}
	h.add("Subject", mime.QEncoding.Encode("utf-8", oneLine(merge(it.Subject, values, false))))
	h.add("Date", now().UTC().Format(time.RFC1123Z))
	h.add("Message-ID", "<"+it.OutboxID+"@"+domain+">")
	h.add("MIME-Version", "1.0")
	if it.UnsubscribeURL != "" {
		h.add("List-Unsubscribe", "<"+it.UnsubscribeURL+">")
		h.add("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
	}
	h.add("Feedback-ID", feedbackID(it))
	extra := make([]string, 0, len(it.Headers))
	for k := range it.Headers {
		extra = append(extra, k)
	}
	slices.Sort(extra)
	for _, k := range extra {
		name := textproto.CanonicalMIMEHeaderKey(k)
		if !validFieldName(k) || slices.Contains(reserved, name) {
			return delivery.Message{}, fmt.Errorf("send: header field %q cannot be set", k)
		}
		v := it.Headers[k]
		if strings.ContainsAny(v, "\r\n") {
			return delivery.Message{}, fmt.Errorf("send: header field %s has a line break", name)
		}
		h.add(k, mime.QEncoding.Encode("utf-8", v))
	}

	boundary, err := randomBoundary()
	if err != nil {
		return delivery.Message{}, err
	}
	h.add("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.SetBoundary(boundary); err != nil {
		return delivery.Message{}, fmt.Errorf("send: boundary: %w", err)
	}
	if err := part(mw, "text/plain; charset=utf-8", merge(it.Text, values, false)); err != nil {
		return delivery.Message{}, err
	}
	if err := part(mw, "text/html; charset=utf-8", merge(it.HTML, values, true)); err != nil {
		return delivery.Message{}, err
	}
	if err := mw.Close(); err != nil {
		return delivery.Message{}, fmt.Errorf("send: close multipart: %w", err)
	}

	raw := append(h.buf.Bytes(), "\r\n"...)
	raw = append(raw, body.Bytes()...)
	if b.Signer != nil {
		if raw, err = b.Signer.Sign(raw); err != nil {
			return delivery.Message{}, fmt.Errorf("send: sign: %w", err)
		}
	}
	envelope := from.Address
	if it.BounceDomain != "" {
		envelope = "b+" + it.OutboxID + "@" + it.BounceDomain
	}
	return delivery.Message{ID: it.OutboxID, From: envelope, To: []string{to.Address}, Raw: raw}, nil
}

type header struct{ buf bytes.Buffer }

func (h *header) add(name, value string) {
	h.buf.WriteString(name)
	h.buf.WriteString(": ")
	h.buf.WriteString(value)
	h.buf.WriteString("\r\n")
}

func part(mw *multipart.Writer, contentType, content string) error {
	w, err := mw.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {contentType},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return fmt.Errorf("send: create part: %w", err)
	}
	qp := quotedprintable.NewWriter(w)
	if _, err := qp.Write([]byte(content)); err != nil {
		return fmt.Errorf("send: write part: %w", err)
	}
	if err := qp.Close(); err != nil {
		return fmt.Errorf("send: write part: %w", err)
	}
	return nil
}

// merge replaces each {field} that has a value; escape HTML-escapes the
// values.
func merge(s string, values map[string]string, escape bool) string {
	return mergeField.ReplaceAllStringFunc(s, func(m string) string {
		v, ok := values[m[1:len(m)-1]]
		if !ok {
			return m
		}
		if escape {
			return html.EscapeString(v)
		}
		return v
	})
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func feedbackID(it Item) string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == ':' || r <= ' ' || r > '~' {
				return '-'
			}
			return r
		}, s)
	}
	topic := it.Topic
	if topic == "" {
		topic = "none"
	}
	return clean(it.SendID) + ":" + clean(it.ConnectionID) + ":" + clean(topic) + ":afluem"
}

func validFieldName(k string) bool {
	if k == "" {
		return false
	}
	for _, r := range k {
		if r <= ' ' || r > '~' || r == ':' {
			return false
		}
	}
	return true
}

func randomBoundary() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("send: boundary: %w", err)
	}
	return "afluem-" + hex.EncodeToString(b[:]), nil
}

type sent struct {
	delivery.Mail
	domain  string
	headers []byte
}

// sentMail reads what a built message says about itself: the envelope
// sender, the decoded Subject, the Message-ID, the domain of From and the
// header fields in order, unfolded.
func sentMail(m delivery.Message) sent {
	out := sent{Mail: delivery.Mail{From: m.From}}
	head, _, _ := bytes.Cut(m.Raw, []byte("\r\n\r\n"))
	var fields []delivery.Header
	for _, line := range strings.Split(string(head), "\r\n") {
		if line == "" {
			continue
		}
		if (line[0] == ' ' || line[0] == '\t') && len(fields) > 0 {
			fields[len(fields)-1].Value += " " + strings.TrimSpace(line)
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields = append(fields, delivery.Header{Name: name, Value: strings.TrimSpace(value)})
	}
	dec := new(mime.WordDecoder)
	for _, f := range fields {
		switch strings.ToLower(f.Name) {
		case "subject":
			if s, err := dec.DecodeHeader(f.Value); err == nil {
				out.Subject = s
			} else {
				out.Subject = f.Value
			}
		case "message-id":
			out.HeaderMessageID = f.Value
		case "from":
			if a, err := mail.ParseAddress(f.Value); err == nil {
				_, d, _ := strings.Cut(a.Address, "@")
				out.domain = strings.ToLower(d)
			}
		}
	}
	out.Headers = fields
	if len(fields) > 0 {
		if b, err := json.Marshal(fields); err == nil {
			out.headers = b
		}
	}
	return out
}
