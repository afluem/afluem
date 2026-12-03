package database

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// MaxClockSkew is how far the database's clock may be from a process's.
// The code passes its own time to queries while column defaults use the
// database's now(), so leases, windows and statistics drift by the skew.
const MaxClockSkew = 2 * time.Second

// ClockSkew returns how far the database's clock is ahead of this
// process's (negative when behind), measured against the middle of the
// round trip.
func ClockSkew(ctx context.Context, pool *pgxpool.Pool) (time.Duration, error) {
	before := time.Now()
	var db time.Time
	if err := pool.QueryRow(ctx, `SELECT now()`).Scan(&db); err != nil {
		return 0, fmt.Errorf("database clock: %w", err)
	}
	return skewOf(db, before, time.Now()), nil
}

func skewOf(db, before, after time.Time) time.Duration {
	return db.Sub(before.Add(after.Sub(before) / 2))
}

// ClockWatch measures ClockSkew every Interval, exports the last value as
// afluem_database_clock_skew_seconds, and logs a warning when it passes
// MaxClockSkew and again when it is back within it.
type ClockWatch struct {
	Pool     *pgxpool.Pool
	Log      *slog.Logger
	Interval time.Duration
	skew     func(context.Context) (time.Duration, error)
	gauge    prometheus.Gauge
	off      bool
}

// NewClockWatch registers the gauge with reg.
func NewClockWatch(reg prometheus.Registerer, pool *pgxpool.Pool, log *slog.Logger, interval time.Duration) (*ClockWatch, error) {
	g := prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: "afluem", Name: "database_clock_skew_seconds",
		Help: "How far the database clock is ahead of this process's, in seconds; negative when behind.",
	})
	if err := reg.Register(g); err != nil {
		return nil, err
	}
	w := &ClockWatch{Pool: pool, Log: log, Interval: interval, gauge: g}
	w.skew = func(ctx context.Context) (time.Duration, error) { return ClockSkew(ctx, w.Pool) }
	return w, nil
}

// Run measures at once, then every Interval, until ctx ends.
func (w *ClockWatch) Run(ctx context.Context) error {
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	for {
		w.measure(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (w *ClockWatch) measure(ctx context.Context) {
	skew, err := w.skew(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.Log.WarnContext(ctx, "database clock", "error", err)
		}
		return
	}
	w.gauge.Set(skew.Seconds())
	off := skew.Abs() > MaxClockSkew
	switch {
	case off && !w.off:
		w.Log.WarnContext(ctx, "database clock skew", "skew", skew.Round(time.Millisecond).String(), "max", MaxClockSkew.String(),
			"effect", "leases, rate windows and statistics drift by the skew; sync both clocks with NTP")
	case !off && w.off:
		w.Log.InfoContext(ctx, "database clock back in sync", "skew", skew.Round(time.Millisecond).String())
	}
	w.off = off
}
