package requestlog

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/afluem/afluem/internal/store"
)

// CountCap is the most requests a list counts.
const CountCap = 10_000

// ErrNotFound means the log holds no request with the id.
var ErrNotFound = errors.New("requestlog: no such request in the log")

// Filter selects the requests of a list: received in [From, To), from
// one of Sources, answered with a status of one of Classes (2 for 2xx),
// by Actor and holding every word of Words; an empty list or string
// selects any.
type Filter struct {
	From, To time.Time
	Sources  []string
	Classes  []int32
	Actor    string
	Words    []string
}

// Page is a page of a list, newest first: how many requests the list
// holds, up to CountCap and whether there are more, and whether more
// rows follow the page.
type Page struct {
	Total   int
	Capped  bool
	Entries []store.RequestLog
	More    bool
}

// List answers up to limit requests that match f, received before the
// one at afterAt with afterID (both zero for the first page).
func List(ctx context.Context, db store.DBTX, f Filter, afterAt time.Time, afterID string, limit int) (Page, error) {
	q := store.New(db)
	n, err := q.CountRequestLogs(ctx, store.CountRequestLogsParams{
		RangeFrom: store.Time(f.From), RangeTo: store.Time(f.To), Sources: f.Sources, Classes: f.Classes, Actor: f.Actor, Words: f.Words, RowLimit: CountCap + 1,
	})
	if err != nil {
		return Page{}, fmt.Errorf("requestlog: count: %w", err)
	}
	after := store.Time(afterAt)
	if afterAt.IsZero() {
		after.Valid = false
	}
	rows, err := q.ListRequestLogs(ctx, store.ListRequestLogsParams{
		RangeFrom: store.Time(f.From), RangeTo: store.Time(f.To), Sources: f.Sources, Classes: f.Classes, Actor: f.Actor, Words: f.Words,
		AfterAt: after, AfterID: afterID, RowLimit: int32(limit + 1), //nolint:gosec // G115: callers page at most 100 rows
	})
	if err != nil {
		return Page{}, fmt.Errorf("requestlog: list: %w", err)
	}
	out := Page{Total: int(min(n, CountCap)), Capped: n > CountCap, More: len(rows) > limit}
	for _, r := range rows[:min(limit, len(rows))] {
		out.Entries = append(out.Entries, store.RequestLog{
			ID: r.ID, At: r.At, Source: r.Source, Method: r.Method, Path: r.Path, Operation: r.Operation, Status: r.Status,
			DurationMs: r.DurationMs, ActorType: r.ActorType, ActorID: r.ActorID, ActorName: r.ActorName, OnBehalfOf: r.OnBehalfOf,
			Ip: r.Ip, UserAgent: r.UserAgent, MessageIds: r.MessageIds,
		})
	}
	return out, nil
}

// Get answers the request id names, with its headers and bodies.
func Get(ctx context.Context, db store.DBTX, id string) (store.RequestLog, error) {
	at, ok := AtOf(id)
	if !ok {
		return store.RequestLog{}, ErrNotFound
	}
	r, err := store.New(db).GetRequestLog(ctx, store.GetRequestLogParams{At: store.Time(at), ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.RequestLog{}, ErrNotFound
	}
	if err != nil {
		return store.RequestLog{}, fmt.Errorf("requestlog: get: %w", err)
	}
	return r, nil
}
