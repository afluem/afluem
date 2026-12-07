// Package sending is the one send path of an API key: it checks an email,
// writes its RFC 5322 message and queues it through queue.Enqueuer.Submit,
// which applies the idempotency key, the suppression records, the key's
// hourly limit and open and click tracking. POST /v1/emails and every
// provider-compatible API under /compat call Send, or SendRaw for a
// message its sender wrote whole; none queues mail another way.
package sending

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/textproto"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/store"
)

// MaxRecipients is the most addresses to, cc and bcc hold together.
const MaxRecipients = 50

// Email is a message to send, in no provider's shape.
type Email struct {
	From    string
	To      []string
	Cc      []string
	Bcc     []string
	ReplyTo []string
	Subject string
	HTML    string
	Text    string
	// Headers are extra headers: X- names, List-Unsubscribe and
	// List-Unsubscribe-Post.
	Headers     map[string]string
	Attachments []Attachment
	// Topic and Transactional decide which suppression records apply.
	Topic         string
	Transactional bool
	// Pool names the IP pool; empty is the default pool.
	Pool string
}

// Attachment is a file the message carries. With a ContentID it is
// inline, for the HTML to reference as cid:<ContentID>.
type Attachment struct {
	Filename    string
	ContentType string
	ContentID   string
	Content     []byte
}

// Invalid is a request the send path refuses before it queues anything;
// its text says which field and why.
type Invalid string

func (e Invalid) Error() string { return string(e) }

// ErrUnavailable means the instance cannot sign mail: AFLUEM_SECRET_KEY is
// not set.
var ErrUnavailable = errors.New("sending needs AFLUEM_SECRET_KEY to sign with the domain's DKIM key")

var extraHeader = regexp.MustCompile(`^(X-[A-Za-z0-9-]+|List-Unsubscribe|List-Unsubscribe-Post)$`)

// Request is one send of an API key.
type Request struct {
	Key   store.ApiKey
	Email Email
	// Idempotency is the Idempotency-Key, empty for none, and Hash the
	// SHA-256 of the request it came with, in the caller's shape.
	Idempotency string
	Hash        []byte
}

// CheckIdempotencyKey refuses an Idempotency-Key header that is empty or
// longer than 256 characters.
func CheckIdempotencyKey(key string) error {
	if key == "" || len(key) > 256 {
		return Invalid("Idempotency-Key must be 1 to 256 characters")
	}
	return nil
}

// Send checks r's email, writes its message and queues one message per
// recipient that no suppression record stops. A nil enqueuer is
// ErrUnavailable.
func Send(ctx context.Context, enq *queue.Enqueuer, r Request, now time.Time) (queue.Submitted, error) {
	if r.Idempotency != "" {
		if err := CheckIdempotencyKey(r.Idempotency); err != nil {
			return queue.Submitted{}, err
		}
	}
	raw, to, err := Compose(r.Email, now)
	if err != nil {
		return queue.Submitted{}, err
	}
	if enq == nil {
		return queue.Submitted{}, ErrUnavailable
	}
	return enq.Submit(ctx, queue.Submission{
		Key: r.Key, Raw: raw, To: to, Pool: r.Email.Pool, Topic: r.Email.Topic,
		Transactional: r.Email.Transactional, Idempotency: r.Idempotency, Hash: r.Hash,
	})
}

// Raw is a message its sender wrote whole, such as a provider's MIME
// send, with the recipients of its envelope.
type Raw struct {
	Key     store.ApiKey
	Message []byte
	To      []string
}

// SendRaw queues r.Message to each of r.To, lowercased and deduplicated,
// as Send queues a composed message; the queue checks its From domain,
// size and line endings. Suppression records apply as to transactional
// mail.
func SendRaw(ctx context.Context, enq *queue.Enqueuer, r Raw) (queue.Submitted, error) {
	if len(r.To) == 0 || len(r.To) > MaxRecipients {
		return queue.Submitted{}, Invalid("to must hold 1 to 50 addresses")
	}
	var to []string
	if _, err := addresses("to", r.To, map[string]bool{}, &to); err != nil {
		return queue.Submitted{}, err
	}
	if _, err := mail.ReadMessage(bytes.NewReader(r.Message)); err != nil {
		return queue.Submitted{}, Invalid("message must be an RFC 5322 message: " + err.Error())
	}
	if enq == nil {
		return queue.Submitted{}, ErrUnavailable
	}
	return enq.Submit(ctx, queue.Submission{Key: r.Key, Raw: r.Message, To: to, Transactional: true})
}

// Failure is how an HTTP API answers a send error: its status, Afluem
// problem code (empty for the status's general one), detail and
// Retry-After seconds (0 for none). /v1 renders it as a problem, each
// compatible API in its provider's error shape.
type Failure struct {
	Status     int
	Code       string
	Detail     string
	RetryAfter int
}

// Problem codes of a send more precise than their status's.
const (
	CodePoolNotFound     = "pool_not_found"
	CodeSecretKeyMissing = "secret_key_missing"
)

// FailureOf is the answer to an error of Send; ok is false for an error
// the API answers as an internal one.
func FailureOf(err error, pool string) (Failure, bool) {
	if bad, ok := errors.AsType[Invalid](err); ok {
		return Failure{Status: http.StatusBadRequest, Detail: bad.Error()}, true
	}
	if limit, ok := errors.AsType[*queue.SourceLimitError](err); ok {
		return Failure{Status: http.StatusTooManyRequests, Detail: limit.Error(), RetryAfter: int(math.Ceil(limit.RetryAfter.Seconds()))}, true
	}
	if bad, ok := errors.AsType[*queue.SuppressionError](err); ok {
		return Failure{Status: http.StatusBadRequest, Detail: bad.Error()}, true
	}
	switch {
	case errors.Is(err, ErrUnavailable):
		return Failure{Status: http.StatusServiceUnavailable, Code: CodeSecretKeyMissing, Detail: err.Error()}, true
	case errors.Is(err, ips.ErrPoolNotFound):
		return Failure{Status: http.StatusUnprocessableEntity, Code: CodePoolNotFound, Detail: "no IP pool named " + pool}, true
	case errors.Is(err, queue.ErrKeyReused):
		return Failure{Status: http.StatusUnprocessableEntity, Detail: strings.TrimPrefix(err.Error(), "queue: ")}, true
	case errors.Is(err, queue.ErrKeyBusy):
		return Failure{Status: http.StatusConflict, Detail: strings.TrimPrefix(err.Error(), "queue: ") + "; retry to read its answer"}, true
	case errors.Is(err, queue.ErrAllSuppressed):
		return Failure{Status: http.StatusUnprocessableEntity, Detail: strings.TrimPrefix(err.Error(), "queue: ")}, true
	case errors.Is(err, queue.ErrUnknownDomain):
		return Failure{Status: http.StatusUnprocessableEntity, Detail: err.Error()}, true
	case errors.Is(err, queue.ErrTooLarge):
		return Failure{Status: http.StatusRequestEntityTooLarge, Detail: err.Error()}, true
	case errors.Is(err, queue.ErrRecipient), errors.Is(err, queue.ErrFrom), errors.Is(err, queue.ErrBareCR):
		return Failure{Status: http.StatusBadRequest, Detail: err.Error()}, true
	}
	return Failure{Status: http.StatusInternalServerError}, false
}

// SuppressedList names the suppressed recipients of a send with their
// reasons, for an error detail.
func SuppressedList(s []queue.Suppressed) string {
	parts := make([]string, len(s))
	for i, r := range s {
		parts[i] = r.To + " (" + r.Reason + ")"
	}
	return strings.Join(parts, ", ")
}

func address(field, value string) (*mail.Address, error) {
	a, err := mail.ParseAddress(value)
	if err != nil || !strings.Contains(a.Address, "@") {
		return nil, Invalid(field + " must be an email address")
	}
	return a, nil
}

func oneLine(field, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return Invalid(field + " must be one line")
	}
	return nil
}

// addresses parses the list field, adds each address not seen yet to
// rcpts, and answers the header value.
func addresses(field string, list []string, seen map[string]bool, rcpts *[]string) ([]string, error) {
	var header []string
	for _, v := range list {
		a, err := address(field, v)
		if err != nil {
			return nil, err
		}
		header = append(header, a.String())
		rcpt := strings.ToLower(a.Address)
		if !seen[rcpt] {
			seen[rcpt] = true
			*rcpts = append(*rcpts, rcpt)
		}
	}
	return header, nil
}

// Compose checks e and writes its RFC 5322 message, with the recipients
// of to, cc and bcc, lowercased and deduplicated. Bcc recipients are in
// no header.
func Compose(e Email, now time.Time) ([]byte, []string, error) {
	from, err := address("from", e.From)
	if err != nil {
		return nil, nil, err
	}
	if len(e.To) == 0 || len(e.To) > MaxRecipients {
		return nil, nil, Invalid("to must hold 1 to 50 addresses")
	}
	if len(e.To)+len(e.Cc)+len(e.Bcc) > MaxRecipients {
		return nil, nil, Invalid("to, cc and bcc must hold at most 50 addresses together")
	}
	var to []string
	seen := map[string]bool{}
	toHeader, err := addresses("to", e.To, seen, &to)
	if err != nil {
		return nil, nil, err
	}
	ccHeader, err := addresses("cc", e.Cc, seen, &to)
	if err != nil {
		return nil, nil, err
	}
	if _, err := addresses("bcc", e.Bcc, seen, &to); err != nil {
		return nil, nil, err
	}
	subject := strings.TrimSpace(e.Subject)
	if subject == "" {
		return nil, nil, Invalid("subject is required")
	}
	if err := oneLine("subject", subject); err != nil {
		return nil, nil, err
	}
	if e.HTML == "" && e.Text == "" {
		return nil, nil, Invalid("html or text is required")
	}
	_, domain, _ := strings.Cut(from.Address, "@")
	h := []string{
		"From: " + from.String(),
		"To: " + strings.Join(toHeader, ", "),
	}
	if len(ccHeader) > 0 {
		h = append(h, "Cc: "+strings.Join(ccHeader, ", "))
	}
	h = append(h,
		"Subject: "+mime.QEncoding.Encode("utf-8", subject),
		"Date: "+now.UTC().Format(time.RFC1123Z),
		"Message-ID: <"+uuid.NewString()+"@"+domain+">",
		"MIME-Version: 1.0",
	)
	var replyTo []string
	for _, r := range e.ReplyTo {
		if r == "" {
			continue
		}
		a, err := address("reply_to", r)
		if err != nil {
			return nil, nil, err
		}
		replyTo = append(replyTo, a.String())
	}
	if len(replyTo) > 0 {
		h = append(h, "Reply-To: "+strings.Join(replyTo, ", "))
	}
	names := make([]string, 0, len(e.Headers))
	for name := range e.Headers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := e.Headers[name]
		if !extraHeader.MatchString(name) {
			return nil, nil, Invalid("header " + name + " is not allowed; use X- headers, List-Unsubscribe or List-Unsubscribe-Post")
		}
		if err := oneLine("header "+name, value); err != nil {
			return nil, nil, err
		}
		h = append(h, textproto.CanonicalMIMEHeaderKey(name)+": "+value)
	}

	bodyHeader, body, err := bodyPart(e.HTML, e.Text)
	if err != nil {
		return nil, nil, err
	}
	var msg bytes.Buffer
	for _, line := range h {
		msg.WriteString(line + "\r\n")
	}
	if len(e.Attachments) == 0 {
		for _, line := range bodyHeader {
			msg.WriteString(line + "\r\n")
		}
		msg.WriteString("\r\n")
		msg.Write(body)
		return msg.Bytes(), to, nil
	}
	mw := multipart.NewWriter(&msg)
	msg.WriteString("Content-Type: multipart/mixed; boundary=" + mw.Boundary() + "\r\n\r\n")
	header := textproto.MIMEHeader{}
	for _, line := range bodyHeader {
		name, value, _ := strings.Cut(line, ": ")
		header.Set(name, value)
	}
	w, err := mw.CreatePart(header)
	if err != nil {
		return nil, nil, err
	}
	if _, err := w.Write(body); err != nil {
		return nil, nil, err
	}
	for i, a := range e.Attachments {
		if err := attach(mw, i, a); err != nil {
			return nil, nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, nil, err
	}
	return msg.Bytes(), to, nil
}

// bodyPart is the header lines and the content of the text and HTML
// bodies: one quoted-printable part, or both as multipart/alternative.
func bodyPart(html, text string) ([]string, []byte, error) {
	if html == "" || text == "" {
		kind, body := "text/plain", text
		if html != "" {
			kind, body = "text/html", html
		}
		var b bytes.Buffer
		if err := writeQP(&b, body); err != nil {
			return nil, nil, err
		}
		return []string{"Content-Type: " + kind + "; charset=utf-8", "Content-Transfer-Encoding: quoted-printable"}, b.Bytes(), nil
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for _, part := range []struct{ kind, body string }{{"text/plain", text}, {"text/html", html}} {
		w, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.kind + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, nil, err
		}
		if err := writeQP(w, part.body); err != nil {
			return nil, nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, nil, err
	}
	return []string{"Content-Type: multipart/alternative; boundary=" + mw.Boundary()}, b.Bytes(), nil
}

var contentID = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+/=?^_{|}~.@-]{1,200}$`)

func attach(mw *multipart.Writer, i int, a Attachment) error {
	field := fmt.Sprintf("attachments[%d]", i)
	name := strings.TrimSpace(a.Filename)
	if name == "" {
		return Invalid(field + ".filename is required")
	}
	if strings.ContainsAny(name, "\r\n\"\\") || len(name) > 255 {
		return Invalid(field + ".filename must be one line of at most 255 characters without quotes or backslashes")
	}
	kind := a.ContentType
	if kind == "" {
		kind = mime.TypeByExtension(path.Ext(name))
	}
	if kind == "" {
		kind = "application/octet-stream"
	}
	if media, _, err := mime.ParseMediaType(kind); err != nil || !strings.Contains(media, "/") || strings.ContainsAny(kind, "\r\n") {
		return Invalid(field + ".content_type must be a media type, such as application/pdf")
	}
	disposition := "attachment"
	header := textproto.MIMEHeader{"Content-Type": {kind}, "Content-Transfer-Encoding": {"base64"}}
	if a.ContentID != "" {
		if !contentID.MatchString(a.ContentID) {
			return Invalid(field + ".content_id must be 1 to 200 characters of letters, digits and . @ - _")
		}
		disposition = "inline"
		header.Set("Content-ID", "<"+a.ContentID+">")
	}
	header.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w, err := mw.CreatePart(header)
	if err != nil {
		return err
	}
	encoded := base64.StdEncoding.EncodeToString(a.Content)
	for len(encoded) > 76 {
		if _, err := w.Write([]byte(encoded[:76] + "\r\n")); err != nil {
			return err
		}
		encoded = encoded[76:]
	}
	_, err = w.Write([]byte(encoded + "\r\n"))
	return err
}

func writeQP(w interface{ Write([]byte) (int, error) }, body string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := qp.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))); err != nil {
		return err
	}
	return qp.Close()
}
