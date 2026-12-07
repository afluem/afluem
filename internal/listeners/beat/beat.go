// Package beat records that an SMTP listener listens, and lists the
// listeners for GET /v1/settings/instance.
package beat

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/listeners"
	"github.com/afluem/afluem/internal/store"
)

// Beat records x as listening on l now and then every interval, until ctx
// ends.
func Beat(ctx context.Context, pool *pgxpool.Pool, l net.Listener, x listeners.Listener, every time.Duration, now func() time.Time, log *slog.Logger) {
	see(ctx, pool, l, x, now, log)
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				see(ctx, pool, l, x, now, log)
			}
		}
	}()
}

func see(ctx context.Context, pool *pgxpool.Pool, l net.Listener, x listeners.Listener, now func() time.Time, log *slog.Logger) {
	address, port := "0.0.0.0", 0
	if a, ok := l.Addr().(*net.TCPAddr); ok {
		port = a.Port
		if !a.IP.IsUnspecified() {
			address = a.IP.String()
		}
	}
	err := store.New(pool).SeeListener(ctx, store.SeeListenerParams{
		Name: x.Name, Address: address, Port: int32(port), //nolint:gosec // G115: a TCP port fits in int32
		Tls: x.TLS, Auth: x.Auth, MaxMessageBytes: x.MaxMessageBytes,
		SeenAt: pgtype.Timestamptz{Time: now(), Valid: true},
	})
	if err != nil && ctx.Err() == nil {
		log.Warn("listener heartbeat", "listener", x.Name, "error", err)
	}
}

// Seen is a listener as a process last reported it, and whether it
// listens: it stops once no process reported it for listeners.Stale.
type Seen struct {
	store.Listener
	Listening bool
}

// List answers the listeners processes reported, as of now.
func List(ctx context.Context, db store.DBTX, now time.Time) ([]Seen, error) {
	rows, err := store.New(db).ListListeners(ctx)
	if err != nil {
		return nil, fmt.Errorf("beat: listeners: %w", err)
	}
	out := make([]Seen, 0, len(rows))
	for _, r := range rows {
		out = append(out, Seen{Listener: r, Listening: now.Sub(r.SeenAt.Time) <= listeners.Stale})
	}
	return out, nil
}
