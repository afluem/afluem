package httpapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

// queueAges are the age buckets of the queue, by waiting time.
var queueAges = []QueueAgeBucket{
	{Label: "5m", MinSeconds: 0, MaxSeconds: new(300)},
	{Label: "10m", MinSeconds: 300, MaxSeconds: new(600)},
	{Label: "20m", MinSeconds: 600, MaxSeconds: new(1200)},
	{Label: "40m", MinSeconds: 1200, MaxSeconds: new(2400)},
	{Label: "80m", MinSeconds: 2400, MaxSeconds: new(4800)},
	{Label: "160m", MinSeconds: 4800, MaxSeconds: new(9600)},
	{Label: "320m", MinSeconds: 9600, MaxSeconds: new(19200)},
	{Label: "640m+", MinSeconds: 19200},
}

// GetStatsQueue answers what waits now: messages a provider deferred,
// which the provider retries, and mta_queue rows the instance has not
// delivered yet. Expiring counts only mta_queue, whose lifetime is the
// instance's own; a provider's retry lifetime is its own and not known
// here.
func (s Server) GetStatsQueue(ctx context.Context, req GetStatsQueueRequestObject) (GetStatsQueueResponseObject, error) {
	p := req.Params
	now := time.Now().UTC()
	out := GetStatsQueue200JSONResponse{AsOf: now, AgeBuckets: queueAges, Providers: []QueueProviderRow{}}
	if nonEmpty(p.Source) || nonEmpty(p.IpPool) {
		return out, nil
	}
	bounds := make([]float64, 0, len(queueAges)-1)
	for _, b := range queueAges[1:] {
		bounds = append(bounds, float64(b.MinSeconds))
	}
	domains := []string{}
	if p.SendingDomain != nil {
		for _, d := range *p.SendingDomain {
			domains = append(domains, strings.ToLower(d))
		}
	}
	keep := func(mailbox string) bool {
		return p.Provider == nil || len(*p.Provider) == 0 || slices.Contains(*p.Provider, mailbox)
	}

	q := store.New(s.pool)
	rows, err := q.QueueWaiting(ctx, store.QueueWaitingParams{
		Now: ts(now), AgeBounds: bounds, ExpiringBefore: ts(now.Add(24*time.Hour - s.giveUp)), SendingDomains: domains,
	})
	if err != nil {
		return nil, fmt.Errorf("queue: %w", err)
	}
	byMailbox := map[string]*QueueProviderRow{}
	var oldest time.Time
	for _, r := range rows {
		mailbox := delivery.MailboxOf("x@" + r.Domain).ID
		if !keep(mailbox) {
			continue
		}
		row := byMailbox[mailbox]
		if row == nil {
			row = &QueueProviderRow{Provider: mailboxValue(mailbox), Counts: make([]int, len(queueAges))}
			byMailbox[mailbox] = row
		}
		n := int(r.Waiting)
		row.Total += n
		row.Counts[min(max(int(r.AgeBucket), 0), len(queueAges)-1)] += n
		out.Total += n
		out.Expiring24h += int(r.Expiring)
		if r.Attempted {
			out.Retrying += n
		} else {
			out.NeverAttempted += n
		}
		if oldest.IsZero() || r.Oldest.Time.Before(oldest) {
			oldest = r.Oldest.Time
		}
	}
	if !oldest.IsZero() {
		out.OldestSeconds = int(now.Sub(oldest).Seconds())
	}

	from := now.Truncate(rollups.Bucket).Add(-rollups.Bucket)
	minutes := now.Sub(from).Minutes()
	sent, err := q.RollupGroups(ctx, store.RollupGroupsParams{
		SlotSeconds: now.Sub(from).Seconds() + 1, RangeFrom: ts(from), RangeTo: ts(now.Add(time.Second)), Mailboxes: []string{}, SendingDomains: domains,
	})
	if err != nil {
		return nil, fmt.Errorf("queue: rate: %w", err)
	}
	for _, r := range sent {
		row := byMailbox[r.Mailbox]
		if row == nil {
			continue
		}
		row.RatePerMinute += float32(float64(r.Sent) / minutes)
	}
	pauses, err := q.ListMailboxPauses(ctx)
	if err != nil {
		return nil, fmt.Errorf("queue: pauses: %w", err)
	}
	for _, pause := range pauses {
		if !keep(pause.Mailbox) {
			continue
		}
		row := byMailbox[pause.Mailbox]
		if row == nil {
			row = &QueueProviderRow{Provider: mailboxValue(pause.Mailbox), Counts: make([]int, len(queueAges))}
			byMailbox[pause.Mailbox] = row
		}
		at := pause.PausedAt.Time.UTC()
		row.PausedAt = &at
	}
	for _, row := range byMailbox {
		out.Providers = append(out.Providers, *row)
	}
	slices.SortFunc(out.Providers, func(a, b QueueProviderRow) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), strings.Compare(a.Provider.Id, b.Provider.Id))
	})
	return out, nil
}

// queueMailbox resolves a provider of the queue: a mailbox provider such
// as gmail, or other.
func queueMailbox(id string) (DimensionValue, error) {
	if id == delivery.OtherMailbox.ID {
		return mailboxValue(id), nil
	}
	for _, m := range delivery.Mailboxes {
		if m.ID == id {
			return mailboxValue(id), nil
		}
	}
	return DimensionValue{}, notFound("no mailbox provider " + id)
}

// RetryQueue moves the next attempt of every message the instance
// delivers itself and that waits for the provider after a deferral to
// now.
func (s Server) RetryQueue(ctx context.Context, req RetryQueueRequestObject) (RetryQueueResponseObject, error) {
	provider, err := queueMailbox(req.Provider)
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	if _, err := q.GetMailboxPause(ctx, req.Provider); err == nil {
		return nil, conflict(provider.Label + " is paused; resume it to retry its mail")
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("retry queue: %w", err)
	}
	n, err := q.RetryMailbox(ctx, store.RetryMailboxParams{Mailbox: req.Provider, Now: ts(time.Now().UTC())})
	if err != nil {
		return nil, fmt.Errorf("retry queue: %w", err)
	}
	return RetryQueue200JSONResponse{Provider: provider, Retried: int(n)}, nil
}

// PauseQueue holds the instance's delivery to the provider; pausing a
// paused one keeps when it was paused.
func (s Server) PauseQueue(ctx context.Context, req PauseQueueRequestObject) (PauseQueueResponseObject, error) {
	provider, err := queueMailbox(req.Provider)
	if err != nil {
		return nil, err
	}
	p, err := store.New(s.pool).PauseMailbox(ctx, store.PauseMailboxParams{Mailbox: req.Provider, At: ts(time.Now().UTC())})
	if err != nil {
		return nil, fmt.Errorf("pause queue: %w", err)
	}
	at := p.PausedAt.Time.UTC()
	return PauseQueue200JSONResponse{Provider: provider, PausedAt: &at}, nil
}

// ResumeQueue delivers to the provider again.
func (s Server) ResumeQueue(ctx context.Context, req ResumeQueueRequestObject) (ResumeQueueResponseObject, error) {
	provider, err := queueMailbox(req.Provider)
	if err != nil {
		return nil, err
	}
	if err := store.New(s.pool).ResumeMailbox(ctx, req.Provider); err != nil {
		return nil, fmt.Errorf("resume queue: %w", err)
	}
	return ResumeQueue200JSONResponse{Provider: provider}, nil
}
