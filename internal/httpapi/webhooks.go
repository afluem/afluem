package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

// webhookTries and webhookWindow are how often and for how long a
// delivery is tried: at once, after 2 minutes, 30 minutes, 6 hours and a day.
const (
	webhookTries  = 5
	webhookWindow = 24 * time.Hour
	maxWebhooks   = 20
)

const allEvents = "message.*"

func webhookOf(w store.Webhook) Webhook {
	out := Webhook{
		Id:            w.ID.String(),
		Url:           w.Url,
		Status:        WebhookStatusEnabled,
		Events:        w.Events,
		SecretHint:    w.SecretHint,
		Deliveries24h: 0,
		CreatedAt:     w.CreatedAt.Time.UTC(),
	}
	out.Retry.Tries = webhookTries
	out.Retry.WindowSeconds = int(webhookWindow / time.Second)
	if w.DisabledAt.Valid {
		out.Status = WebhookStatusDisabled
		at := w.DisabledAt.Time.UTC()
		out.DisabledAt = &at
		if w.DisabledReason != nil {
			r := WebhookDisabledReason(*w.DisabledReason)
			out.DisabledReason = &r
		}
	}
	return out
}

// checkWebhookURL accepts an https URL with a host, and refuses a host that
// names this machine, the cloud's link-local metadata service or, unless
// allowPrivate, a private address.
func checkWebhookURL(raw string, allowPrivate bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" {
		return "", badRequest("url must be an https URL, such as https://hooks.example.com/afluem")
	}
	if u.User != nil || u.Fragment != "" {
		return "", badRequest("url must not carry credentials or a fragment")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", badRequest("url must not point at this machine")
	}
	if ip := net.ParseIP(host); ip != nil && webhooks.Blocked(ip, allowPrivate) {
		return "", badRequest("url must not point at a loopback, link-local, unspecified, multicast or private address; AFLUEM_WEBHOOK_ALLOW_PRIVATE allows private ones")
	}
	return u.String(), nil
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

func newWebhookSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "whsec_" + base64.StdEncoding.EncodeToString(b), nil
}

// ListWebhooks answers every endpoint, oldest first.
func (s Server) ListWebhooks(ctx context.Context, _ ListWebhooksRequestObject) (ListWebhooksResponseObject, error) {
	rows, err := store.New(s.pool).ListWebhooks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list webhooks: %w", err)
	}
	stats, err := s.webhookStats(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Webhook, 0, len(rows))
	for _, w := range rows {
		out = append(out, withStats(webhookOf(w), stats[w.ID]))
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
	u, err := checkWebhookURL(b.Url, s.instance.WebhookAllowPrivate)
	if err != nil {
		return nil, err
	}
	events, err := webhookEvents(b.Events)
	if err != nil {
		return nil, err
	}
	if s.instance.Secrets == nil {
		return nil, problem{http.StatusServiceUnavailable, "a webhook needs AFLUEM_SECRET_KEY to keep its signing secret sealed"}
	}
	q := store.New(s.pool)
	n, err := q.CountWebhooks(ctx)
	if err != nil {
		return nil, fmt.Errorf("create webhook: %w", err)
	}
	if n >= maxWebhooks {
		return nil, conflict(fmt.Sprintf("an instance has at most %d webhook endpoints; remove one first", maxWebhooks))
	}
	secret, err := newWebhookSecret()
	if err != nil {
		return nil, fmt.Errorf("create webhook: %w", err)
	}
	id := uuid.New()
	sealed, err := s.instance.Secrets.Seal([]byte(secret), webhooks.SecretLabel(id.String()))
	if err != nil {
		return nil, fmt.Errorf("create webhook: %w", err)
	}
	w, err := q.InsertWebhook(ctx, store.InsertWebhookParams{
		ID: pgtype.UUID{Bytes: id, Valid: true}, Url: u, Events: events, Secret: sealed,
		SecretHint: "whsec_..." + secret[len(secret)-4:], At: ts(time.Now()),
	})
	if err != nil {
		return nil, fmt.Errorf("create webhook: %w", err)
	}
	out := webhookOf(w)
	return CreateWebhook201JSONResponse{
		Id: out.Id, Url: out.Url, Status: WebhookCreatedStatus(out.Status), Events: out.Events, SecretHint: out.SecretHint,
		Retry: out.Retry, Deliveries24h: out.Deliveries24h, CreatedAt: out.CreatedAt, Secret: secret,
	}, nil
}

func (s Server) webhook(ctx context.Context, raw string, act func(*store.Queries, pgtype.UUID) (store.Webhook, error)) (Webhook, error) {
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return Webhook{}, notFound("no webhook " + raw)
	}
	w, err := act(store.New(s.pool), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, notFound("no webhook " + raw)
	}
	if err != nil {
		return Webhook{}, fmt.Errorf("webhook: %w", err)
	}
	stats, err := s.webhookStats(ctx)
	if err != nil {
		return Webhook{}, err
	}
	return withStats(webhookOf(w), stats[w.ID]), nil
}

// GetWebhook answers one endpoint.
func (s Server) GetWebhook(ctx context.Context, req GetWebhookRequestObject) (GetWebhookResponseObject, error) {
	w, err := s.webhook(ctx, req.Id, func(q *store.Queries, id pgtype.UUID) (store.Webhook, error) { return q.GetWebhook(ctx, id) })
	if err != nil {
		return nil, err
	}
	return GetWebhook200JSONResponse(w), nil
}

// DisableWebhook stops sending to an endpoint; disabling twice keeps the
// first time and reason.
func (s Server) DisableWebhook(ctx context.Context, req DisableWebhookRequestObject) (DisableWebhookResponseObject, error) {
	reason := string(WebhookDisabledReasonOperator)
	w, err := s.webhook(ctx, req.Id, func(q *store.Queries, id pgtype.UUID) (store.Webhook, error) {
		return q.DisableWebhook(ctx, store.DisableWebhookParams{ID: id, At: ts(time.Now()), Reason: &reason})
	})
	if err != nil {
		return nil, err
	}
	return DisableWebhook200JSONResponse(w), nil
}

// EnableWebhook sends events to an endpoint again.
func (s Server) EnableWebhook(ctx context.Context, req EnableWebhookRequestObject) (EnableWebhookResponseObject, error) {
	w, err := s.webhook(ctx, req.Id, func(q *store.Queries, id pgtype.UUID) (store.Webhook, error) { return q.EnableWebhook(ctx, id) })
	if err != nil {
		return nil, err
	}
	return EnableWebhook200JSONResponse(w), nil
}

// DeleteWebhook removes an endpoint.
func (s Server) DeleteWebhook(ctx context.Context, req DeleteWebhookRequestObject) (DeleteWebhookResponseObject, error) {
	var id pgtype.UUID
	if err := id.Scan(req.Id); err != nil {
		return nil, notFound("no webhook " + req.Id)
	}
	n, err := store.New(s.pool).DeleteWebhook(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("delete webhook: %w", err)
	}
	if n == 0 {
		return nil, notFound("no webhook " + req.Id)
	}
	return DeleteWebhook204Response{}, nil
}
