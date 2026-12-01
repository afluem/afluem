package worker

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/afluem/afluem/internal/delivery"
)

type fakeSource struct {
	id string
	h  *harness
}

func (f *fakeSource) Name() string { return "fake" }

func (f *fakeSource) Run(ctx context.Context, _ func(context.Context, delivery.Event) error) error {
	f.h.mu.Lock()
	f.h.live[f.id]++
	fail := f.h.failRun[f.id]
	f.h.mu.Unlock()
	defer func() {
		f.h.mu.Lock()
		f.h.live[f.id]--
		f.h.mu.Unlock()
	}()
	if fail {
		return errors.New("queue does not exist")
	}
	<-ctx.Done()
	return nil
}

type harness struct {
	mu        sync.Mutex
	conns     []Connection
	listErr   error
	failNew   map[string]bool
	failRun   map[string]bool
	starts    map[string]int
	live      map[string]int
	listCalls int
}

func newHarness(ids ...string) *harness {
	h := &harness{failNew: map[string]bool{}, failRun: map[string]bool{}, starts: map[string]int{}, live: map[string]int{}}
	h.set(ids...)
	return h
}

func (h *harness) set(ids ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.conns = nil
	for _, id := range ids {
		h.conns = append(h.conns, Connection{ID: id, Provider: "fake"})
	}
}

func (h *harness) supervisor() *Supervisor {
	return &Supervisor{
		List: func(context.Context) ([]Connection, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.listCalls++
			return slices.Clone(h.conns), h.listErr
		},
		NewSource: func(_ context.Context, c Connection) (delivery.EventSource, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.failNew[c.ID] {
				return nil, errors.New("no credentials")
			}
			h.starts[c.ID]++
			return &fakeSource{id: c.ID, h: h}, nil
		},
		Emit:     func(context.Context, delivery.Event) error { return nil },
		Log:      slog.New(slog.DiscardHandler),
		Interval: time.Minute,
	}
}

func (h *harness) running() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var ids []string
	for id, n := range h.live {
		if n > 1 {
			ids = append(ids, id+"(twice)")
		} else if n == 1 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (h *harness) startCounts() map[string]int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return maps.Clone(h.starts)
}

func TestSupervisor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		h := newHarness("a", "b")
		done := make(chan error)
		go func() { done <- h.supervisor().Run(ctx) }()

		synctest.Wait()
		if got := h.running(); !slices.Equal(got, []string{"a", "b"}) {
			t.Fatalf("at start: %v", got)
		}

		h.set("b", "c")
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := h.running(); !slices.Equal(got, []string{"b", "c"}) {
			t.Fatalf("after a disconnect and a connect: %v", got)
		}

		h.mu.Lock()
		h.listErr = errors.New("database unavailable")
		h.mu.Unlock()
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := h.running(); !slices.Equal(got, []string{"b", "c"}) {
			t.Fatalf("a failed list stopped sources: %v", got)
		}
		h.mu.Lock()
		h.listErr = nil
		h.mu.Unlock()

		if got := h.startCounts(); got["a"] != 1 || got["b"] != 1 || got["c"] != 1 {
			t.Fatalf("starts %v; a running source must not start twice", got)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := h.running(); len(got) != 0 {
			t.Fatalf("still running after Run returned: %v", got)
		}
	})
}

func TestSupervisorRestartsStoppedSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		h := newHarness("a", "broken", "nocreds")
		h.failRun["broken"] = true
		h.failNew["nocreds"] = true
		done := make(chan error)
		go func() { done <- h.supervisor().Run(ctx) }()

		synctest.Wait()
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		if got := h.startCounts(); got["a"] != 1 || got["broken"] != 4 {
			t.Errorf("starts %v; want a once and broken at each of 4 checks", got)
		}

		h.mu.Lock()
		h.failNew["nocreds"] = false
		h.mu.Unlock()
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := h.running(); !slices.Contains(got, "nocreds") {
			t.Errorf("a source that failed to build did not start later: %v", got)
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func TestSupervisorPollStopsDisconnectedWithinSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		h := newHarness("a", "broken")
		h.failRun["broken"] = true
		s := h.supervisor()
		s.Poll = 5 * time.Second
		done := make(chan error)
		go func() { done <- s.Run(ctx) }()

		synctest.Wait()
		h.set("broken", "b")
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if got := h.running(); !slices.Equal(got, []string{"b"}) {
			t.Fatalf("5 seconds after a disconnect and a connect: %v", got)
		}
		if got := h.startCounts(); got["broken"] != 1 {
			t.Errorf("broken started %d times before the next interval, want 1", got["broken"])
		}

		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}
