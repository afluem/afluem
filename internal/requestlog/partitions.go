package requestlog

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const day = 24 * time.Hour

var partitionName = regexp.MustCompile(`^request_logs_(\d{8})$`)

// Partitions keeps one partition of request_logs per UTC day: it creates
// the partitions from yesterday to two days ahead and drops a day once
// all of it is older than Retention, so a day is kept between Retention
// and Retention plus a day.
type Partitions struct {
	Pool      *pgxpool.Pool
	Log       *slog.Logger
	Retention time.Duration
	Interval  time.Duration
	Now       func() time.Time
}

// Run keeps the partitions every Interval until ctx ends.
func (p *Partitions) Run(ctx context.Context) error {
	t := time.NewTicker(p.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		if err := p.Once(ctx); err != nil {
			p.Log.WarnContext(ctx, "request log partitions failed", "error", err)
		}
	}
}

// Once creates the partitions that are missing and drops the expired
// ones, under a lock so that two processes do not race.
func (p *Partitions) Once(ctx context.Context) error {
	today := p.Now().UTC().Truncate(day)
	expired := p.Now().UTC().Add(-p.Retention)
	return pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('request_logs'))"); err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		for d := -1; d <= 2; d++ {
			from := today.Add(time.Duration(d) * day)
			stmt := fmt.Sprintf("CREATE TABLE IF NOT EXISTS request_logs_%s PARTITION OF request_logs FOR VALUES FROM ('%s') TO ('%s')",
				from.Format("20060102"), from.Format(time.RFC3339), from.Add(day).Format(time.RFC3339))
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("create partition: %w", err)
			}
		}
		rows, err := tx.Query(ctx, `SELECT c.relname FROM pg_inherits i
JOIN pg_class c ON c.oid = i.inhrelid
JOIN pg_class parent ON parent.oid = i.inhparent
WHERE parent.relname = 'request_logs'`)
		if err != nil {
			return fmt.Errorf("partitions: %w", err)
		}
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("partitions: %w", err)
		}
		for _, name := range names {
			m := partitionName.FindStringSubmatch(name)
			if m == nil {
				continue
			}
			from, err := time.Parse("20060102", m[1])
			if err != nil || from.Add(day).After(expired) {
				continue
			}
			if _, err := tx.Exec(ctx, "DROP TABLE "+pgx.Identifier{name}.Sanitize()); err != nil {
				return fmt.Errorf("drop partition: %w", err)
			}
		}
		return nil
	})
}
