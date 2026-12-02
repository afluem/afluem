// Package listeners records that an SMTP listener listens, for
// GET /v1/settings/instance.
package listeners

import (
	"context"
	"log/slog"
	"net"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Stale is how long after its last heartbeat a listener counts as
// stopped.
const Stale = 90 * time.Second

// Listener is what the instance reports about one listener.
type Listener struct {
	// Name is smtp, submission or submissions.
	Name string
	// TLS is starttls_optional, starttls_required or implicit.
	TLS string
	// Auth is none or required.
	Auth            string
	MaxMessageBytes int64
}

// Beat records x as listening on l now and then every interval, until ctx
// ends.
func Beat(ctx context.Context, pool *pgxpool.Pool, l net.Listener, x Listener, every time.Duration, now func() time.Time, log *slog.Logger) {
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

func see(ctx context.Context, pool *pgxpool.Pool, l net.Listener, x Listener, now func() time.Time, log *slog.Logger) {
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
