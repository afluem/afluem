package rollups

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Recent is how long the 5-minute rows stay: a 7-day window and the 7
// days before it, which getDeliveryStats and the previous-period
// comparison read, and a day of margin.
const Recent = 15 * 24 * time.Hour

// Refresh is how far back each pass copies closed hours of 5-minute
// delivery rows into the hourly rows that reports read; a late write to an
// older hour reaches them when the hour is moved, after Recent.
const Refresh = 48 * time.Hour

// moveSpan is the most 5-minute rows, by bucket time, one statement moves.
const moveSpan = 24 * time.Hour

// Compactor keeps the hourly delivery rows current for every closed hour
// and moves 5-minute delivery and reply rows older than Recent into hourly
// rows; internal/retention deletes the hourly rows past their retention.
type Compactor struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	Now  func() time.Time
}

// Once moves every 5-minute row older than Recent, a day of buckets per
// statement, copies the closed delivery hours of the last Refresh, or
// since the last copy or Recent when the last copy is older, into the
// hourly rows and marks them current (rollup_state). A move deletes the 5-minute rows and writes
// their sums in one statement: the first move of an hour replaces its
// copy with the full sum and marks it final, a later one adds the late
// rows to it, so a row is counted once. It returns how many hourly rows
// it wrote.
func (c *Compactor) Once(ctx context.Context) (int64, error) {
	now := c.Now().UTC()
	q := store.New(c.Pool)
	recent := store.Time(now.Add(-Recent).Truncate(time.Hour))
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
			n, err := m.move(ctx, store.Time(from), store.Time(to))
			if err != nil {
				return moved, fmt.Errorf("rollups: move %s rows: %w", m.name, err)
			}
			moved += n
		}
	}
	until := now.Truncate(time.Hour)
	err := pgx.BeginFunc(ctx, c.Pool, func(tx pgx.Tx) error {
		tq := store.New(tx)
		from := until.Add(-Refresh)
		last, err := tq.GetDeliveryHourlyUntil(ctx)
		if err != nil {
			return err
		}
		if last.InfinityModifier != pgtype.Finite || last.Time.Before(from) {
			from = recent.Time
			if last.InfinityModifier == pgtype.Finite && last.Time.After(from) {
				from = last.Time
			}
		}
		n, err := tq.CopyDeliveryRollups(ctx, store.CopyDeliveryRollupsParams{RangeFrom: store.Time(from), RangeTo: store.Time(until)})
		if err != nil {
			return err
		}
		moved += n
		return tq.SetDeliveryHourlyUntil(ctx, store.Time(until))
	})
	if err != nil {
		return moved, fmt.Errorf("rollups: copy closed hours: %w", err)
	}
	return moved, nil
}
