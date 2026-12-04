// Package ingest stores provider events in PostgreSQL: the event itself,
// the state of its message and, when the event says so, a suppression of
// the recipient. Storing is idempotent, so any number of workers may read
// the same queue.
package ingest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/afluem/bounce"
	"github.com/afluem/suppression"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
	"github.com/afluem/afluem/internal/webhooks"
)

// Metrics counts what ingestion did, by provider.
type Metrics struct {
	Ingested    *prometheus.CounterVec
	Duplicates  *prometheus.CounterVec
	ParseErrors *prometheus.CounterVec
}

// NewMetrics registers the ingestion counters on reg, or returns the ones
// already registered there:
// afluem_delivery_events_ingested_total,
// afluem_delivery_events_duplicates_total and
// afluem_delivery_events_parse_errors_total, each labeled by provider.
func NewMetrics(reg prometheus.Registerer) (*Metrics, error) {
	var m Metrics
	var err error
	if m.Ingested, err = counter(reg, "delivery_events_ingested_total", "Provider events stored, by provider."); err != nil {
		return nil, err
	}
	if m.Duplicates, err = counter(reg, "delivery_events_duplicates_total", "Provider events already stored and skipped, by provider."); err != nil {
		return nil, err
	}
	if m.ParseErrors, err = counter(reg, "delivery_events_parse_errors_total", "Queue messages a provider could not parse, left for the queue's redrive policy, by provider."); err != nil {
		return nil, err
	}
	return &m, nil
}

func counter(reg prometheus.Registerer, name, help string) (*prometheus.CounterVec, error) {
	c := prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "afluem", Name: name, Help: help}, []string{"provider"})
	if err := reg.Register(c); err != nil {
		var are prometheus.AlreadyRegisteredError
		if errors.As(err, &are) {
			if existing, ok := are.ExistingCollector.(*prometheus.CounterVec); ok {
				return existing, nil
			}
		}
		return nil, fmt.Errorf("ingest: register %s: %w", name, err)
	}
	return c, nil
}

// Ingester stores events.
type Ingester struct {
	pool    *pgxpool.Pool
	metrics *Metrics
}

// New returns an Ingester that writes to pool and counts in metrics.
func New(pool *pgxpool.Pool, metrics *Metrics) *Ingester {
	return &Ingester{pool: pool, metrics: metrics}
}

// Store stores e in one transaction and returns nil once it is committed
// or was already stored, so the source may acknowledge it.
//
// A second event with the same connection and Key changes nothing. A new
// event creates its message, external when e.MessageID is empty, or moves
// the existing one with delivery.Next. A permanent bounce that the bounce
// library marks SuppressionConsider records a hard_bounce of the recipient
// on all mail with the source "dsn:<code>", and a complaint a complaint
// with "fbl:<feedback type>" ("fbl:unknown" without one), through the
// suppression List in the same transaction. A revoked record becomes
// active again only through an event that happened after the revocation.
// An address the List cannot normalize is stored without a record. A new
// event also queues one webhook delivery to each enabled endpoint that
// receives its type (webhooks.FanOut).
func (in *Ingester) Store(ctx context.Context, e delivery.Event) error {
	tx, err := in.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("ingest: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	stored, err := StoreIn(ctx, tx, e)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("ingest: commit: %w", err)
	}
	if !stored {
		in.metrics.Duplicates.WithLabelValues(e.Source).Inc()
		return nil
	}
	in.metrics.Ingested.WithLabelValues(e.Source).Inc()
	return nil
}

// StoreIn stores e in tx, as Store does, for a caller that writes its own
// rows in the same transaction, such as the instance's own MTA. It
// reports false when the event was already stored.
func StoreIn(ctx context.Context, tx pgx.Tx, e delivery.Event) (bool, error) {
	var conn pgtype.UUID
	if err := conn.Scan(e.ConnectionID); err != nil {
		return false, fmt.Errorf("ingest: connection id: %w", err)
	}
	at := pgtype.Timestamptz{Time: e.At, Valid: true}
	q := store.New(tx)

	n, err := q.InsertDeliveryEvent(ctx, eventParams(conn, at, e))
	if err != nil {
		return false, fmt.Errorf("ingest: insert event: %w", err)
	}
	if n == 0 {
		return false, nil
	}

	n, err = q.InsertMessage(ctx, store.InsertMessageParams{
		ConnectionID:      conn,
		ProviderMessageID: e.ProviderMessageID,
		Recipient:         e.Recipient,
		State:             string(delivery.Next(delivery.StateUnknown, e)),
		External:          e.MessageID == "",
		EventAt:           at,
		Mailbox:           new(delivery.MailboxOf(e.Recipient).ID),
	})
	if err != nil {
		return false, fmt.Errorf("ingest: insert message: %w", err)
	}
	sentAt := e.Mail.SentAt
	var m store.Message
	if n == 0 {
		m, err = q.GetMessageForUpdate(ctx, store.GetMessageForUpdateParams{ConnectionID: conn, ProviderMessageID: e.ProviderMessageID, Recipient: e.Recipient})
		if err != nil {
			return false, fmt.Errorf("ingest: lock message: %w", err)
		}
		if err := q.UpdateMessageState(ctx, store.UpdateMessageStateParams{ID: m.ID, State: string(delivery.Next(delivery.State(m.State), e)), EventAt: at}); err != nil {
			return false, fmt.Errorf("ingest: update message: %w", err)
		}
		if m.SentAt.Valid {
			sentAt = m.SentAt.Time
		}
	}

	if err := fillMail(ctx, q, conn, e); err != nil {
		return false, err
	}
	if e.Reply.Code >= 200 && e.Reply.Code <= 599 {
		err := q.SetMessageReply(ctx, store.SetMessageReplyParams{
			ConnectionID: conn, ProviderMessageID: e.ProviderMessageID, Recipient: e.Recipient,
			Code: new(int32(e.Reply.Code)), Enhanced: text(e.Reply.Enhanced), Category: text(string(e.Classification.Category)), At: at, //nolint:gosec // G115: bounded above
		})
		if err != nil {
			return false, fmt.Errorf("ingest: set reply: %w", err)
		}
	}

	counts := rollups.FromEvent(e, sentAt)
	if reason, source, ok := Suppression(e); ok {
		added, err := suppress(ctx, q, tx, conn, e, reason, source)
		if err != nil {
			return false, err
		}
		if added {
			counts.SuppressionsAdded = 1
		}
	}
	key := rollups.KeyOf(e.At, e.Recipient, e.Identity, e.Mail.From)
	withOrigin := key
	withOrigin.Origin = originOf(e, m)
	if err := rollups.Add(ctx, q, withOrigin, counts); err != nil {
		return false, fmt.Errorf("ingest: %w", err)
	}
	if m.SourceType != nil && m.SourceID != nil {
		if err := rollups.AddSource(ctx, q, e.At, *m.SourceType, *m.SourceID, counts); err != nil {
			return false, fmt.Errorf("ingest: %w", err)
		}
	}
	if e.Reply.Code >= 200 && e.Reply.Code <= 599 {
		r := rollups.Reply{Code: e.Reply.Code, Enhanced: e.Reply.Enhanced, Category: e.Classification.Category, At: e.At}
		if (e.Type == delivery.TypeBounced || e.Type == delivery.TypeRejected) && r.Category != "" {
			if r.DeferredFirst, err = q.DeferredWithCategory(ctx, store.DeferredWithCategoryParams{
				ConnectionID: conn, ProviderMessageID: e.ProviderMessageID, Recipient: e.Recipient, Category: string(r.Category), Before: at,
			}); err != nil {
				return false, fmt.Errorf("ingest: earlier deferral: %w", err)
			}
		}
		if err := rollups.AddReply(ctx, q, key, r); err != nil {
			return false, fmt.Errorf("ingest: %w", err)
		}
		if e.Type == delivery.TypeDeferred && r.Category != "" {
			if err := lateDeferral(ctx, q, conn, e, r.Category); err != nil {
				return false, err
			}
		}
	}

	if _, err := webhooks.FanOut(ctx, q, conn, e, time.Now()); err != nil {
		return false, fmt.Errorf("ingest: %w", err)
	}
	return true, nil
}

// originOf returns the source and pool of e's message: the event's own
// when it carries them, as the accepted event of a queued message does,
// else those stored on the message m.
func originOf(e delivery.Event, m store.Message) delivery.Origin {
	if e.Origin != (delivery.Origin{}) {
		return e.Origin
	}
	var o delivery.Origin
	if m.SourceType != nil && m.SourceID != nil {
		o.SourceType, o.SourceID = *m.SourceType, *m.SourceID
	}
	if m.IpPoolID.Valid {
		o.Pool = m.IpPoolID.String()
	}
	return o
}

// fillMail stores what e says about its message in the columns of the
// message that are still empty, so the first event that names a field
// sets it.
func fillMail(ctx context.Context, q *store.Queries, conn pgtype.UUID, e delivery.Event) error {
	var headers []byte
	if len(e.Mail.Headers) > 0 {
		b, err := json.Marshal(e.Mail.Headers)
		if err != nil {
			return fmt.Errorf("ingest: encode headers: %w", err)
		}
		headers = b
	}
	err := q.FillMessageMail(ctx, store.FillMessageMailParams{
		ConnectionID:      conn,
		ProviderMessageID: e.ProviderMessageID,
		Recipient:         e.Recipient,
		FromAddress:       text(e.Mail.From),
		Subject:           text(e.Mail.Subject),
		HeaderMessageID:   text(e.Mail.HeaderMessageID),
		SentAt:            pgtype.Timestamptz{Time: e.Mail.SentAt, Valid: !e.Mail.SentAt.IsZero()},
		Headers:           headers,
		Region:            text(e.Region),
		Identity:          text(e.Identity),
		ConfigurationSet:  text(e.ConfigurationSet),
		SendingDomain:     text(delivery.SendingDomain(e.Identity, e.Mail.From)),
	})
	if err != nil {
		return fmt.Errorf("ingest: fill message: %w", err)
	}
	return nil
}

// lateDeferral counts deferred_first on a bounce stored before the
// deferral e that preceded it, when no other deferral of the message with
// the same category was stored; events of one message are serialized by
// the lock on its row, so the bounce is counted once whatever the order.
func lateDeferral(ctx context.Context, q *store.Queries, conn pgtype.UUID, e delivery.Event, category bounce.Category) error {
	b, err := q.LateDeferredBounce(ctx, store.LateDeferredBounceParams{
		ConnectionID: conn, ProviderMessageID: e.ProviderMessageID, Recipient: e.Recipient,
		Category: string(category), DeferredAt: pgtype.Timestamptz{Time: e.At, Valid: true}, Key: e.Key,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("ingest: later bounce: %w", err)
	}
	k := rollups.KeyOf(b.OccurredAt.Time, e.Recipient, b.Identity, e.Mail.From)
	if err := q.AddDeferredFirst(ctx, store.AddDeferredFirstParams{
		Bucket: pgtype.Timestamptz{Time: k.Bucket, Valid: true}, Mailbox: k.Mailbox, SendingDomain: k.SendingDomain,
		Code: b.Code, Enhanced: b.Enhanced, Category: string(category), At: b.OccurredAt,
	}); err != nil {
		return fmt.Errorf("ingest: deferred first: %w", err)
	}
	return nil
}

// suppress records the suppression e causes and, when e is the fact the
// record now holds, links the record to e's message. It reports whether
// the record is new.
func suppress(ctx context.Context, q *store.Queries, tx store.DBTX, conn pgtype.UUID, e delivery.Event, reason suppression.Reason, source string) (bool, error) {
	r, err := suppressions.New(tx).Suppress(ctx, suppression.Record{
		Tenant:     suppressions.Tenant,
		Recipient:  e.Recipient,
		Topic:      suppression.AllMail,
		Reason:     reason,
		OccurredAt: e.At,
		Source:     source,
	})
	if errors.Is(err, suppression.ErrInvalidAddress) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ingest: suppress: %w", err)
	}
	if r.Source != source || !r.OccurredAt.Equal(e.At.UTC().Truncate(time.Millisecond)) || !r.RevokedAt.IsZero() {
		return false, nil
	}
	added := r.CreatedAt.Equal(r.UpdatedAt)
	m, err := q.GetMessage(ctx, store.GetMessageParams{ConnectionID: conn, ProviderMessageID: e.ProviderMessageID, Recipient: e.Recipient})
	if err != nil {
		return false, fmt.Errorf("ingest: read message: %w", err)
	}
	k := r.Key()
	if err := q.SetSuppressionMessage(ctx, store.SetSuppressionMessageParams{Tenant: k.Tenant, Recipient: k.Recipient, Topic: k.Topic, Reason: string(k.Reason), MessageID: m.ID}); err != nil {
		return false, fmt.Errorf("ingest: link suppression: %w", err)
	}
	return added, nil
}

// Suppression reports whether e suppresses its recipient, with the reason
// and the source to record.
func Suppression(e delivery.Event) (reason suppression.Reason, source string, ok bool) {
	switch e.Type {
	case delivery.TypeComplained:
		return suppression.ReasonComplaint, "fbl:" + cmp.Or(e.FeedbackType, "unknown"), true
	case delivery.TypeBounced:
		c := e.Classification
		if c.Failure == bounce.FailurePermanent && c.Suppression == bounce.SuppressionConsider && c.Code != "" {
			return suppression.ReasonHardBounce, "dsn:" + c.Code, true
		}
	}
	return "", "", false
}

func eventParams(conn pgtype.UUID, at pgtype.Timestamptz, e delivery.Event) store.InsertDeliveryEventParams {
	p := store.InsertDeliveryEventParams{
		ConnectionID:       conn,
		Key:                e.Key,
		Source:             e.Source,
		Type:               string(e.Type),
		ProviderMessageID:  e.ProviderMessageID,
		Recipient:          e.Recipient,
		OccurredAt:         at,
		ReplyEnhanced:      text(e.Reply.Enhanced),
		ReplyText:          text(e.Reply.Text),
		RemoteMta:          text(e.Reply.RemoteMTA),
		BounceType:         text(e.BounceType),
		BounceSubtype:      text(e.BounceSubType),
		FeedbackType:       text(e.FeedbackType),
		Failure:            text(string(e.Classification.Failure)),
		Category:           text(string(e.Classification.Category)),
		Retry:              text(string(e.Classification.Retry)),
		Suppression:        text(string(e.Classification.Suppression)),
		ClassificationCode: text(e.Classification.Code),
		Region:             text(e.Region),
		Identity:           text(e.Identity),
		ConfigurationSet:   text(e.ConfigurationSet),
	}
	if c := e.Reply.Code; c >= 200 && c <= 599 {
		code := int32(c)
		p.ReplyCode = &code
	}
	if e.Classification.Failure != "" {
		v := int32(min(max(e.Classification.RulesVersion, 0), 1<<30))
		p.RulesVersion = &v
	}
	return p
}

func text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
