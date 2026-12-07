// Package retention keeps each kept table within its retention, and is
// the only place that deletes old rows; the jobs role runs it.
//
// The tables partitioned by UTC day (internal/partitions) lose a day
// whole once all of it is past the retention: messages, their SMTP
// sessions, their opens and clicks and their delivery events after
// AFLUEM_MESSAGE_RETENTION, the request log after
// AFLUEM_REQUEST_LOG_RETENTION. Retention also creates the days ahead.
//
// The other tables are deleted in batches, so no statement holds many row
// locks or runs long: DMARC aggregate reports and the hourly counters
// behind reports after AFLUEM_REPORTS_RETENTION, the hourly send counts of
// sending addresses once no warm-up view reads them, the hourly counts of
// each source once its limit no longer reads them, expired
// Idempotency-Keys, webhook deliveries after webhooks.Retention, the
// queue bodies no row names (the only path that deletes a body), console
// sessions past their expiry or idle timeout, expired sign-up codes, OAuth
// codes and tokens, OAuth clients nobody authorized within
// auth.UnusedClient, TLS report states after TLSReports, and delivery
// nodes not seen for nodes.Forget. The requests that read those rows
// ignore an expired one by its expiry column, so a row waits for the next
// pass without effect.
package retention

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/nodes"
	"github.com/afluem/afluem/internal/partitions"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

// IPSends is how long the hourly send counts of each sending address
// stay: the 7 days of warm-up the console shows, and a day of margin.
const IPSends = 8 * 24 * time.Hour

// BodyGrace is how old a queue body no row names must be before it is
// deleted, so the body of a transaction that is still queuing its rows
// stays.
const BodyGrace = time.Hour

// SourceHours is how long the hourly counts of each source stay: the
// current hour the limit reads, and one before it.
const SourceHours = 2 * time.Hour

// maxBatches bounds the statements per table in one pass, so a large
// backlog is deleted over several passes.
const maxBatches = 100

// TLSReports is how long the state of a TLS report (sent, failed, no
// rua) stays after its day.
const TLSReports = 30 * 24 * time.Hour

// Retention keeps the tables within their retention.
type Retention struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// Messages is AFLUEM_MESSAGE_RETENTION.
	Messages time.Duration
	// Reports is AFLUEM_REPORTS_RETENTION, which DMARC reports and the
	// hourly counters follow.
	Reports time.Duration
	// RequestLogs is AFLUEM_REQUEST_LOG_RETENTION.
	RequestLogs time.Duration
	// Batch is the most rows one statement deletes; zero is 1000.
	Batch int
	Now   func() time.Time
}

// Once creates the partitions ahead, drops the expired ones, deletes,
// table by table, the rows past their retention, and returns how many
// rows it deleted.
func (r *Retention) Once(ctx context.Context) (int64, error) {
	now := r.Now()
	if err := partitions.Ensure(ctx, r.Pool, now, partitions.All...); err != nil {
		return 0, fmt.Errorf("retention: %w", err)
	}
	for _, p := range []struct {
		table partitions.Table
		keep  time.Duration
	}{
		{partitions.Messages, r.Messages},
		{partitions.MTASessions, r.Messages},
		{partitions.MessageEngagement, r.Messages},
		{partitions.DeliveryEvents, r.Messages},
		{partitions.TrackingEvents, r.Messages},
		{partitions.RequestLogs, r.RequestLogs},
	} {
		if p.keep <= 0 {
			continue
		}
		n, err := partitions.Drop(ctx, r.Pool, p.table, now, p.keep)
		metrics.RetentionDropped.WithLabelValues(p.table.Name).Add(float64(n))
		if err != nil {
			return 0, fmt.Errorf("retention: %w", err)
		}
		if n > 0 && r.Log != nil {
			r.Log.InfoContext(ctx, "retention dropped old partitions", "table", p.table.Name, "partitions", n)
		}
	}

	q := store.New(r.Pool)
	batch := r.Batch
	if batch <= 0 {
		batch = 1000
	}
	limit := int32(min(batch, 1<<20)) //nolint:gosec // G115: clamped
	reports := store.Time(now.Add(-r.Reports).Truncate(time.Hour))
	steps := []struct {
		table string
		del   func(context.Context) (int64, error)
	}{
		{"ip_sends", func(ctx context.Context) (int64, error) {
			return q.DeleteOldIPSends(ctx, store.DeleteOldIPSendsParams{Before: store.Time(now.Add(-IPSends)), Max: limit})
		}},
		{"dmarc_reports", func(ctx context.Context) (int64, error) {
			return q.DeleteOldDMARCReports(ctx, store.DeleteOldDMARCReportsParams{Before: store.Time(now.Add(-r.Reports)), Max: max(limit/10, 1)})
		}},
		{"mta_bodies", func(ctx context.Context) (int64, error) {
			return q.DeleteUnusedMTABodies(ctx, store.DeleteUnusedMTABodiesParams{Before: store.Time(now.Add(-BodyGrace)), Max: max(limit/10, 1)})
		}},
		{"source_hours", func(ctx context.Context) (int64, error) {
			return q.DeleteOldSourceHours(ctx, store.DeleteOldSourceHoursParams{Before: store.Time(now.Add(-SourceHours)), Max: limit})
		}},
		{"idempotency_keys", func(ctx context.Context) (int64, error) {
			return q.DeleteOldIdempotencyKeys(ctx, store.DeleteOldIdempotencyKeysParams{Before: store.Time(now.Add(-queue.IdempotencyWindow)), Max: limit})
		}},
		{"webhook_deliveries", func(ctx context.Context) (int64, error) {
			return q.DeleteOldWebhookDeliveries(ctx, store.DeleteOldWebhookDeliveriesParams{Before: store.Time(now.Add(-webhooks.Retention)), Max: limit})
		}},
		{"sessions", func(ctx context.Context) (int64, error) {
			return q.DeleteExpiredSessions(ctx, store.DeleteExpiredSessionsParams{At: store.Time(now), IdleBefore: store.Time(now.Add(-auth.IdleTimeout)), Max: limit})
		}},
		{"signup_codes", func(ctx context.Context) (int64, error) {
			return q.DeleteExpiredSignupCodes(ctx, store.DeleteExpiredSignupCodesParams{At: store.Time(now), Max: limit})
		}},
		{"oauth_codes", func(ctx context.Context) (int64, error) {
			return q.DeleteExpiredOAuthCodes(ctx, store.DeleteExpiredOAuthCodesParams{At: store.Time(now), Max: limit})
		}},
		{"oauth_tokens", func(ctx context.Context) (int64, error) {
			return q.DeleteExpiredOAuthTokens(ctx, store.DeleteExpiredOAuthTokensParams{At: store.Time(now), Max: limit})
		}},
		{"oauth_clients", func(ctx context.Context) (int64, error) {
			return q.DeleteStaleOAuthClients(ctx, store.DeleteStaleOAuthClientsParams{Before: store.Time(now.Add(-auth.UnusedClient)), Max: limit})
		}},
		{"tlsrpt_reports", func(ctx context.Context) (int64, error) {
			return q.DeleteOldTLSReports(ctx, store.DeleteOldTLSReportsParams{Before: pgtype.Date{Time: now.UTC().Add(-TLSReports), Valid: true}, Max: limit})
		}},
		{"mta_nodes", func(ctx context.Context) (int64, error) {
			return q.DeleteForgottenMTANodes(ctx, store.DeleteForgottenMTANodesParams{ForgetSeconds: nodes.Forget.Seconds(), Max: limit})
		}},
		{"delivery_rollups_hourly", once(func(ctx context.Context) (int64, error) { return q.DeleteOldHourlyRollups(ctx, reports) })},
		{"reply_rollups_hourly", once(func(ctx context.Context) (int64, error) { return q.DeleteOldHourlyReplyRollups(ctx, reports) })},
		{"ip_rollups", once(func(ctx context.Context) (int64, error) { return q.DeleteOldIPRollups(ctx, reports) })},
		{"request_rollups", once(func(ctx context.Context) (int64, error) { return q.DeleteOldRequestRollups(ctx, reports) })},
		{"engagement_rollups", once(func(ctx context.Context) (int64, error) { return q.DeleteEngagementRollups(ctx, reports) })},
	}
	var total int64
	for _, s := range steps {
		for range maxBatches {
			n, err := s.del(ctx)
			if err != nil {
				return total, fmt.Errorf("retention: %s: %w", s.table, err)
			}
			total += n
			metrics.RetentionDeleted.WithLabelValues(s.table).Add(float64(n))
			if n == 0 {
				break
			}
		}
	}
	if total > 0 && r.Log != nil {
		r.Log.InfoContext(ctx, "retention deleted old rows", "rows", total)
	}
	return total, nil
}

// once runs del in the first batch of a pass and reports nothing after
// it, for the counters a single statement deletes: an hour of them is a
// few rows per key.
func once(del func(context.Context) (int64, error)) func(context.Context) (int64, error) {
	done := false
	return func(ctx context.Context) (int64, error) {
		if done {
			return 0, nil
		}
		done = true
		return del(ctx)
	}
}
