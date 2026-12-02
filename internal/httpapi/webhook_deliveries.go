package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

// webhookStats are the deliveries of the last 24 hours, by endpoint.
func (s Server) webhookStats(ctx context.Context) (map[pgtype.UUID]store.WebhookStatsRow, error) {
	rows, err := store.New(s.pool).WebhookStats(ctx, ts(time.Now().Add(-webhookWindow)))
	if err != nil {
		return nil, fmt.Errorf("webhook stats: %w", err)
	}
	out := make(map[pgtype.UUID]store.WebhookStatsRow, len(rows))
	for _, r := range rows {
		out[r.WebhookID] = r
	}
	return out, nil
}

func withStats(w Webhook, r store.WebhookStatsRow) Webhook {
	if r.Deliveries == 0 {
		return w
	}
	w.Deliveries24h = int(r.Deliveries)
	rate := float32(r.Delivered) / float32(r.Deliveries)
	w.SuccessRate24h = &rate
	at := r.LastDeliveryAt.Time.UTC()
	w.LastDeliveryAt = &at
	return w
}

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
	out := []MessageHeader{}
	if len(b) == 0 {
		return out, nil
	}
	var hs []webhooks.Header
	if err := json.Unmarshal(b, &hs); err != nil {
		return nil, err
	}
	for _, h := range hs {
		out = append(out, MessageHeader{Name: h.Name, Value: h.Value})
	}
	return out, nil
}

func (s Server) deliveryDetail(ctx context.Context, q *store.Queries, w store.Webhook, d store.WebhookDelivery) (WebhookDeliveryDetail, error) {
	attempts, err := q.ListWebhookAttempts(ctx, d.ID)
	if err != nil {
		return WebhookDeliveryDetail{}, fmt.Errorf("webhook attempts: %w", err)
	}
	base := deliveryOf(d)
	out := WebhookDeliveryDetail{
		Id: base.Id, EventId: base.EventId, EventType: base.EventType, MessageId: base.MessageId, Status: base.Status,
		Attempts: base.Attempts, ResponseCode: base.ResponseCode, DurationMs: base.DurationMs, CreatedAt: base.CreatedAt,
		WebhookId: w.ID.String(), Endpoint: w.Url, MaxAttempts: webhookTries, ExpiresAt: d.ExpiresAt.Time.UTC(),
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
	body := string(d.Payload)
	out.Request = HttpExchange{StartLine: http.MethodPost + " " + path + " HTTP/1.1", Headers: []MessageHeader{{Name: "content-type", Value: "application/json"}}, Body: &body}
	for _, a := range attempts {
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
	if len(attempts) == 0 {
		return out, nil
	}
	last := attempts[len(attempts)-1]
	if out.Request.Headers, err = headersOf(last.RequestHeaders); err != nil {
		return WebhookDeliveryDetail{}, fmt.Errorf("webhook request headers: %w", err)
	}
	if last.ResponseStatus != nil {
		headers, err := headersOf(last.ResponseHeaders)
		if err != nil {
			return WebhookDeliveryDetail{}, fmt.Errorf("webhook response headers: %w", err)
		}
		out.Response = &HttpExchange{StartLine: *last.ResponseStatus, Headers: headers, Body: last.ResponseBody}
	}
	return out, nil
}

func (s Server) findWebhook(ctx context.Context, q *store.Queries, raw string) (store.Webhook, error) {
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return store.Webhook{}, notFound("no webhook " + raw)
	}
	w, err := q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Webhook{}, notFound("no webhook " + raw)
	}
	if err != nil {
		return store.Webhook{}, fmt.Errorf("webhook: %w", err)
	}
	return w, nil
}

func (s Server) findDelivery(ctx context.Context, q *store.Queries, hook, raw string) (store.Webhook, store.WebhookDelivery, error) {
	w, err := s.findWebhook(ctx, q, hook)
	if err != nil {
		return w, store.WebhookDelivery{}, err
	}
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return w, store.WebhookDelivery{}, notFound("no delivery " + raw)
	}
	d, err := q.GetWebhookDelivery(ctx, store.GetWebhookDeliveryParams{ID: id, WebhookID: w.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return w, d, notFound("no delivery " + raw)
	}
	if err != nil {
		return w, d, fmt.Errorf("webhook delivery: %w", err)
	}
	return w, d, nil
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
	q := store.New(s.pool)
	w, err := s.findWebhook(ctx, q, req.Id)
	if err != nil {
		return nil, err
	}
	since, states := ts(time.Now().Add(-webhookWindow)), deliveryStates(req.Params.Status)
	total, err := q.CountWebhookDeliveries(ctx, store.CountWebhookDeliveriesParams{WebhookID: w.ID, Since: since, States: states})
	if err != nil {
		return nil, fmt.Errorf("count webhook deliveries: %w", err)
	}
	rows, err := q.ListWebhookDeliveries(ctx, store.ListWebhookDeliveriesParams{
		WebhookID: w.ID, Since: since, States: states,
		RowLimit: int32(limit), RowOffset: int32(min(offset, int(total))), //nolint:gosec // G115: limit is at most 100 and offset at most the count
	})
	if err != nil {
		return nil, fmt.Errorf("list webhook deliveries: %w", err)
	}
	out := ListWebhookDeliveries200JSONResponse{Total: int(total), Data: []WebhookDelivery{}}
	for _, d := range rows {
		out.Data = append(out.Data, deliveryOf(d))
	}
	if end := offset + len(rows); end < int(total) {
		out.HasMore, out.NextCursor = true, nextCursor(end)
	}
	return out, nil
}

// GetWebhookDelivery answers one delivery with its attempts and the
// request and response of the last one.
func (s Server) GetWebhookDelivery(ctx context.Context, req GetWebhookDeliveryRequestObject) (GetWebhookDeliveryResponseObject, error) {
	q := store.New(s.pool)
	w, d, err := s.findDelivery(ctx, q, req.Id, req.DeliveryId)
	if err != nil {
		return nil, err
	}
	out, err := s.deliveryDetail(ctx, q, w, d)
	if err != nil {
		return nil, err
	}
	return GetWebhookDelivery200JSONResponse(out), nil
}

// RedeliverWebhook sends a delivery once more, now, outside its schedule.
func (s Server) RedeliverWebhook(ctx context.Context, req RedeliverWebhookRequestObject) (RedeliverWebhookResponseObject, error) {
	q := store.New(s.pool)
	w, d, err := s.findDelivery(ctx, q, req.Id, req.DeliveryId)
	if err != nil {
		return nil, err
	}
	if w.DisabledAt.Valid {
		return nil, conflict("the endpoint is disabled; enable it to redeliver")
	}
	if s.instance.Secrets == nil {
		return nil, problem{http.StatusServiceUnavailable, "webhooks are not sent without AFLUEM_SECRET_KEY"}
	}
	sender := &webhooks.Sender{Pool: s.pool, Secrets: s.instance.Secrets, Client: s.instance.WebhookClient, AllowPrivate: s.instance.WebhookAllowPrivate, Now: time.Now}
	if _, err := sender.Deliver(ctx, d, true); err != nil {
		return nil, fmt.Errorf("redeliver webhook: %w", err)
	}
	if d, err = q.GetWebhookDelivery(ctx, store.GetWebhookDeliveryParams{ID: d.ID, WebhookID: w.ID}); err != nil {
		return nil, fmt.Errorf("redeliver webhook: %w", err)
	}
	out, err := s.deliveryDetail(ctx, q, w, d)
	if err != nil {
		return nil, err
	}
	return RedeliverWebhook200JSONResponse(out), nil
}
