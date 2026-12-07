package requestlog

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/batch"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/store"
)

// Recorder writes entries in batches (internal/batch), off the path of
// the request, with their 5-minute counters in the same transaction. A
// full buffer drops the entry and a failed write drops the batch, each
// counted, so a slow database never slows an answer.
type Recorder struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// BodyLimit is the most of each body kept, 0 none; clamped to 0 and
	// MaxBodyLimit.
	BodyLimit int
	// SendBodies keeps the request body of a send (Note.MarkSend, an SMTP
	// DATA); without it that body is left out and marked as cut.
	SendBodies bool
	Now        func() time.Time

	w *batch.Writer[Entry]
}

// NewRecorder returns a recorder that buffers up to size entries.
func NewRecorder(pool *pgxpool.Pool, log *slog.Logger, size int) *Recorder {
	r := &Recorder{Pool: pool, Log: log, Now: time.Now, BodyLimit: BodyLimit, w: batch.New[Entry](size)}
	r.w.Name, r.w.Log, r.w.Dropped, r.w.Write = "request log entries", log, metrics.RequestLogDropped, r.write
	return r
}

// Limit is the most of each body r keeps.
func (r *Recorder) Limit() int {
	return min(max(r.BodyLimit, 0), MaxBodyLimit)
}

func (r *Recorder) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}
	return r.Now()
}

// Record queues e for the next batch.
func (r *Recorder) Record(e Entry) {
	if r == nil {
		return
	}
	r.w.Add(e)
}

// Run writes the queued entries every second, or as soon as 500 are
// queued, until ctx ends; then it writes what is left.
func (r *Recorder) Run(ctx context.Context) error {
	return r.w.Run(ctx)
}

// Flush writes the queued entries now; tests read the log after it.
func (r *Recorder) Flush(ctx context.Context) {
	_ = r.w.Flush(ctx)
}

func (r *Recorder) write(ctx context.Context, batch []Entry) error {
	rows := make([]store.InsertRequestLogsParams, 0, len(batch))
	for _, e := range batch {
		rows = append(rows, row(e))
	}
	return pgx.BeginFunc(ctx, r.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.InsertRequestLogs(ctx, rows); err != nil {
			return err
		}
		return q.AddRequestRollups(ctx, rollupsOf(batch))
	})
}

// Bucket is the width of the request counters that reports read.
const Bucket = 5 * time.Minute

type rollupKey struct {
	bucket                                time.Time
	source, operation, actorType, actorID string
	status                                int
}

// rollupsOf sums batch by 5-minute bucket, source, operation, status and
// actor, so one statement adds each counter once.
func rollupsOf(batch []Entry) store.AddRequestRollupsParams {
	type sum struct {
		name               string
		requests, duration int64
	}
	sums := map[rollupKey]*sum{}
	var order []rollupKey
	for _, e := range batch {
		k := rollupKey{e.At.UTC().Truncate(Bucket), e.Source, e.Operation, e.Actor.Type, e.Actor.ID, min(max(e.Status, 0), 999)}
		s, ok := sums[k]
		if !ok {
			s = &sum{}
			sums[k] = s
			order = append(order, k)
		}
		s.name = e.Actor.Name
		s.requests++
		s.duration += max(e.Duration.Milliseconds(), 0)
	}
	var p store.AddRequestRollupsParams
	for _, k := range order {
		s := sums[k]
		p.Buckets = append(p.Buckets, pgtype.Timestamptz{Time: k.bucket, Valid: true})
		p.Sources = append(p.Sources, k.source)
		p.Operations = append(p.Operations, k.operation)
		p.Statuses = append(p.Statuses, int32(k.status)) //nolint:gosec // G115: the status is clamped to 0..999
		p.ActorTypes = append(p.ActorTypes, k.actorType)
		p.ActorIds = append(p.ActorIds, k.actorID)
		p.ActorNames = append(p.ActorNames, s.name)
		p.RequestCounts = append(p.RequestCounts, s.requests)
		p.Durations = append(p.Durations, s.duration)
	}
	return p
}

func row(e Entry) store.InsertRequestLogsParams {
	reqHeaders, _ := json.Marshal(nonNil(e.RequestHeaders))
	respHeaders, _ := json.Marshal(nonNil(e.ResponseHeaders))
	return store.InsertRequestLogsParams{
		ID: e.ID, At: pgtype.Timestamptz{Time: e.At.UTC().Truncate(time.Microsecond), Valid: true},
		Source: e.Source, Method: e.Method, Path: clean(e.Path), Operation: e.Operation,
		Status: int32(min(max(e.Status, 0), 999)), DurationMs: int32(min(max(e.Duration.Milliseconds(), 0), math.MaxInt32)),
		ActorType: e.Actor.Type, ActorID: e.Actor.ID, ActorName: e.Actor.Name, OnBehalfOf: e.Actor.OnBehalfOf,
		Ip: e.IP, UserAgent: e.UserAgent, Query: e.Query, MessageIds: nonNilSlice(e.MessageIDs),
		RequestHeaders: reqHeaders, RequestBody: store.Text(e.RequestBody), RequestTruncated: e.RequestCut,
		ResponseHeaders: respHeaders, ResponseBody: store.Text(e.ResponseBody), ResponseTruncated: e.ResponseCut,
		GrantID: e.Actor.Grant,
	}
}

func nonNil(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func nonNilSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
