package batch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type sink struct {
	mu      sync.Mutex
	fail    int
	written []int
}

func (s *sink) write(_ context.Context, items []int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail > 0 {
		s.fail--
		return errors.New("database down")
	}
	s.written = append(s.written, items...)
	return nil
}

func (s *sink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.written)
}

func writer(s *sink, policy Policy) *Writer[int] {
	w := New[int](4)
	w.Write, w.Policy, w.Batch, w.Interval, w.Backoff = s.write, policy, 2, 10*time.Millisecond, 20*time.Millisecond
	w.Dropped = prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropped"}, []string{"reason"})
	w.Queued = prometheus.NewGauge(prometheus.GaugeOpts{Name: "queued"})
	return w
}

func run(t *testing.T, w *Writer[int], until func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- w.Run(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); !until() && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAFullBufferDropsTheNewItem(t *testing.T) {
	s := &sink{}
	w := writer(s, Drop)
	for i := range 5 {
		if kept := w.Add(i); kept != (i < 4) {
			t.Fatalf("item %d kept %v", i, kept)
		}
	}
	if err := w.Flush(t.Context()); err != nil || s.count() != 4 {
		t.Fatalf("flushed %d, %v", s.count(), err)
	}
	if n := testutil.ToFloat64(w.Dropped.WithLabelValues("buffer_full")); n != 1 {
		t.Errorf("buffer_full %v, want 1", n)
	}
	if n := testutil.ToFloat64(w.Queued); n != 0 {
		t.Errorf("queued %v after the flush", n)
	}
}

func TestDropLosesAFailedBatch(t *testing.T) {
	s := &sink{fail: 1}
	w := writer(s, Drop)
	for i := range 4 {
		w.Add(i)
	}
	run(t, w, func() bool { return s.count() == 2 })
	if s.count() != 2 {
		t.Fatalf("written %d, want the second batch only", s.count())
	}
	if n := testutil.ToFloat64(w.Dropped.WithLabelValues("write_failed")); n != 2 {
		t.Errorf("write_failed %v, want 2", n)
	}
}

func TestRetryWritesAFailedBatchAgain(t *testing.T) {
	s := &sink{fail: 1}
	w := writer(s, Retry)
	for i := range 4 {
		w.Add(i)
	}
	run(t, w, func() bool { return s.count() == 4 })
	if s.count() != 4 {
		t.Fatalf("written %d of 4 after a failed write", s.count())
	}
	if n := testutil.ToFloat64(w.Queued); n != 0 {
		t.Errorf("queued %v", n)
	}
}

func TestRetryCountsWhatShutdownLeaves(t *testing.T) {
	s := &sink{fail: 100}
	w := writer(s, Retry)
	w.Add(1)
	run(t, w, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.fail < 100
	})
	if n := testutil.ToFloat64(w.Dropped.WithLabelValues("shutdown")); n != 1 {
		t.Errorf("shutdown %v, want 1", n)
	}
}
