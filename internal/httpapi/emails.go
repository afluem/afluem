package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/textproto"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/store"
)

type apiKeyContext struct{}

var extraHeader = regexp.MustCompile(`^(X-[A-Za-z0-9-]+|List-Unsubscribe|List-Unsubscribe-Post)$`)

// SendEmail queues one message per recipient that no record stops.
func (s Server) SendEmail(ctx context.Context, req SendEmailRequestObject) (SendEmailResponseObject, error) {
	key, ok := ctx.Value(apiKeyContext{}).(store.ApiKey)
	if !ok {
		return nil, problem{http.StatusUnauthorized, "", errNoKey.Error()}
	}
	b := req.Body
	if b == nil {
		return nil, badRequest("from, to and subject are required")
	}
	idem := ""
	if req.Params.IdempotencyKey != nil {
		idem = *req.Params.IdempotencyKey
		if idem == "" || len(idem) > 256 {
			return nil, badRequest("Idempotency-Key must be 1 to 256 characters")
		}
	}
	body, _ := json.Marshal(b)
	hash := sha256.Sum256(body)
	raw, to, err := composeEmail(b, time.Now())
	if err != nil {
		return nil, err
	}
	if s.instance.Enqueuer == nil {
		return nil, problem{http.StatusServiceUnavailable, codeSecretKeyMissing, "sending needs AFLUEM_SECRET_KEY to sign with the domain's DKIM key"}
	}
	res, err := s.instance.Enqueuer.Submit(ctx, queue.Submission{
		Key: key, Raw: raw, To: to, Pool: store.Deref(b.IpPool), Topic: store.Deref(b.Topic),
		Transactional: b.Category == nil || *b.Category != EmailRequestCategoryMarketing,
		Idempotency:   idem, Hash: hash[:],
	})
	if limit, ok := errors.AsType[*queue.SourceLimitError](err); ok {
		return nil, tooMany{limit.Error(), int(math.Ceil(limit.RetryAfter.Seconds()))}
	}
	if bad, ok := errors.AsType[*queue.SuppressionError](err); ok {
		return nil, badRequest(bad.Error())
	}
	switch {
	case errors.Is(err, ips.ErrPoolNotFound):
		return nil, poolError(*b.IpPool, http.StatusUnprocessableEntity, err)
	case errors.Is(err, queue.ErrKeyReused):
		return nil, unprocessable(err.Error()[len("queue: "):])
	case errors.Is(err, queue.ErrKeyBusy):
		return nil, conflict(err.Error()[len("queue: "):] + "; retry to read its answer")
	case errors.Is(err, queue.ErrAllSuppressed):
		return nil, unprocessable("every recipient is suppressed: " + suppressedList(res.Suppressed))
	case errors.Is(err, queue.ErrUnknownDomain):
		return nil, unprocessable(err.Error())
	case errors.Is(err, queue.ErrTooLarge):
		return nil, problem{http.StatusRequestEntityTooLarge, "", err.Error()}
	case errors.Is(err, queue.ErrRecipient), errors.Is(err, queue.ErrFrom), errors.Is(err, queue.ErrBareCR):
		return nil, badRequest(err.Error())
	case err != nil:
		return nil, fmt.Errorf("send email: %w", err)
	}
	out := EmailQueued{Data: make([]QueuedEmail, 0, len(res.Data)), Suppressed: make([]SuppressedRecipient, 0, len(res.Suppressed))}
	for _, a := range res.Data {
		out.Data = append(out.Data, QueuedEmail{Id: a.ID, To: a.To})
	}
	for _, r := range res.Suppressed {
		out.Suppressed = append(out.Suppressed, SuppressedRecipient{To: r.To, Reason: SuppressionReason(r.Reason)})
	}
	if res.Replayed {
		return SendEmail202JSONResponse{Body: out, Headers: SendEmail202ResponseHeaders{IdempotentReplayed: new("true")}}, nil
	}
	for _, m := range out.Data {
		requestlog.NoteOf(ctx).AddMessages(m.Id)
	}
	return SendEmail202JSONResponse{Body: out}, nil
}

func suppressedList(s []queue.Suppressed) string {
	parts := make([]string, len(s))
	for i, r := range s {
		parts[i] = r.To + " (" + r.Reason + ")"
	}
	return strings.Join(parts, ", ")
}
func address(field, value string) (*mail.Address, error) {
	a, err := mail.ParseAddress(value)
	if err != nil || !strings.Contains(a.Address, "@") {
		return nil, badRequest(field + " must be an email address")
	}
	return a, nil
}

func oneLine(field, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return badRequest(field + " must be one line")
	}
	return nil
}

// composeEmail validates the request and writes the RFC 5322 message,
// with the recipients' lowercased addresses, deduplicated.
func composeEmail(b *EmailRequest, now time.Time) ([]byte, []string, error) {
	from, err := address("from", b.From)
	if err != nil {
		return nil, nil, err
	}
	if len(b.To) == 0 || len(b.To) > 50 {
		return nil, nil, badRequest("to must hold 1 to 50 addresses")
	}
	var to []string
	var toHeader []string
	seen := map[string]bool{}
	for _, t := range b.To {
		a, err := address("to", t)
		if err != nil {
			return nil, nil, err
		}
		rcpt := strings.ToLower(a.Address)
		if seen[rcpt] {
			continue
		}
		seen[rcpt] = true
		to = append(to, rcpt)
		toHeader = append(toHeader, a.String())
	}
	subject := strings.TrimSpace(b.Subject)
	if subject == "" {
		return nil, nil, badRequest("subject is required")
	}
	if err := oneLine("subject", subject); err != nil {
		return nil, nil, err
	}
	html, text := store.Deref(b.Html), store.Deref(b.Text)
	if html == "" && text == "" {
		return nil, nil, badRequest("html or text is required")
	}
	_, domain, _ := strings.Cut(from.Address, "@")
	h := []string{
		"From: " + from.String(),
		"To: " + strings.Join(toHeader, ", "),
		"Subject: " + mime.QEncoding.Encode("utf-8", subject),
		"Date: " + now.UTC().Format(time.RFC1123Z),
		"Message-ID: <" + uuid.NewString() + "@" + domain + ">",
		"MIME-Version: 1.0",
	}
	if b.ReplyTo != nil && *b.ReplyTo != "" {
		r, err := address("reply_to", *b.ReplyTo)
		if err != nil {
			return nil, nil, err
		}
		h = append(h, "Reply-To: "+r.String())
	}
	if b.Headers != nil {
		names := make([]string, 0, len(*b.Headers))
		for name := range *b.Headers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			value := (*b.Headers)[name]
			if !extraHeader.MatchString(name) {
				return nil, nil, badRequest("header " + name + " is not allowed; use X- headers, List-Unsubscribe or List-Unsubscribe-Post")
			}
			if err := oneLine("header "+name, value); err != nil {
				return nil, nil, err
			}
			h = append(h, textproto.CanonicalMIMEHeaderKey(name)+": "+value)
		}
	}

	var msg bytes.Buffer
	for _, line := range h {
		msg.WriteString(line + "\r\n")
	}
	switch {
	case html != "" && text != "":
		mw := multipart.NewWriter(&msg)
		msg.WriteString("Content-Type: multipart/alternative; boundary=" + mw.Boundary() + "\r\n\r\n")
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
	default:
		kind, body := "text/plain", text
		if html != "" {
			kind, body = "text/html", html
		}
		msg.WriteString("Content-Type: " + kind + "; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
		if err := writeQP(&msg, body); err != nil {
			return nil, nil, err
		}
	}
	return msg.Bytes(), to, nil
}

func writeQP(w interface{ Write([]byte) (int, error) }, body string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := qp.Write([]byte(strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n"))); err != nil {
		return err
	}
	return qp.Close()
}
