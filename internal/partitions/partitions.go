// Package partitions keeps the tables partitioned by UTC day: it creates
// each day's partition ahead of the writes and, for the retention job,
// drops a day whole once all of it is past the table's retention, which
// writes no WAL per row, unlike a DELETE.
//
// A table is partitioned by a timestamptz column, or by a UUIDv7 id whose
// first 48 bits are the Unix time in milliseconds, so one partition holds
// the rows whose id was made that day. A partition is named
// <table>_<yyyymmdd>.
package partitions

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Day is the span of one partition.
const Day = 24 * time.Hour

// Ahead is how many days after today Ensure creates, so writes keep a
// partition while the jobs role is down for less than that.
const Ahead = 7

// Key is how a table is partitioned.
type Key int

// Keys of a partitioned table.
const (
	// ByTime partitions by a timestamptz column.
	ByTime Key = iota
	// ByUUIDv7 partitions by a UUIDv7 column.
	ByUUIDv7
)

// Table is a table partitioned by day.
type Table struct {
	Name string
	Key  Key
}

// The partitioned tables.
var (
	Messages          = Table{Name: "messages", Key: ByUUIDv7}
	MTASessions       = Table{Name: "mta_sessions", Key: ByUUIDv7}
	MessageEngagement = Table{Name: "message_engagement", Key: ByUUIDv7}
	DeliveryEvents    = Table{Name: "delivery_events", Key: ByUUIDv7}
	TrackingEvents    = Table{Name: "tracking_events", Key: ByTime}
	RequestLogs       = Table{Name: "request_logs", Key: ByTime}
)

// All are the partitioned tables, which every process that writes ensures
// at start.
var All = []Table{Messages, MTASessions, MessageEngagement, DeliveryEvents, TrackingEvents, RequestLogs}

var name = regexp.MustCompile(`_(\d{8})$`)

// Bound is the lower bound of the partition of the UTC day of t, as SQL
// text of the table's key.
func (t Table) Bound(day time.Time) string {
	day = day.UTC().Truncate(Day)
	if t.Key == ByUUIDv7 {
		return UUIDv7At(day).String()
	}
	return day.Format(time.RFC3339)
}

// UUIDv7At is the smallest UUIDv7 of the millisecond of t: its time and
// zeros, the lower bound of the ids made from t on.
func UUIDv7At(t time.Time) uuid.UUID {
	var u uuid.UUID
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(t.UnixMilli())) //nolint:gosec // G115: a time after 1970
	copy(u[:6], ms[2:])
	return u
}

// NewUUIDv7 returns a random UUIDv7 of the millisecond of t, the id of a
// row that belongs to t's day.
func NewUUIDv7(t time.Time) uuid.UUID {
	u := UUIDv7At(t)
	_, _ = rand.Read(u[6:])
	u[6] = 0x70 | u[6]&0x0f
	u[8] = 0x80 | u[8]&0x3f
	return u
}

func (t Table) partition(day time.Time) string {
	return t.Name + "_" + day.UTC().Format("20060102")
}

// Ensure creates the missing partitions of each table from yesterday to
// Ahead days after now, under a transaction lock so that processes
// starting together do not race.
func Ensure(ctx context.Context, pool *pgxpool.Pool, now time.Time, tables ...Table) error {
	today := now.UTC().Truncate(Day)
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('partitions'))"); err != nil {
			return fmt.Errorf("partitions: lock: %w", err)
		}
		for _, t := range tables {
			for d := -1; d <= Ahead; d++ {
				from := today.Add(time.Duration(d) * Day)
				var exists bool
				if err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", t.partition(from)).Scan(&exists); err != nil {
					return fmt.Errorf("partitions: %s: %w", t.Name, err)
				}
				if exists {
					continue
				}
				stmt := fmt.Sprintf("CREATE TABLE %s PARTITION OF %s FOR VALUES FROM ('%s') TO ('%s')",
					pgx.Identifier{t.partition(from)}.Sanitize(), pgx.Identifier{t.Name}.Sanitize(), t.Bound(from), t.Bound(from.Add(Day)))
				if _, err := tx.Exec(ctx, stmt); err != nil {
					return fmt.Errorf("partitions: create %s: %w", t.partition(from), err)
				}
			}
		}
		return nil
	})
}

// Drop detaches and drops each partition of t whose whole day is older
// than now minus keep, so a row stays between keep and keep plus a day,
// and returns how many it dropped. It runs outside a transaction, so the
// detach does not block the writes to the table; one caller at a time,
// the retention job.
func Drop(ctx context.Context, pool *pgxpool.Pool, t Table, now time.Time, keep time.Duration) (int, error) {
	expired := now.UTC().Add(-keep)
	rows, err := pool.Query(ctx, `SELECT c.relname FROM pg_inherits i
JOIN pg_class c ON c.oid = i.inhrelid
JOIN pg_class parent ON parent.oid = i.inhparent
WHERE parent.relname = $1 ORDER BY 1`, t.Name)
	if err != nil {
		return 0, fmt.Errorf("partitions: %s: %w", t.Name, err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, fmt.Errorf("partitions: %s: %w", t.Name, err)
	}
	dropped := 0
	for _, n := range names {
		m := name.FindStringSubmatch(n)
		if m == nil || n != t.Name+m[0] {
			continue
		}
		from, err := time.Parse("20060102", m[1])
		if err != nil || from.Add(Day).After(expired) {
			continue
		}
		detach := fmt.Sprintf("ALTER TABLE %s DETACH PARTITION %s CONCURRENTLY", pgx.Identifier{t.Name}.Sanitize(), pgx.Identifier{n}.Sanitize())
		if _, err := pool.Exec(ctx, detach); err != nil && !pending(err) {
			return dropped, fmt.Errorf("partitions: detach %s: %w", n, err)
		} else if err != nil {
			finalize := fmt.Sprintf("ALTER TABLE %s DETACH PARTITION %s FINALIZE", pgx.Identifier{t.Name}.Sanitize(), pgx.Identifier{n}.Sanitize())
			if _, err := pool.Exec(ctx, finalize); err != nil {
				return dropped, fmt.Errorf("partitions: finalize the detach of %s: %w", n, err)
			}
		}
		if _, err := pool.Exec(ctx, "DROP TABLE "+pgx.Identifier{n}.Sanitize()); err != nil {
			return dropped, fmt.Errorf("partitions: drop %s: %w", n, err)
		}
		dropped++
	}
	return dropped, nil
}

func pending(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "55000"
}
