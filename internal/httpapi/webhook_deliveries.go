package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

func deliveryStatus(state string) WebhookDeliveryStatus {
	switch state {
	case "delivered":
		return WebhookDeliveryStatusDelivered
	case "failed":
		return WebhookDeliveryStatusFailed
	}
	return WebhookDeliveryStatusRetrying
}

func deliveryStates(in *[]WebhookDeliveryStatus) []string {
	out := []string{}
	if in == nil {
		return out
	}
	for _, s := range *in {
		switch s {
		case WebhookDeliveryStatusRetrying:
			out = append(out, "queued", "sending")
		default:
			out = append(out, string(s))
		}
	}
	return out
}

func number(n *int32) *int {
	if n == nil {
		return nil
	}
	v := int(*n)
	return &v
}

func deliveryOf(d store.WebhookDelivery) WebhookDelivery {
	out := WebhookDelivery{
		Id: d.ID.String(), EventId: fmt.Sprint(d.EventID), EventType: WebhookEventType(d.EventType),
		Status: deliveryStatus(d.State), Attempts: int(d.Attempts), ResponseCode: number(d.ResponseCode),
		DurationMs: number(d.DurationMs), CreatedAt: d.CreatedAt.Time.UTC(),
	}
	if d.MessageID.Valid {
		id := d.MessageID.String()
		out.MessageId = &id
	}
	return out
}

func headersOf(b []byte) ([]MessageHeader, error) {
	hs, err := webhooks.Headers(b)
	if err != nil {
		return nil, err
	}
	out := []MessageHeader{}
	for _, h := range hs {
		out = append(out, MessageHeader{Name: h.Name, Value: h.Value})
	}
	return out, nil
}

func deliveryDetail(d webhooks.Delivery) (WebhookDeliveryDetail, error) {
	w := d.Webhook
	base := deliveryOf(d.WebhookDelivery)
	out := WebhookDeliveryDetail{
		Id: base.Id, EventId: base.EventId, EventType: base.EventType, MessageId: base.MessageId, Status: base.Status,
		Attempts: base.Attempts, ResponseCode: base.ResponseCode, DurationMs: base.DurationMs, CreatedAt: base.CreatedAt,
		WebhookId: w.ID.String(), Endpoint: w.Url, MaxAttempts: len(webhooks.Schedule), ExpiresAt: d.ExpiresAt.Time.UTC(),
		AttemptLog: []WebhookAttempt{},
	}
	if d.State == "queued" || d.State == "sending" {
		next := d.NextAttemptAt.Time.UTC()
		out.NextAttemptAt = &next
	}
	path := "/"
	if u, err := url.Parse(w.Url); err == nil {
		path = u.RequestURI()
	}
	b, err := webhooks.BodyOf(w.Format, d.Payload)
	if err != nil {
		return WebhookDeliveryDetail{}, err
	}
	body := string(b)
	out.Request = HttpExchange{StartLine: http.MethodPost + " " + path + " HTTP/1.1", Headers: []MessageHeader{{Name: "content-type", Value: "application/json"}}, Body: &body}
	for _, a := range d.Attempts {
		entry := WebhookAttempt{
			Number: int(a.Number), StartedAt: a.StartedAt.Time.UTC(), DurationMs: int(a.DurationMs),
			ResponseCode: number(a.ResponseCode), RetryAfterSeconds: number(a.RetryAfterSeconds),
		}
		if a.Error != nil {
			e := WebhookAttemptError(*a.Error)
			entry.Error = &e
		}
		if a.Redelivered {
			entry.Redelivered = &a.Redelivered
		}
		out.AttemptLog = append(out.AttemptLog, entry)
	}
	if len(d.Attempts) == 0 {
		return out, nil
	}
	last := d.Attempts[len(d.Attempts)-1]
	if out.Request.Headers, err = headersOf(last.RequestHeaders); err != nil {
		return WebhookDeliveryDetail{}, err
	}
	if last.ResponseStatus != nil {
		headers, err := headersOf(last.ResponseHeaders)
		if err != nil {
			return WebhookDeliveryDetail{}, err
		}
		out.Response = &HttpExchange{StartLine: *last.ResponseStatus, Headers: headers, Body: last.ResponseBody}
	}
	return out, nil
}

// deliveryError answers an error of webhooks about the endpoint id and
// its delivery.
func deliveryError(id, delivery string, err error) error {
	switch {
	case errors.Is(err, webhooks.ErrNoDelivery):
		return notFound("no delivery " + delivery)
	case errors.Is(err, webhooks.ErrDisabled):
		return conflict(err.Error()[len("webhooks: "):])
	case errors.Is(err, secrets.ErrNoKey):
		return problem{http.StatusServiceUnavailable, codeSecretKeyMissing, "webhooks are not sent without AFLUEM_SECRET_KEY"}
	}
	return webhookError(id, err)
}

// ListWebhookDeliveries answers the deliveries of the last 24 hours to an
// endpoint, the most recent first.
func (s Server) ListWebhookDeliveries(ctx context.Context, req ListWebhookDeliveriesRequestObject) (ListWebhookDeliveriesResponseObject, error) {
	if err := checkEnums(req.Params.Status, "status must be delivered, retrying or failed"); err != nil {
		return nil, err
	}
	offset, limit, err := page(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	total, rows, err := webhooks.Deliveries(ctx, s.pool, req.Id, deliveryStates(req.Params.Status), offset, limit, time.Now())
	if err != nil {
		return nil, webhookError(req.Id, err)
	}
	out := ListWebhookDeliveries200JSONResponse{Total: total, Data: []WebhookDelivery{}}
	for _, d := range rows {
		out.Data = append(out.Data, deliveryOf(d))
	}
	if end := offset + len(rows); end < total {
		out.HasMore, out.NextCursor = true, nextCursor(end)
	}
	return out, nil
}

// GetWebhookDelivery answers one delivery with its attempts and the
// request and response of the last one.
func (s Server) GetWebhookDelivery(ctx context.Context, req GetWebhookDeliveryRequestObject) (GetWebhookDeliveryResponseObject, error) {
	d, err := webhooks.GetDelivery(ctx, s.pool, req.Id, req.DeliveryId)
	if err != nil {
		return nil, deliveryError(req.Id, req.DeliveryId, err)
	}
	out, err := deliveryDetail(d)
	if err != nil {
		return nil, err
	}
	return GetWebhookDelivery200JSONResponse(out), nil
}

// RedeliverWebhook sends a delivery once more, now, outside its schedule.
func (s Server) RedeliverWebhook(ctx context.Context, req RedeliverWebhookRequestObject) (RedeliverWebhookResponseObject, error) {
	sender := &webhooks.Sender{Pool: s.pool, Secrets: s.instance.Secrets, Client: s.instance.WebhookClient, AllowPrivate: s.instance.WebhookAllowPrivate, Now: time.Now}
	d, err := sender.Redeliver(ctx, req.Id, req.DeliveryId)
	if err != nil {
		return nil, deliveryError(req.Id, req.DeliveryId, err)
	}
	out, err := deliveryDetail(d)
	if err != nil {
		return nil, err
	}
	return RedeliverWebhook200JSONResponse(out), nil
}
