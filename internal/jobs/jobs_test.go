package jobs_test

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/jobs"
)

func TestOnePassAtATimeAcrossReplicas(t *testing.T) {
	pool := connectiontest.Database(t)
	a := jobs.Runner{Pool: pool, Log: slog.New(slog.DiscardHandler), Holder: "replica-a"}
	b := jobs.Runner{Pool: pool, Log: slog.New(slog.DiscardHandler), Holder: "replica-b"}

	inside, release := make(chan struct{}), make(chan struct{})
	var runs atomic.Int32
	slow := jobs.Loop{Name: "test.slow", Interval: time.Hour, Once: func(context.Context) error {
		runs.Add(1)
		close(inside)
		<-release
		return nil
	}}
	done := make(chan error)
	go func() {
		_, err := a.Pass(t.Context(), slow)
		done <- err
	}()
	<-inside
	ran, err := b.Pass(t.Context(), jobs.Loop{Name: "test.slow", Interval: time.Hour, Once: func(context.Context) error {
		runs.Add(1)
		return nil
	}})
	if ran || err != nil {
		t.Fatalf("a second replica ran the pass another one holds: %v %v", ran, err)
	}
	ran, err = b.Pass(t.Context(), jobs.Loop{Name: "test.other", Interval: time.Hour, Once: func(context.Context) error { return nil }})
	if !ran || err != nil {
		t.Fatalf("another job waited for test.slow: %v %v", ran, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	failing := errors.New("pass failed")
	ran, err = b.Pass(t.Context(), jobs.Loop{Name: "test.slow", Interval: time.Hour, Once: func(context.Context) error {
		runs.Add(1)
		return failing
	}})
	if !ran || !errors.Is(err, failing) {
		t.Fatalf("after the first replica finished: %v %v", ran, err)
	}
	ran, err = a.Pass(t.Context(), jobs.Loop{Name: "test.slow", Interval: time.Hour, Once: func(context.Context) error { return nil }})
	if !ran || err != nil {
		t.Fatalf("a failed pass kept its lease: %v %v", ran, err)
	}
	if n := runs.Load(); n != 2 {
		t.Fatalf("%d passes of test.slow ran their body, want 2", n)
	}
}

func TestRunRepeatsUntilCanceled(t *testing.T) {
	pool := connectiontest.Database(t)
	r := jobs.Runner{Pool: pool, Log: slog.New(slog.DiscardHandler)}
	ctx, cancel := context.WithCancel(t.Context())
	var runs atomic.Int32
	done := make(chan error)
	go func() {
		done <- r.Run(ctx, jobs.Loop{Name: "test.repeat", Interval: 10 * time.Millisecond, Once: func(context.Context) error {
			if runs.Add(1) == 3 {
				cancel()
			}
			return errors.New("logged, not fatal")
		}})
	}()
	select {
	case err := <-done:
		if err != nil || runs.Load() < 3 {
			t.Fatalf("Run = %v after %d passes", err, runs.Load())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not stop")
	}
}
