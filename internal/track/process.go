package track

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

// Processor turns stored opens and clicks into the message's engagement,
// the hourly counters of reports and the message.opened and
// message.clicked webhooks, in one transaction per batch, and marks the
// events processed. The jobs role runs it under its lease.
type Processor struct {
	Pool  *pgxpool.Pool
	Log   *slog.Logger
	Batch int
	Now   func() time.Time
}

// maxBatches is the most batches one pass processes, so a backlog leaves
// room for the other loops.
const maxBatches = 20

// Once processes the waiting events, up to maxBatches batches, and
// reports how many it processed.
func (p *Processor) Once(ctx context.Context) (int, error) {
	total := 0
	for range maxBatches {
		n, err := p.batch(ctx)
		total += n
		if err != nil || n < p.Batch {
			return total, err
		}
	}
	return total, nil
}

type rollupKey struct {
	hour                         time.Time
	domain, sourceType, sourceID string
}

type rollup struct {
	opens, uniqueOpens, machineOpens, clicks, uniqueClicks, machineClicks int64
}

func (p *Processor) batch(ctx context.Context) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		events, err := q.ClaimTrackingEvents(ctx, int32(min(max(p.Batch, 1), math.MaxInt32))) //nolint:gosec // G115: clamped to int32
		if err != nil {
			return fmt.Errorf("claim: %w", err)
		}
		n = len(events)
		if n == 0 {
			return nil
		}
		queueIDs := make([]pgtype.UUID, 0, n)
		legacy := []string{}
		for _, e := range events {
			if uuid.UUID(e.QueueID.Bytes).Version() == 7 {
				queueIDs = append(queueIDs, e.QueueID)
			} else {
				legacy = append(legacy, e.QueueID.String())
			}
		}
		rows, err := q.TrackedMessages(ctx, store.TrackedMessagesParams{Ids: queueIDs, Legacy: legacy})
		if err != nil {
			return fmt.Errorf("messages: %w", err)
		}
		messages := make(map[string]store.TrackedMessagesRow, len(rows))
		ids := make([]pgtype.UUID, 0, len(rows))
		for _, m := range rows {
			messages[m.ProviderMessageID] = m
			ids = append(ids, m.ID)
		}
		locked, err := q.LockMessageEngagement(ctx, ids)
		if err != nil {
			return fmt.Errorf("engagement: %w", err)
		}
		engagement := make(map[pgtype.UUID]*store.MessageEngagement, len(locked))
		for i := range locked {
			engagement[locked[i].MessageID] = &locked[i]
		}
		now := p.Now()
		rollups := map[rollupKey]*rollup{}
		eventIDs := make([]int64, 0, n)
		from, to := events[0].At.Time, events[0].At.Time
		for _, e := range events {
			eventIDs = append(eventIDs, e.ID)
			from, to = minTime(from, e.At.Time), maxTime(to, e.At.Time)
			m, ok := messages[e.QueueID.String()]
			if !ok {
				continue
			}
			eng := engagement[m.ID]
			if eng == nil {
				eng = &store.MessageEngagement{MessageID: m.ID}
				engagement[m.ID] = eng
			}
			k := rollupKey{hour: e.At.Time.UTC().Truncate(time.Hour), domain: m.SendingDomain, sourceType: m.SourceType, sourceID: m.SourceID}
			r := rollups[k]
			if r == nil {
				r = &rollup{}
				rollups[k] = r
			}
			countEvent(e, eng, r)
			if err := p.fanOut(ctx, q, e, m, now); err != nil {
				return err
			}
		}
		for _, eng := range engagement {
			if !eng.LastEventAt.Valid {
				continue
			}
			if err := q.UpsertMessageEngagement(ctx, store.UpsertMessageEngagementParams{
				MessageID: eng.MessageID, Opens: eng.Opens, Clicks: eng.Clicks, MachineOpens: eng.MachineOpens, MachineClicks: eng.MachineClicks,
				OpenedAt: eng.OpenedAt, ClickedAt: eng.ClickedAt, LastEventAt: eng.LastEventAt,
			}); err != nil {
				return fmt.Errorf("engagement: %w", err)
			}
		}
		for k, r := range rollups {
			if err := q.AddEngagementRollup(ctx, store.AddEngagementRollupParams{
				Hour: pgtype.Timestamptz{Time: k.hour, Valid: true}, SendingDomain: k.domain, SourceType: k.sourceType, SourceID: k.sourceID,
				Opens: r.opens, UniqueOpens: r.uniqueOpens, MachineOpens: r.machineOpens,
				Clicks: r.clicks, UniqueClicks: r.uniqueClicks, MachineClicks: r.machineClicks,
			}); err != nil {
				return fmt.Errorf("counters: %w", err)
			}
		}
		return q.MarkTrackingEventsProcessed(ctx, store.MarkTrackingEventsProcessedParams{
			Now: pgtype.Timestamptz{Time: now, Valid: true}, FromAt: pgtype.Timestamptz{Time: from, Valid: true},
			ToAt: pgtype.Timestamptz{Time: to, Valid: true}, Ids: eventIDs,
		})
	})
	if err != nil {
		return 0, fmt.Errorf("track: process: %w", err)
	}
	return n, nil
}

// countEvent adds e to the message's engagement and to its hour's
// counters: every event counts, a machine's also as a machine event, and
// the first event of its type a person made counts as unique.
func countEvent(e store.ClaimTrackingEventsRow, eng *store.MessageEngagement, r *rollup) {
	person := e.Machine == nil
	at := pgtype.Timestamptz{Time: e.At.Time, Valid: true}
	if !eng.LastEventAt.Valid || e.At.Time.After(eng.LastEventAt.Time) {
		eng.LastEventAt = at
	}
	switch e.Type {
	case Opened:
		eng.Opens++
		r.opens++
		if !person {
			eng.MachineOpens++
			r.machineOpens++
		} else if !eng.OpenedAt.Valid {
			eng.OpenedAt = at
			r.uniqueOpens++
		}
	case Clicked:
		eng.Clicks++
		r.clicks++
		if !person {
			eng.MachineClicks++
			r.machineClicks++
		} else if !eng.ClickedAt.Valid {
			eng.ClickedAt = at
			r.uniqueClicks++
		}
	}
}

func (p *Processor) fanOut(ctx context.Context, q *store.Queries, e store.ClaimTrackingEventsRow, m store.TrackedMessagesRow, now time.Time) error {
	d := webhooks.Engagement{
		Recipient: m.Recipient, From: store.Deref(m.FromAddress), Subject: store.Deref(m.Subject), HeaderMessageID: store.Deref(m.HeaderMessageID),
		UserAgent: e.UserAgent, IP: e.Ip, Machine: store.Deref(e.Machine),
	}
	typ := webhooks.TypeOpened
	if e.Type == Clicked {
		typ = webhooks.TypeClicked
		d.URL = store.Deref(e.Url)
		if e.Link != nil {
			link := int(*e.Link)
			d.Link = &link
		}
	}
	if _, err := webhooks.FanOutEngagement(ctx, q, e.ID, typ, m.ID, e.At.Time, d, now); err != nil {
		return err
	}
	return nil
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
