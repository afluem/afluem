// Package worker runs the worker role: it keeps one event source running
// for each active provider connection and stores what they read, and it
// builds the dispatcher that sends the outbox.
package worker

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/store"
)

// Interval is how often a Supervisor built by New reads the connections.
const Interval = time.Minute

// Poll is how often a Supervisor built by New looks for connections
// disconnected or added since its last read.
const Poll = 5 * time.Second

// Connection is a provider connection as a source needs it.
type Connection struct {
	ID         string
	Provider   string
	Region     string
	QueueURL   string
	RoleARN    string
	ExternalID string
}

// Supervisor keeps one event source running per active connection. Every
// Interval it reads the connections, starts a source for each new one,
// stops the source of each one that is gone, and starts again a source
// that stopped on its own. Several supervisors, in one process or many,
// may run at once: each reads every queue and storing is idempotent.
type Supervisor struct {
	// List returns the active connections.
	List func(context.Context) ([]Connection, error)
	// NewSource builds the source of a connection.
	NewSource func(context.Context, Connection) (delivery.EventSource, error)
	// Emit stores an event; sources acknowledge after it returns nil.
	Emit     func(context.Context, delivery.Event) error
	Log      *slog.Logger
	Interval time.Duration
	// Poll, when above 0, is how often the supervisor also reads the
	// connections between two Intervals, only to stop the source of a
	// connection that is gone and to start one for a new connection; a
	// source that stopped on its own starts again only at the next
	// Interval.
	Poll time.Duration
}

type running struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Run supervises until ctx is done, then stops every source, waits for
// each to return, and returns nil.
func (s *Supervisor) Run(ctx context.Context) error {
	sources := map[string]*running{}
	defer func() {
		for _, r := range sources {
			r.cancel()
		}
		for _, r := range sources {
			<-r.done
		}
	}()
	ticker := time.NewTicker(s.Interval)
	defer ticker.Stop()
	var poll <-chan time.Time
	if s.Poll > 0 {
		pt := time.NewTicker(s.Poll)
		defer pt.Stop()
		poll = pt.C
	}
	full := true
	for {
		s.reconcile(ctx, sources, full)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			full = true
		case <-poll:
			full = false
		}
	}
}

// reconcile stops the sources of connections that are gone and starts one
// for each connection without a source. A full reconcile first forgets the
// sources that stopped on their own, so they start again.
func (s *Supervisor) reconcile(ctx context.Context, sources map[string]*running, full bool) {
	for id, r := range sources {
		if !full {
			break
		}
		select {
		case <-r.done:
			delete(sources, id)
		default:
		}
	}
	conns, err := s.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.Log.WarnContext(ctx, "list provider connections failed; sources keep running", "error", err)
		}
		return
	}
	active := make(map[string]Connection, len(conns))
	for _, c := range conns {
		active[c.ID] = c
	}
	for id, r := range sources {
		if _, ok := active[id]; !ok {
			r.cancel()
			<-r.done
			delete(sources, id)
			s.Log.InfoContext(ctx, "event source stopped: connection disconnected", "connection_id", id)
		}
	}
	for _, c := range conns {
		if _, ok := sources[c.ID]; ok {
			continue
		}
		src, err := s.NewSource(ctx, c)
		if err != nil {
			s.Log.ErrorContext(ctx, "event source not started", "connection_id", c.ID, "provider", c.Provider, "error", err)
			continue
		}
		sctx, cancel := context.WithCancel(ctx)
		r := &running{cancel: cancel, done: make(chan struct{})}
		sources[c.ID] = r
		s.Log.InfoContext(ctx, "event source started", "connection_id", c.ID, "provider", src.Name())
		go func() {
			defer close(r.done)
			defer cancel()
			if err := src.Run(sctx, s.Emit); err != nil {
				s.Log.ErrorContext(sctx, "event source stopped; it starts again at the next check", "connection_id", c.ID, "provider", src.Name(), "error", err)
			}
		}()
	}
}

// New returns the Supervisor of the worker role: it reads the active
// connections from pool every Interval, reads Amazon SES connections from
// their SQS queues, and stores events with an ingest.Ingester counting in
// metrics. Connections of a provider with nothing to read, such as an
// SMTP relay, are left out.
func New(pool *pgxpool.Pool, log *slog.Logger, metrics *ingest.Metrics) *Supervisor {
	q := store.New(pool)
	return &Supervisor{
		List: func(ctx context.Context) ([]Connection, error) {
			rows, err := q.ListActiveProviderConnections(ctx)
			if err != nil {
				return nil, err
			}
			conns := make([]Connection, 0, len(rows))
			for _, r := range rows {
				if r.Provider != ses.Name {
					continue
				}
				c := Connection{ID: r.ID.String(), Provider: r.Provider, Region: value(r.Region), QueueURL: value(r.QueueUrl), ExternalID: value(r.ExternalID)}
				if r.RoleArn != nil {
					c.RoleARN = *r.RoleArn
				}
				conns = append(conns, c)
			}
			return conns, nil
		},
		NewSource: func(ctx context.Context, c Connection) (delivery.EventSource, error) {
			switch c.Provider {
			case ses.Name:
				queue, err := ses.NewSQSQueue(ctx, ses.Access{Region: c.Region, QueueURL: c.QueueURL, RoleARN: c.RoleARN, ExternalID: c.ExternalID})
				if err != nil {
					return nil, err
				}
				parseErrors := metrics.ParseErrors.WithLabelValues(ses.Name)
				return ses.NewSource(queue, c.ID, log, parseErrors.Inc), nil
			}
			return nil, fmt.Errorf("worker: provider %q has no event source", c.Provider)
		},
		Emit:     ingest.New(pool, metrics).Store,
		Log:      log,
		Interval: Interval,
		Poll:     Poll,
	}
}

func value(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
