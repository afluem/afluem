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

	"github.com/afluem/suppression"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
)

const idempotencyWindow = 24 * time.Hour

type apiKeyContext struct{}

// authenticate lets SendEmail through only with an active API key, which
// it puts in the context; every other operation passes unchanged.
func authenticate(srv Server) StrictMiddlewareFunc {
	return func(f StrictHandlerFunc, operationID string) StrictHandlerFunc {
		if operationID != "SendEmail" {
			return f
		}
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			note := requestlog.NoteOf(ctx)
			note.SetSource(requestlog.SourceAPIKey)
			key, err := apikeys.Authenticate(ctx, store.New(srv.pool), r.Header.Get("Authorization"), time.Now())
			if errors.Is(err, apikeys.ErrUnauthorized) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="afluem"`)
				return nil, problem{http.StatusUnauthorized, "send an active API key as Authorization: Bearer <key>"}
			}
			if err != nil {
				return nil, fmt.Errorf("authenticate: %w", err)
			}
			note.SetActor(requestlog.Actor{Type: requestlog.ActorAPIKey, ID: key.ID.String(), Name: key.Name})
			return f(context.WithValue(ctx, apiKeyContext{}, key), w, r, request)
		}
	}
}

var extraHeader = regexp.MustCompile(`^(X-[A-Za-z0-9-]+|List-Unsubscribe|List-Unsubscribe-Post)$`)

// SendEmail queues one message per recipient that no record stops.
func (s Server) SendEmail(ctx context.Context, req SendEmailRequestObject) (SendEmailResponseObject, error) {
	key, ok := ctx.Value(apiKeyContext{}).(store.ApiKey)
	if !ok {
		return nil, problem{http.StatusUnauthorized, "send an active API key as Authorization: Bearer <key>"}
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
	now := time.Now()
	q := store.New(s.pool)
	if idem != "" {
		prior, err := q.GetIdempotencyKey(ctx, store.GetIdempotencyKeyParams{ApiKeyID: key.ID, Key: idem, Since: ts(now.Add(-idempotencyWindow))})
		switch {
		case err == nil:
			return replay(prior, hash[:])
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, fmt.Errorf("send email: idempotency: %w", err)
		}
	}

	raw, to, err := composeEmail(b, now)
	if err != nil {
		return nil, err
	}
	if s.instance.Enqueuer == nil {
		return nil, problem{http.StatusServiceUnavailable, "sending needs AFLUEM_SECRET_KEY to sign with the domain's DKIM key"}
	}
	var poolID pgtype.UUID
	if b.IpPool != nil && *b.IpPool != "" {
		pool, err := q.GetIPPoolByName(ctx, *b.IpPool)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, unprocessable("no IP pool named " + *b.IpPool)
		}
		if err != nil {
			return nil, fmt.Errorf("send email: pool: %w", err)
		}
		poolID = pool.ID
	}

	out := EmailQueued{Data: []QueuedEmail{}, Suppressed: []SuppressedRecipient{}}
	list := suppressions.New(s.pool)
	var send []string
	for _, rcpt := range to {
		d, err := list.Check(ctx, suppression.Request{
			Tenant: suppressions.Tenant, Recipient: rcpt, Topic: deref(b.Topic),
			Transactional: b.Category == nil || *b.Category != EmailRequestCategoryMarketing,
		})
		if err != nil {
			return nil, badRequest(err.Error())
		}
		if d.Status == suppression.StatusSuppressed && len(d.Matches) > 0 {
			out.Suppressed = append(out.Suppressed, SuppressedRecipient{To: rcpt, Reason: SuppressionReason(d.Matches[0].Reason)})
			continue
		}
		send = append(send, rcpt)
	}
	if len(send) == 0 {
		return nil, unprocessable("every recipient is suppressed: " + suppressedList(out.Suppressed))
	}

	_, err = s.instance.Enqueuer.Enqueue(ctx, mta.Message{
		Raw: raw, To: send, PoolID: poolID,
		Origin: mta.Origin{Type: string(SourceTypeApiKey), ID: key.ID.String(), MessagesPerHour: int(deref(key.MessagesPerHour))},
		Within: func(ctx context.Context, tx pgx.Tx, queued []mta.Queued) error {
			for _, row := range queued {
				out.Data = append(out.Data, QueuedEmail{Id: row.MessageID, To: row.Recipient})
			}
			if idem == "" {
				return nil
			}
			tq := store.New(tx)
			before := ts(now.Add(-idempotencyWindow))
			if err := tq.DeleteExpiredIdempotencyKey(ctx, store.DeleteExpiredIdempotencyKeyParams{ApiKeyID: key.ID, Key: idem, Before: before}); err != nil {
				return err
			}
			if err := tq.DeleteExpiredIdempotencyKeys(ctx, before); err != nil {
				return err
			}
			response, err := json.Marshal(out)
			if err != nil {
				return err
			}
			return tq.InsertIdempotencyKey(ctx, store.InsertIdempotencyKeyParams{ApiKeyID: key.ID, Key: idem, RequestHash: hash[:], Response: response, At: ts(now)})
		},
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return nil, conflict("another request with this Idempotency-Key is still running or just finished; retry to read its answer")
	}
	if limit, ok := errors.AsType[*mta.SourceLimitError](err); ok {
		return nil, tooMany{limit.Error(), int(math.Ceil(limit.RetryAfter.Seconds()))}
	}
	switch {
	case errors.Is(err, mta.ErrUnknownDomain):
		return nil, unprocessable(err.Error())
	case errors.Is(err, mta.ErrTooLarge):
		return nil, problem{http.StatusRequestEntityTooLarge, err.Error()}
	case errors.Is(err, mta.ErrRecipient), errors.Is(err, mta.ErrFrom), errors.Is(err, mta.ErrBareCR):
		return nil, badRequest(err.Error())
	case err != nil:
		return nil, fmt.Errorf("send email: %w", err)
	}
	for _, m := range out.Data {
		requestlog.NoteOf(ctx).AddMessages(m.Id)
	}
	return SendEmail202JSONResponse{Body: out}, nil
}

func replay(prior store.IdempotencyKey, hash []byte) (SendEmailResponseObject, error) {
	if !bytes.Equal(prior.RequestHash, hash) {
		return nil, unprocessable("this Idempotency-Key was used with a different request in the last 24 hours")
	}
	var out EmailQueued
	if err := json.Unmarshal(prior.Response, &out); err != nil {
		return nil, fmt.Errorf("send email: stored answer: %w", err)
	}
	return SendEmail202JSONResponse{Body: out, Headers: SendEmail202ResponseHeaders{IdempotentReplayed: new("true")}}, nil
}

func suppressedList(s []SuppressedRecipient) string {
	parts := make([]string, len(s))
	for i, r := range s {
		parts[i] = r.To + " (" + string(r.Reason) + ")"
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
	html, text := deref(b.Html), deref(b.Text)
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
