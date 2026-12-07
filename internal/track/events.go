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

	"github.com/afluem/afluem/internal/batch"
	"github.com/afluem/afluem/internal/metrics"
)

// Types of tracking event.
const (
	Opened  = "opened"
	Clicked = "clicked"
)

// Event is one open or click as the track role saw it.
type Event struct {
	At      time.Time
	QueueID uuid.UUID
	Type    string
	// Link is the position of the clicked link, -1 for an open.
	Link      int
	URL       string
	UserAgent string
	IP        string
	// Machine names who made an event no person made, empty for a
	// person (MachineAppleMPP, MachineScanner, MachinePrefetch).
	Machine string
}

// PostgresSink writes events into the partitioned tracking_events table
// with COPY; the jobs role turns them into counters and webhooks.
type PostgresSink struct {
	Pool *pgxpool.Pool
}

var eventColumns = []string{"at", "queue_id", "type", "link", "url", "user_agent", "ip", "machine"}

// Write copies events in one statement; when it fails it stores none
// of them, so a Buffer can write them again.
func (s PostgresSink) Write(ctx context.Context, events []Event) error {
	_, err := s.Pool.CopyFrom(ctx, pgx.Identifier{"tracking_events"}, eventColumns, pgx.CopyFromSlice(len(events), func(i int) ([]any, error) {
		e := events[i]
		var link *int32
		var target, machine *string
		if e.Type == Clicked {
			n := int32(min(max(e.Link, 0), math.MaxInt32)) //nolint:gosec // G115: clamped to int32
			link, target = &n, &e.URL
		}
		if e.Machine != "" {
			machine = &e.Machine
		}
		return []any{
			pgtype.Timestamptz{Time: e.At, Valid: true}, pgtype.UUID{Bytes: e.QueueID, Valid: true}, e.Type, link, target,
			truncate(e.UserAgent, 512), e.IP, machine,
		}, nil
	}))
	if err != nil {
		return fmt.Errorf("track: write events: %w", err)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// Buffer holds events off the path of the request and writes them to
// write in batches (internal/batch), so an open or a click is answered at
// once whatever the database does. While the sink fails, Buffer keeps the
// batch and writes it again after a backoff from one second to Backoff;
// once the buffer is full, a new event is dropped and counted.
type Buffer struct {
	*batch.Writer[Event]
}

// NewBuffer returns a buffer that holds up to size events.
func NewBuffer(write func(context.Context, []Event) error, log *slog.Logger, size int) *Buffer {
	w := batch.New[Event](size)
	w.Write, w.Name, w.Log, w.Batch, w.Policy = write, "tracking events", log, 1000, batch.Retry
	w.Dropped, w.Failed, w.Queued = metrics.TrackingDropped, metrics.TrackingWriteErrors, metrics.TrackingBuffered
	return &Buffer{w}
}

// Record queues e for the next batch and reports false when the buffer
// is full and e was dropped.
func (b *Buffer) Record(e Event) bool {
	return b.Add(e)
}
