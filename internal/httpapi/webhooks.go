package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

const allEvents = "message.*"

func webhookOf(e webhooks.Endpoint) Webhook {
	w := e.Webhook
	out := Webhook{
		Id:            w.ID.String(),
		Url:           w.Url,
		Format:        WebhookFormat(w.Format),
		Status:        WebhookStatusEnabled,
		Events:        w.Events,
		SecretHint:    w.SecretHint,
		Deliveries24h: 0,
		CreatedAt:     w.CreatedAt.Time.UTC(),
	}
	out.Retry.Tries = len(webhooks.Schedule)
	out.Retry.WindowSeconds = int(webhooks.Window / time.Second)
	if w.DisabledAt.Valid {
		out.Status = WebhookStatusDisabled
		at := w.DisabledAt.Time.UTC()
		out.DisabledAt = &at
		if w.DisabledReason != nil {
			r := WebhookDisabledReason(*w.DisabledReason)
			out.DisabledReason = &r
		}
	}
	if r := e.Stats; r.Deliveries > 0 {
		out.Deliveries24h = int(r.Deliveries)
		rate := float32(r.Delivered) / float32(r.Deliveries)
		out.SuccessRate24h = &rate
		at := r.LastDeliveryAt.Time.UTC()
		out.LastDeliveryAt = &at
	}
	return out
}

func webhookEvents(in []WebhookCreateEvents) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, e := range in {
		if !e.Valid() {
			return nil, badRequest("events must name message.* or message event types")
		}
		if e == allEvents {
			return []string{allEvents}, nil
		}
		out = append(out, string(e))
	}
	if len(out) == 0 {
		return nil, badRequest("events must name at least one event type")
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// webhookError answers an error of webhooks about the endpoint id.
func webhookError(id string, err error) error {
	switch {
	case errors.Is(err, webhooks.ErrNotFound):
		return notFound("no webhook " + id)
	case errors.Is(err, webhooks.ErrFull):
		return conflict(err.Error()[len("webhooks: "):])
	}
	return err
}

// ListWebhooks answers every endpoint, oldest first.
func (s Server) ListWebhooks(ctx context.Context, _ ListWebhooksRequestObject) (ListWebhooksResponseObject, error) {
	rows, err := webhooks.List(ctx, s.pool, time.Now())
	if err != nil {
		return nil, err
	}
	out := make([]Webhook, 0, len(rows))
	for _, w := range rows {
		out = append(out, webhookOf(w))
	}
	return ListWebhooks200JSONResponse{Data: out}, nil
}

// CreateWebhook adds an endpoint and answers its signing secret once.
func (s Server) CreateWebhook(ctx context.Context, req CreateWebhookRequestObject) (CreateWebhookResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("url and events are required")
	}
	if len(b.Url) > 2048 {
		return nil, badRequest("url must be at most 2048 characters")
	}
	u, err := webhooks.CheckURL(b.Url, s.instance.WebhookAllowPrivate)
	if err != nil {
		return nil, badRequest(err.Error())
	}
	events, err := webhookEvents(b.Events)
	if err != nil {
		return nil, err
	}
	if err := checkEnum(b.Format, "format must be one of "+strings.Join(webhooks.FormatNames(), ", ")); err != nil {
		return nil, err
	}
	w, secret, err := webhooks.Create(ctx, s.pool, s.instance.Secrets, u, events, string(store.Deref(b.Format)), time.Now())
	if bad, ok := errors.AsType[webhooks.EventFormatError](err); ok {
		return nil, badRequest(bad.Error() + "; choose the events it carries or message.*")
	}
	if errors.Is(err, webhooks.ErrFormat) {
		return nil, badRequest("format must be one of " + strings.Join(webhooks.FormatNames(), ", "))
	}
	if errors.Is(err, secrets.ErrNoKey) {
		return nil, problem{http.StatusServiceUnavailable, codeSecretKeyMissing, "a webhook needs AFLUEM_SECRET_KEY to keep its signing secret sealed"}
	}
	if err != nil {
		return nil, webhookError("", err)
	}
	out := webhookOf(webhooks.Endpoint{Webhook: w})
	return CreateWebhook201JSONResponse{
		Id: out.Id, Url: out.Url, Format: out.Format, Status: WebhookCreatedStatus(out.Status), Events: out.Events, SecretHint: out.SecretHint,
		Retry: out.Retry, Deliveries24h: out.Deliveries24h, CreatedAt: out.CreatedAt, Secret: secret,
	}, nil
}

// GetWebhook answers one endpoint.
func (s Server) GetWebhook(ctx context.Context, req GetWebhookRequestObject) (GetWebhookResponseObject, error) {
	w, err := webhooks.Get(ctx, s.pool, req.Id, time.Now())
	if err != nil {
		return nil, webhookError(req.Id, err)
	}
	return GetWebhook200JSONResponse(webhookOf(w)), nil
}

// DisableWebhook stops sending to an endpoint; disabling twice keeps the
// first time and reason.
func (s Server) DisableWebhook(ctx context.Context, req DisableWebhookRequestObject) (DisableWebhookResponseObject, error) {
	w, err := webhooks.Disable(ctx, s.pool, req.Id, time.Now())
	if err != nil {
		return nil, webhookError(req.Id, err)
	}
	return DisableWebhook200JSONResponse(webhookOf(w)), nil
}

// EnableWebhook sends events to an endpoint again.
func (s Server) EnableWebhook(ctx context.Context, req EnableWebhookRequestObject) (EnableWebhookResponseObject, error) {
	w, err := webhooks.Enable(ctx, s.pool, req.Id, time.Now())
	if err != nil {
		return nil, webhookError(req.Id, err)
	}
	return EnableWebhook200JSONResponse(webhookOf(w)), nil
}

// DeleteWebhook removes an endpoint.
func (s Server) DeleteWebhook(ctx context.Context, req DeleteWebhookRequestObject) (DeleteWebhookResponseObject, error) {
	if err := webhooks.Delete(ctx, s.pool, req.Id); err != nil {
		return nil, webhookError(req.Id, err)
	}
	return DeleteWebhook204Response{}, nil
}
