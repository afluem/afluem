// Package batch writes items off the path of a request: Add queues an
// item in a bounded buffer and never waits, and Run writes the buffer in
// batches. A full buffer drops the new item and counts it, so a slow
// database never slows an answer; Policy says what a failed write does.
package batch

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Policy is what a failed write does with its batch.
type Policy int

const (
	// Drop loses the batch and counts it as write_failed.
	Drop Policy = iota
	// Retry keeps the batch and writes it again after a backoff that
	// doubles from one second to Backoff; new items wait in the buffer
	// meanwhile. A batch still unwritten when Run ends is counted as
	// shutdown.
	Retry
)

// Writer buffers items of type T and writes them in batches.
type Writer[T any] struct {
	// Write stores a batch; an error stores none of it.
	Write func(ctx context.Context, items []T) error
	// Name names the items in the log.
	Name     string
	Log      *slog.Logger
	Batch    int
	Interval time.Duration
	Policy   Policy
	// Backoff is the longest wait between two writes of a failed batch
	// under Retry.
	Backoff time.Duration
	// Dropped counts the items never written, by reason (buffer_full,
	// write_failed, shutdown); nil counts nothing.
	Dropped *prometheus.CounterVec
	// Failed counts the failed writes; nil counts nothing.
	Failed prometheus.Counter
	// Queued is the number of items held; nil reports nothing.
	Queued prometheus.Gauge

	items chan T
	full  atomic.Int64
}

// New returns a writer that holds up to size items, writes 500 at a time
// or every second, and drops a batch whose write fails.
func New[T any](size int) *Writer[T] {
	return &Writer[T]{Batch: 500, Interval: time.Second, Backoff: 30 * time.Second, items: make(chan T, size)}
}

// Add queues item for the next batch and reports false when the buffer
// is full and item was dropped.
func (w *Writer[T]) Add(item T) bool {
	select {
	case w.items <- item:
		if w.Queued != nil {
			w.Queued.Inc()
		}
		return true
	default:
		w.full.Add(1)
		if w.Dropped != nil {
			w.Dropped.WithLabelValues("buffer_full").Inc()
		}
		return false
	}
}

// Run writes the buffer every Interval, or as soon as a batch fills,
// until ctx ends; then it writes what is left, for up to 5 seconds.
func (w *Writer[T]) Run(ctx context.Context) error {
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	batch := make([]T, 0, w.Batch)
	wait := time.Duration(0)
	var retryAt time.Time
	flush := func(ctx context.Context) {
		if len(batch) == 0 || time.Now().Before(retryAt) {
			return
		}
		err := w.write(ctx, batch)
		if err == nil {
			batch, wait, retryAt = batch[:0], 0, time.Time{}
			return
		}
		if w.Policy == Drop {
			w.lose(ctx, "write_failed", len(batch), err)
			batch = batch[:0]
			return
		}
		wait = min(max(2*wait, time.Second), w.Backoff)
		retryAt = time.Now().Add(wait)
		if ctx.Err() == nil && w.Log != nil {
			w.Log.WarnContext(ctx, w.Name+" not written; retrying", "items", len(batch), "retry_in", wait, "error", err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			batch = w.drain(batch)
			retryAt = time.Time{}
			flush(sctx)
			if len(batch) > 0 {
				w.lose(sctx, "shutdown", len(batch), nil)
			}
			return nil
		case item := <-w.items:
			batch = append(batch, item)
			if len(batch) >= w.Batch {
				flush(ctx)
			}
			for len(batch) >= w.Batch && ctx.Err() == nil {
				select {
				case <-ctx.Done():
				case <-time.After(time.Until(retryAt)):
					flush(ctx)
				}
			}
		case <-t.C:
			flush(ctx)
		}
	}
}

// Flush writes the buffer now, in one batch, and loses it when the write
// fails; tests read what was written after it.
func (w *Writer[T]) Flush(ctx context.Context) error {
	batch := w.drain(nil)
	if len(batch) == 0 {
		return nil
	}
	if err := w.write(ctx, batch); err != nil {
		w.lose(ctx, "write_failed", len(batch), err)
		return err
	}
	return nil
}

func (w *Writer[T]) drain(batch []T) []T {
	for {
		select {
		case item := <-w.items:
			batch = append(batch, item)
		default:
			return batch
		}
	}
}

func (w *Writer[T]) write(ctx context.Context, batch []T) error {
	if n := w.full.Swap(0); n > 0 && w.Log != nil {
		w.Log.WarnContext(ctx, w.Name+" buffer full, items dropped", "dropped", n)
	}
	if err := w.Write(ctx, batch); err != nil {
		if w.Failed != nil {
			w.Failed.Inc()
		}
		return err
	}
	if w.Queued != nil {
		w.Queued.Sub(float64(len(batch)))
	}
	return nil
}

func (w *Writer[T]) lose(ctx context.Context, reason string, n int, err error) {
	if w.Dropped != nil {
		w.Dropped.WithLabelValues(reason).Add(float64(n))
	}
	if w.Queued != nil {
		w.Queued.Sub(float64(n))
	}
	if w.Log == nil {
		return
	}
	if err != nil {
		w.Log.WarnContext(ctx, w.Name+" not written, dropped", "items", n, "reason", reason, "error", err)
		return
	}
	w.Log.ErrorContext(ctx, w.Name+" lost", "items", n, "reason", reason)
}
