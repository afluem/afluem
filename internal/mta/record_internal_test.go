package mta

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"

	"github.com/afluem/carrier"

	"github.com/afluem/afluem/internal/port"
)

type batchPort struct {
	mu      sync.Mutex
	items   []port.Item
	calls   [][]port.Attempt
	refuse  string
	block   chan struct{}
	started chan struct{}
}

func (f *batchPort) Claim(context.Context, int) ([]port.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	items := f.items
	f.items = nil
	return items, nil
}

func (f *batchPort) Record(_ context.Context, attempts []port.Attempt) []error {
	if f.block != nil {
		f.started <- struct{}{}
		<-f.block
		f.block = nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, attempts)
	errs := make([]error, len(attempts))
	for i, a := range attempts {
		if a.Item.ID == f.refuse {
			errs[i] = errors.New("refused")
		}
	}
	return errs
}

func (f *batchPort) Policy(context.Context, string) (*carrier.TLSPolicy, error) { return nil, nil }

func TestRecordsThatEndTogetherShareOneCall(t *testing.T) {
	p := &batchPort{block: make(chan struct{}), started: make(chan struct{}), refuse: "c"}
	q := NewQueue(p)
	errs := make(chan error, 3)
	go func() { errs <- q.Record(t.Context(), carrier.Item{ID: "a"}, carrier.Outcome{}) }()
	<-p.started
	var wg sync.WaitGroup
	for _, id := range []string{"b", "c"} {
		wg.Go(func() { errs <- q.Record(t.Context(), carrier.Item{ID: id}, carrier.Outcome{}) })
	}
	for {
		q.rec.Lock()
		n := len(q.pending)
		q.rec.Unlock()
		if n == 2 {
			break
		}
		runtime.Gosched()
	}
	close(p.block)
	wg.Wait()
	failed := 0
	for range 3 {
		if <-errs != nil {
			failed++
		}
	}
	if failed != 1 {
		t.Fatalf("%d records failed, want only the refused one", failed)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.calls) != 2 || len(p.calls[0]) != 1 || len(p.calls[1]) != 2 {
		t.Fatalf("calls %v, want a, then b and c together", p.calls)
	}
}
