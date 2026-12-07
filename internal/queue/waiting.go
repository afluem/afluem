package queue

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

// MailboxWait is what waits for one mailbox: its rows by age bucket, the
// rate it was sent at over the last rollup bucket, and when it was paused.
type MailboxWait struct {
	Mailbox       string
	Total         int
	Counts        []int
	RatePerMinute float64
	PausedAt      time.Time
}

// Wait is what waits in the queue: its rows, those that expire within a
// day, those tried before and not, the oldest, and the same by mailbox,
// the most first.
type Wait struct {
	Total, Expiring24h, Retrying, NeverAttempted int
	Oldest                                       time.Time
	Mailboxes                                    []MailboxWait
}

// WaitQuery selects what Waiting counts: rows of one of SendingDomains
// (any when empty) to one of Mailboxes (any when empty), split into
// buckets by age that start at 0 and at each of AgeBounds. A row
// expires GiveUpAfter after it was queued.
type WaitQuery struct {
	Now            time.Time
	AgeBounds      []time.Duration
	GiveUpAfter    time.Duration
	SendingDomains []string
	Mailboxes      []string
}

// Waiting answers what waits in the queue at w.Now, the mailboxes paused
// among them even when nothing waits for them.
func Waiting(ctx context.Context, db store.DBTX, w WaitQuery) (Wait, error) {
	keep := func(mailbox string) bool { return len(w.Mailboxes) == 0 || slices.Contains(w.Mailboxes, mailbox) }
	bounds := make([]float64, len(w.AgeBounds))
	for i, b := range w.AgeBounds {
		bounds[i] = b.Seconds()
	}
	domains := w.SendingDomains
	if domains == nil {
		domains = []string{}
	}
	q := store.New(db)
	rows, err := q.QueueWaiting(ctx, store.QueueWaitingParams{
		Now: store.Time(w.Now), AgeBounds: bounds, ExpiringBefore: store.Time(w.Now.Add(24*time.Hour - w.GiveUpAfter)), SendingDomains: domains,
	})
	if err != nil {
		return Wait{}, fmt.Errorf("queue: waiting: %w", err)
	}
	var out Wait
	by := map[string]*MailboxWait{}
	row := func(mailbox string) *MailboxWait {
		r := by[mailbox]
		if r == nil {
			r = &MailboxWait{Mailbox: mailbox, Counts: make([]int, len(bounds)+1)}
			by[mailbox] = r
		}
		return r
	}
	for _, r := range rows {
		mailbox := delivery.MailboxOf("x@" + r.Domain).ID
		if !keep(mailbox) {
			continue
		}
		m := row(mailbox)
		n := int(r.Waiting)
		m.Total += n
		m.Counts[min(max(int(r.AgeBucket), 0), len(bounds))] += n
		out.Total += n
		out.Expiring24h += int(r.Expiring)
		if r.Attempted {
			out.Retrying += n
		} else {
			out.NeverAttempted += n
		}
		if out.Oldest.IsZero() || r.Oldest.Time.Before(out.Oldest) {
			out.Oldest = r.Oldest.Time
		}
	}
	from := w.Now.Truncate(rollups.Bucket).Add(-rollups.Bucket)
	minutes := w.Now.Sub(from).Minutes()
	sent, err := q.RollupGroups(ctx, store.RollupGroupsParams{
		SlotSeconds: w.Now.Sub(from).Seconds() + 1, RangeFrom: store.Time(from), RangeTo: store.Time(w.Now.Add(time.Second)), Mailboxes: []string{}, SendingDomains: domains,
	})
	if err != nil {
		return Wait{}, fmt.Errorf("queue: waiting: rate: %w", err)
	}
	for _, r := range sent {
		if m := by[r.Mailbox]; m != nil {
			m.RatePerMinute += float64(r.Sent) / minutes
		}
	}
	pauses, err := q.ListMailboxPauses(ctx)
	if err != nil {
		return Wait{}, fmt.Errorf("queue: waiting: pauses: %w", err)
	}
	for _, p := range pauses {
		if keep(p.Mailbox) {
			row(p.Mailbox).PausedAt = p.PausedAt.Time.UTC()
		}
	}
	for _, m := range by {
		out.Mailboxes = append(out.Mailboxes, *m)
	}
	slices.SortFunc(out.Mailboxes, func(a, b MailboxWait) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), strings.Compare(a.Mailbox, b.Mailbox))
	})
	return out, nil
}

// Depth answers how many rows wait in the queue at now and since when
// the oldest waits (zero when none does).
func Depth(ctx context.Context, db store.DBTX, now time.Time) (int, time.Time, error) {
	rows, err := store.New(db).QueueWaiting(ctx, store.QueueWaitingParams{
		Now: store.Time(now), AgeBounds: []float64{}, ExpiringBefore: store.Time(now), SendingDomains: []string{},
	})
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("queue: depth: %w", err)
	}
	var n int
	var oldest time.Time
	for _, r := range rows {
		n += int(r.Waiting)
		if oldest.IsZero() || r.Oldest.Time.Before(oldest) {
			oldest = r.Oldest.Time
		}
	}
	return n, oldest, nil
}
