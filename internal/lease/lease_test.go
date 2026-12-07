package lease_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/lease"
)

func TestAnExpiredLeaseGoesToTheNextHolder(t *testing.T) {
	pool := connectiontest.Database(t)
	a := lease.Lease{Pool: pool, Name: "test", Holder: "a", TTL: time.Hour}
	b := lease.Lease{Pool: pool, Name: "test", Holder: "b", TTL: time.Hour}
	if ok, err := a.Take(t.Context()); !ok || err != nil {
		t.Fatalf("a free lease: %v %v", ok, err)
	}
	if ok, err := b.Take(t.Context()); ok || err != nil {
		t.Fatalf("a held lease went to another holder: %v %v", ok, err)
	}
	if ok, err := a.Take(t.Context()); !ok || err != nil {
		t.Fatalf("the holder could not renew: %v %v", ok, err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE leases SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.Take(t.Context()); !ok || err != nil {
		t.Fatalf("an expired lease stayed with its holder: %v %v", ok, err)
	}
	if err := a.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.Take(t.Context()); ok {
		t.Fatal("the old holder's release freed the new holder's lease")
	}
}

func TestHoldEndsTheWorkWhenTheLeaseIsTaken(t *testing.T) {
	pool := connectiontest.Database(t)
	a := lease.Lease{Pool: pool, Name: "test", Holder: "a", TTL: 300 * time.Millisecond}
	ran, err := a.Hold(t.Context(), func(ctx context.Context) error {
		if _, err := pool.Exec(ctx, `UPDATE leases SET holder = 'b', expires_at = now() + interval '1 hour'`); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(10 * time.Second):
			return errors.New("the work kept running after its lease was taken")
		}
	})
	if !ran || !errors.Is(err, lease.ErrLost) {
		t.Fatalf("Hold = %v %v, want ErrLost", ran, err)
	}
	var holder string
	if err := pool.QueryRow(t.Context(), `SELECT holder FROM leases WHERE name = 'test'`).Scan(&holder); err != nil || holder != "b" {
		t.Fatalf("the lease after Hold: %q %v", holder, err)
	}
}
