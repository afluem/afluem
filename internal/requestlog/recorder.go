package requestlog

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Recorder writes entries in batches, off the path of the request. When
// its buffer is full it drops the entry and counts it, so a slow database
// never slows an answer.
type Recorder struct {
	Pool     *pgxpool.Pool
	Log      *slog.Logger
	Batch    int
	Interval time.Duration
	Now      func() time.Time

	entries chan Entry
	dropped atomic.Int64
}

// NewRecorder returns a recorder that buffers up to size entries.
func NewRecorder(pool *pgxpool.Pool, log *slog.Logger, size int) *Recorder {
	return &Recorder{Pool: pool, Log: log, Batch: 500, Interval: time.Second, Now: time.Now, entries: make(chan Entry, size)}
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
	select {
	case r.entries <- e:
	default:
		r.dropped.Add(1)
	}
}

// Run writes the queued entries every Interval, or as soon as a batch
// fills, until ctx ends; then it writes what is left.
func (r *Recorder) Run(ctx context.Context) error {
	t := time.NewTicker(r.Interval)
	defer t.Stop()
	batch := make([]Entry, 0, r.Batch)
	for {
		select {
		case e := <-r.entries:
			batch = append(batch, e)
			if len(batch) < r.Batch {
				continue
			}
		case <-t.C:
		case <-ctx.Done():
			for {
				select {
				case e := <-r.entries:
					batch = append(batch, e)
					continue
				default:
				}
				break
			}
			end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			r.write(end, batch)
			cancel()
			return nil
		}
		r.write(ctx, batch)
		batch = batch[:0]
	}
}

// Flush writes the queued entries now; tests read the log after it.
func (r *Recorder) Flush(ctx context.Context) {
	var batch []Entry
	for {
		select {
		case e := <-r.entries:
			batch = append(batch, e)
			continue
		default:
		}
		break
	}
	r.write(ctx, batch)
}

func (r *Recorder) write(ctx context.Context, batch []Entry) {
	if dropped := r.dropped.Swap(0); dropped > 0 {
		r.Log.WarnContext(ctx, "request log buffer full, entries dropped", "dropped", dropped)
	}
	if len(batch) == 0 {
		return
	}
	rows := make([]store.InsertRequestLogsParams, 0, len(batch))
	for _, e := range batch {
		rows = append(rows, row(e))
	}
	if _, err := store.New(r.Pool).InsertRequestLogs(ctx, rows); err != nil {
		r.Log.WarnContext(ctx, "request log write failed, entries dropped", "entries", len(batch), "error", err)
	}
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
		RequestHeaders: reqHeaders, RequestBody: text(e.RequestBody), RequestTruncated: e.RequestCut,
		ResponseHeaders: respHeaders, ResponseBody: text(e.ResponseBody), ResponseTruncated: e.ResponseCut,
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

func text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
