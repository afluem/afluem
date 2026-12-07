package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

// MaxEndpoints is the most endpoints an instance has.
const MaxEndpoints = 20

// Reasons an endpoint is disabled.
const (
	DisabledFailing  = "failing"
	DisabledOperator = "operator"
)

var (
	// ErrNotFound means no endpoint has the id.
	ErrNotFound = errors.New("webhooks: no such endpoint")
	// ErrNoDelivery means the endpoint has no delivery with the id.
	ErrNoDelivery = errors.New("webhooks: no such delivery")
	// ErrFull means the instance has MaxEndpoints endpoints.
	ErrFull = fmt.Errorf("webhooks: an instance has at most %d webhook endpoints; remove one first", MaxEndpoints)
	// ErrDisabled means the endpoint of a redelivery is disabled.
	ErrDisabled = errors.New("webhooks: the endpoint is disabled; enable it to redeliver")
)

// InvalidURL says why an endpoint URL is refused.
type InvalidURL string

func (e InvalidURL) Error() string { return string(e) }

// CheckURL accepts an https URL with a host, and refuses a host that
// names this machine, the cloud's link-local metadata service or, unless
// allowPrivate, a private address.
func CheckURL(raw string, allowPrivate bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" {
		return "", InvalidURL("url must be an https URL, such as https://hooks.example.com/afluem")
	}
	if u.User != nil || u.Fragment != "" {
		return "", InvalidURL("url must not carry credentials or a fragment")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", InvalidURL("url must not point at this machine")
	}
	if ip := net.ParseIP(host); ip != nil && Blocked(ip, allowPrivate) {
		return "", InvalidURL("url must not point at a loopback, link-local, unspecified, multicast or private address; AFLUEM_WEBHOOK_ALLOW_PRIVATE allows private ones")
	}
	return u.String(), nil
}

// Endpoint is an endpoint with its deliveries of the last Window.
type Endpoint struct {
	store.Webhook
	Stats store.WebhookStatsRow
}

// stats are the deliveries of the last Window, by endpoint.
func stats(ctx context.Context, q *store.Queries, now time.Time) (map[pgtype.UUID]store.WebhookStatsRow, error) {
	rows, err := q.WebhookStats(ctx, store.Time(now.Add(-Window)))
	if err != nil {
		return nil, fmt.Errorf("webhooks: stats: %w", err)
	}
	out := make(map[pgtype.UUID]store.WebhookStatsRow, len(rows))
	for _, r := range rows {
		out[r.WebhookID] = r
	}
	return out, nil
}

// List answers every endpoint, oldest first.
func List(ctx context.Context, db store.DBTX, now time.Time) ([]Endpoint, error) {
	q := store.New(db)
	rows, err := q.ListWebhooks(ctx)
	if err != nil {
		return nil, fmt.Errorf("webhooks: list: %w", err)
	}
	by, err := stats(ctx, q, now)
	if err != nil {
		return nil, err
	}
	out := make([]Endpoint, 0, len(rows))
	for _, w := range rows {
		out = append(out, Endpoint{Webhook: w, Stats: by[w.ID]})
	}
	return out, nil
}

// ErrFormat means no registered format has the name.
var ErrFormat = errors.New("webhooks: no such format")

// EventFormatError is an event type the endpoint's format does not carry.
type EventFormatError struct{ Format, Type string }

func (e EventFormatError) Error() string {
	return "the " + e.Format + " format has no event for " + e.Type
}

// Create adds an endpoint for events in format (empty is afluem) and
// answers it with what its format shows of the signing secret, which is
// never available again; the secret is sealed in box.
func Create(ctx context.Context, db store.DBTX, box *secrets.Box, endpoint string, events []string, format string, now time.Time) (store.Webhook, string, error) {
	if format == "" {
		format = FormatAfluem
	}
	f, ok := FormatOf(format)
	if !ok {
		return store.Webhook{}, "", ErrFormat
	}
	for _, e := range events {
		if e != "message.*" && !f.Carries(e) {
			return store.Webhook{}, "", EventFormatError{format, e}
		}
	}
	if box == nil {
		return store.Webhook{}, "", secrets.ErrNoKey
	}
	q := store.New(db)
	n, err := q.CountWebhooks(ctx)
	if err != nil {
		return store.Webhook{}, "", fmt.Errorf("webhooks: create: %w", err)
	}
	if n >= MaxEndpoints {
		return store.Webhook{}, "", ErrFull
	}
	secret, shown, err := f.NewSecret()
	if err != nil {
		return store.Webhook{}, "", fmt.Errorf("webhooks: create: %w", err)
	}
	id := uuid.New()
	sealed, err := box.Seal([]byte(secret), SecretLabel(id.String()))
	if err != nil {
		return store.Webhook{}, "", fmt.Errorf("webhooks: create: %w", err)
	}
	w, err := q.InsertWebhook(ctx, store.InsertWebhookParams{
		ID: pgtype.UUID{Bytes: id, Valid: true}, Url: endpoint, Events: events, Secret: sealed,
		SecretHint: hint(shown), Format: format, At: store.Time(now),
	})
	if err != nil {
		return store.Webhook{}, "", fmt.Errorf("webhooks: create: %w", err)
	}
	return w, shown, nil
}

// hint is the prefix up to the first underscore and the last four
// characters of a shown secret.
func hint(shown string) string {
	prefix, _, ok := strings.Cut(shown, "_")
	if !ok || len(prefix) > 8 {
		prefix = ""
	} else {
		prefix += "_"
	}
	return prefix + "..." + shown[max(len(shown)-4, 0):]
}

func parse(id string) (pgtype.UUID, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return uid, ErrNotFound
	}
	return uid, nil
}

// act runs f on the endpoint id names and answers it with its stats.
func act(ctx context.Context, db store.DBTX, id string, now time.Time, f func(*store.Queries, pgtype.UUID) (store.Webhook, error)) (Endpoint, error) {
	uid, err := parse(id)
	if err != nil {
		return Endpoint{}, err
	}
	q := store.New(db)
	w, err := f(q, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Endpoint{}, ErrNotFound
	}
	if err != nil {
		return Endpoint{}, fmt.Errorf("webhooks: %w", err)
	}
	by, err := stats(ctx, q, now)
	if err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Webhook: w, Stats: by[w.ID]}, nil
}

// Get answers the endpoint id names.
func Get(ctx context.Context, db store.DBTX, id string, now time.Time) (Endpoint, error) {
	return act(ctx, db, id, now, func(q *store.Queries, uid pgtype.UUID) (store.Webhook, error) { return q.GetWebhook(ctx, uid) })
}

// Disable stops sending to an endpoint; disabling twice keeps the first
// time and reason.
func Disable(ctx context.Context, db store.DBTX, id string, now time.Time) (Endpoint, error) {
	reason := DisabledOperator
	return act(ctx, db, id, now, func(q *store.Queries, uid pgtype.UUID) (store.Webhook, error) {
		return q.DisableWebhook(ctx, store.DisableWebhookParams{ID: uid, At: store.Time(now), Reason: &reason})
	})
}

// Enable sends events to an endpoint again.
func Enable(ctx context.Context, db store.DBTX, id string, now time.Time) (Endpoint, error) {
	return act(ctx, db, id, now, func(q *store.Queries, uid pgtype.UUID) (store.Webhook, error) { return q.EnableWebhook(ctx, uid) })
}

// Delete removes an endpoint.
func Delete(ctx context.Context, db store.DBTX, id string) error {
	uid, err := parse(id)
	if err != nil {
		return err
	}
	n, err := store.New(db).DeleteWebhook(ctx, uid)
	if err != nil {
		return fmt.Errorf("webhooks: delete: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Deliveries answers how many deliveries of the last Window to the
// endpoint id names are in one of states (any when empty), and limit of
// them from offset, the most recent first.
func Deliveries(ctx context.Context, db store.DBTX, id string, states []string, offset, limit int, now time.Time) (int, []store.WebhookDelivery, error) {
	q := store.New(db)
	w, err := endpoint(ctx, q, id)
	if err != nil {
		return 0, nil, err
	}
	since := store.Time(now.Add(-Window))
	total, err := q.CountWebhookDeliveries(ctx, store.CountWebhookDeliveriesParams{WebhookID: w.ID, Since: since, States: states})
	if err != nil {
		return 0, nil, fmt.Errorf("webhooks: count deliveries: %w", err)
	}
	rows, err := q.ListWebhookDeliveries(ctx, store.ListWebhookDeliveriesParams{
		WebhookID: w.ID, Since: since, States: states,
		RowLimit: int32(limit), RowOffset: int32(min(offset, int(total))), //nolint:gosec // G115: callers page at most 100 rows and offset at most the count
	})
	if err != nil {
		return 0, nil, fmt.Errorf("webhooks: list deliveries: %w", err)
	}
	return int(total), rows, nil
}

func endpoint(ctx context.Context, q *store.Queries, id string) (store.Webhook, error) {
	uid, err := parse(id)
	if err != nil {
		return store.Webhook{}, err
	}
	w, err := q.GetWebhook(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Webhook{}, ErrNotFound
	}
	if err != nil {
		return store.Webhook{}, fmt.Errorf("webhooks: endpoint: %w", err)
	}
	return w, nil
}

// Delivery is one delivery with its endpoint and its attempts, oldest
// first.
type Delivery struct {
	store.WebhookDelivery
	Webhook  store.Webhook
	Attempts []store.WebhookAttempt
}

// Headers are the stored headers of a request or response.
func Headers(b []byte) ([]Header, error) {
	if len(b) == 0 {
		return nil, nil
	}
	var hs []Header
	if err := json.Unmarshal(b, &hs); err != nil {
		return nil, fmt.Errorf("webhooks: headers: %w", err)
	}
	return hs, nil
}

func loadDelivery(ctx context.Context, q *store.Queries, hook, id string) (Delivery, error) {
	w, err := endpoint(ctx, q, hook)
	if err != nil {
		return Delivery{}, err
	}
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return Delivery{}, ErrNoDelivery
	}
	d, err := q.GetWebhookDelivery(ctx, store.GetWebhookDeliveryParams{ID: uid, WebhookID: w.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrNoDelivery
	}
	if err != nil {
		return Delivery{}, fmt.Errorf("webhooks: delivery: %w", err)
	}
	attempts, err := q.ListWebhookAttempts(ctx, d.ID)
	if err != nil {
		return Delivery{}, fmt.Errorf("webhooks: attempts: %w", err)
	}
	return Delivery{WebhookDelivery: d, Webhook: w, Attempts: attempts}, nil
}

// GetDelivery answers the delivery id of the endpoint hook.
func GetDelivery(ctx context.Context, db store.DBTX, hook, id string) (Delivery, error) {
	return loadDelivery(ctx, store.New(db), hook, id)
}

// Redeliver sends the delivery id of the endpoint hook once more, now,
// outside its schedule, and answers it after the try.
func (s *Sender) Redeliver(ctx context.Context, hook, id string) (Delivery, error) {
	q := store.New(s.Pool)
	d, err := loadDelivery(ctx, q, hook, id)
	if err != nil {
		return Delivery{}, err
	}
	if d.Webhook.DisabledAt.Valid {
		return Delivery{}, ErrDisabled
	}
	if s.Secrets == nil {
		return Delivery{}, secrets.ErrNoKey
	}
	if _, err := s.Deliver(ctx, d.WebhookDelivery, true); err != nil {
		return Delivery{}, fmt.Errorf("webhooks: redeliver: %w", err)
	}
	return loadDelivery(ctx, q, hook, id)
}
