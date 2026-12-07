package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/sending"
	"github.com/afluem/afluem/internal/store"
)

type apiKeyContext struct{}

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
		if err := sending.CheckIdempotencyKey(idem); err != nil {
			return nil, badRequest(err.Error())
		}
	}
	body, _ := json.Marshal(b)
	hash := sha256.Sum256(body)
	email := sending.Email{
		From: b.From, To: b.To, Subject: b.Subject, HTML: store.Deref(b.Html), Text: store.Deref(b.Text),
		Topic: store.Deref(b.Topic), Pool: store.Deref(b.IpPool),
		Transactional: b.Category == nil || *b.Category != EmailRequestCategoryMarketing,
	}
	if b.ReplyTo != nil {
		email.ReplyTo = []string{*b.ReplyTo}
	}
	if b.Headers != nil {
		email.Headers = *b.Headers
	}
	res, err := sending.Send(ctx, s.instance.Enqueuer, sending.Request{Key: key, Email: email, Idempotency: idem, Hash: hash[:]}, time.Now())
	if err != nil {
		return nil, sendError(err, email.Pool, res)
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

// sendError answers an error of sending.Send as a problem.
func sendError(err error, pool string, res queue.Submitted) error {
	f, ok := sending.FailureOf(err, pool)
	if !ok {
		return fmt.Errorf("send email: %w", err)
	}
	if errors.Is(err, queue.ErrAllSuppressed) {
		f.Detail = "every recipient is suppressed: " + sending.SuppressedList(res.Suppressed)
	}
	if f.RetryAfter > 0 {
		return tooMany{f.Detail, f.RetryAfter}
	}
	return problem{f.Status, f.Code, f.Detail}
}
