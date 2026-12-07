// Package jobs runs the background loops of the jobs role. A Loop runs
// one pass at a time across every replica: each pass holds the lease
// named after the loop (package lease) and skips while another process
// holds it, so any number of jobs replicas run each pass once.
package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/lease"
)

// LeaseTTL is how long the lease of a pass lasts without a renewal: a
// replica that stops in the middle of a pass holds it back that long.
const LeaseTTL = time.Minute

// Loop is a background job that runs Once every Interval.
type Loop struct {
	// Name identifies the job in logs and names its lease, such as
	// ips.provisioner.
	Name     string
	Interval time.Duration
	Once     func(ctx context.Context) error
}

// Runner runs loops against one database.
type Runner struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// Holder names this replica in the leases; empty is lease.Process.
	Holder string
}

// Run runs l until ctx is done: a pass at once, then one every
// l.Interval. A failed pass is logged, and the next one runs on time.
func (r Runner) Run(ctx context.Context, l Loop) error {
	log := r.Log
	if log != nil {
		log = log.With("job", l.Name)
	}
	return Every(ctx, l.Interval, log, "job failed", func(ctx context.Context) error {
		_, err := r.Pass(ctx, l)
		return err
	})
}

// Every calls pass at once and then every interval until ctx ends; a
// pass that fails while ctx is live is logged as msg with its error,
// when log is set, and the next pass runs on time.
func Every(ctx context.Context, interval time.Duration, log *slog.Logger, msg string, pass func(context.Context) error) error {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := pass(ctx); err != nil && ctx.Err() == nil && log != nil {
			log.WarnContext(ctx, msg, "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Pass runs l.Once when no other process runs a pass of l, and reports
// whether it ran.
func (r Runner) Pass(ctx context.Context, l Loop) (bool, error) {
	return lease.Lease{Pool: r.Pool, Name: "jobs." + l.Name, Holder: r.Holder, TTL: LeaseTTL}.Hold(ctx, l.Once)
}
