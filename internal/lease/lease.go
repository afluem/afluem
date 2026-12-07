// Package lease lets one process at a time run a piece of work across
// every replica, through a row of the leases table: a holder takes the
// lease while it is free or expired, renews it while it works and frees
// it when done. Each step is one statement on any pooled connection, so
// it works behind PgBouncer in transaction mode, and a process that
// stops without freeing its lease loses it when the lease expires.
package lease

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Process is the holder id of this process: a new one at each start.
var Process = uuid.NewString()

// ErrLost ends the context of the work of Hold when another holder took
// the lease, or when no renewal succeeded for a whole TTL.
var ErrLost = errors.New("lease: lost")

// Lease is one named lease.
type Lease struct {
	Pool *pgxpool.Pool
	Name string
	// Holder names the process that holds the lease; empty is Process.
	Holder string
	// TTL is how long the lease lasts after it is taken or renewed.
	TTL time.Duration
}

func (l Lease) holder() string {
	if l.Holder == "" {
		return Process
	}
	return l.Holder
}

// Take takes or renews the lease and reports whether this holder has it
// now: false while another holder's lease has not expired.
func (l Lease) Take(ctx context.Context) (bool, error) {
	_, err := store.New(l.Pool).TakeLease(ctx, store.TakeLeaseParams{Name: l.Name, Holder: l.holder(), TtlSeconds: l.TTL.Seconds()})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lease %s: %w", l.Name, err)
	}
	return true, nil
}

// Release frees the lease if this holder has it.
func (l Lease) Release(ctx context.Context) error {
	if err := store.New(l.Pool).ReleaseLease(ctx, store.ReleaseLeaseParams{Name: l.Name, Holder: l.holder()}); err != nil {
		return fmt.Errorf("lease %s: release: %w", l.Name, err)
	}
	return nil
}

// Hold runs work while this holder has the lease and reports whether it
// ran: it returns false at once while another holder has it. It renews
// the lease every TTL/3 while work runs, ends the context of work with
// ErrLost as its cause when the lease is lost, and frees the lease when
// work returns.
func (l Lease) Hold(ctx context.Context, work func(ctx context.Context) error) (bool, error) {
	ok, err := l.Take(ctx)
	if err != nil || !ok {
		return false, err
	}
	wctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stopped := make(chan struct{})
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		l.renew(wctx, cancel, stopped)
	}()
	err = work(wctx)
	close(stopped)
	<-renewed
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer rcancel()
	if rerr := l.Release(rctx); rerr != nil && err == nil {
		err = rerr
	}
	return true, err
}

func (l Lease) renew(ctx context.Context, lose context.CancelCauseFunc, stopped <-chan struct{}) {
	t := time.NewTicker(max(l.TTL/3, time.Millisecond))
	defer t.Stop()
	last := time.Now()
	for {
		select {
		case <-stopped:
			return
		case <-ctx.Done():
			return
		case <-t.C:
		}
		ok, err := l.Take(ctx)
		switch {
		case err == nil && ok:
			last = time.Now()
		case err == nil, time.Since(last) >= l.TTL:
			lose(ErrLost)
			return
		}
	}
}
