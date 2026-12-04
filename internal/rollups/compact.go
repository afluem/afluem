package rollups

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Recent is how long the 5-minute rows stay: a 7-day window and the 7
// days before it, which getDeliveryStats and the previous-period
// comparison read, and a day of margin.
const Recent = 15 * 24 * time.Hour

// moveSpan is the most 5-minute rows, by bucket time, one statement moves.
const moveSpan = 24 * time.Hour

// Compactor moves 5-minute delivery and reply rows older than Recent
// into hourly rows, deletes source rows older than Recent, and deletes
// hourly and IP rows older than Retention.
type Compactor struct {
	Pool      *pgxpool.Pool
	Log       *slog.Logger
	Interval  time.Duration
	Retention time.Duration
	Now       func() time.Time
}

// Run compacts every Interval until ctx ends.
func (c *Compactor) Run(ctx context.Context) error {
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		if _, err := c.Once(ctx); err != nil {
			c.Log.WarnContext(ctx, "rollup compaction failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Once moves every 5-minute row older than Recent, a day of buckets per
// statement, and deletes the rows past their retention. Each move
// deletes the 5-minute rows and adds their sums to the hourly rows in
// one statement, so a row is counted once, and a late event that writes
// an old bucket again is moved by a later pass. It returns how many
// hourly rows the moves wrote.
func (c *Compactor) Once(ctx context.Context) (int64, error) {
	now := c.Now().UTC()
	q := store.New(c.Pool)
	recent := ts(now.Add(-Recent).Truncate(time.Hour))
	var moved int64
	for _, m := range []struct {
		name   string
		oldest func(context.Context, pgtype.Timestamptz) (pgtype.Timestamptz, error)
		move   func(context.Context, pgtype.Timestamptz, pgtype.Timestamptz) (int64, error)
	}{
		{"delivery", q.OldestRollupBucket, func(ctx context.Context, from, to pgtype.Timestamptz) (int64, error) {
			return q.MoveDeliveryRollups(ctx, store.MoveDeliveryRollupsParams{RangeFrom: from, RangeTo: to})
		}},
		{"reply", q.OldestReplyRollupBucket, func(ctx context.Context, from, to pgtype.Timestamptz) (int64, error) {
			return q.MoveReplyRollups(ctx, store.MoveReplyRollupsParams{RangeFrom: from, RangeTo: to})
		}},
	} {
		for {
			oldest, err := m.oldest(ctx, recent)
			if err != nil {
				return moved, fmt.Errorf("rollups: oldest %s bucket: %w", m.name, err)
			}
			if !oldest.Valid {
				break
			}
			from := oldest.Time.UTC().Truncate(time.Hour)
			to := from.Add(moveSpan)
			if to.After(recent.Time) {
				to = recent.Time
			}
			n, err := m.move(ctx, ts(from), ts(to))
			if err != nil {
				return moved, fmt.Errorf("rollups: move %s rows: %w", m.name, err)
			}
			moved += n
		}
	}
	if _, err := q.DeleteOldSourceRollups(ctx, recent); err != nil {
		return moved, fmt.Errorf("rollups: delete old source rows: %w", err)
	}
	expired := ts(now.Add(-c.Retention).Truncate(time.Hour))
	for name, del := range map[string]func(context.Context, pgtype.Timestamptz) (int64, error){
		"hourly delivery": q.DeleteOldHourlyRollups,
		"hourly reply":    q.DeleteOldHourlyReplyRollups,
		"IP":              q.DeleteOldIPRollups,
	} {
		if _, err := del(ctx, expired); err != nil {
			return moved, fmt.Errorf("rollups: delete old %s rows: %w", name, err)
		}
	}
	return moved, nil
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
