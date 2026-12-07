package mta_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/afluem/carrier"

	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/port"
)

type fakePort struct {
	mu    sync.Mutex
	items []port.Item
}

func (f *fakePort) Claim(context.Context, int) ([]port.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	items := f.items
	f.items = nil
	return items, nil
}

func (f *fakePort) Record(_ context.Context, attempts []port.Attempt) []error {
	return make([]error, len(attempts))
}

func (f *fakePort) Policy(context.Context, string) (*carrier.TLSPolicy, error) { return nil, nil }

func TestRouteIsTheSourceOfTheClaim(t *testing.T) {
	src := carrier.Source{Addr: netip.MustParseAddr("203.0.113.10"), HELO: "o1.mail.example.com"}
	q := mta.NewQueue(&fakePort{items: []port.Item{{Item: carrier.Item{ID: "a", Claim: "1"}, Source: src}}})
	items, err := q.Claim(t.Context(), 10)
	if err != nil || len(items) != 1 {
		t.Fatalf("Claim = %v, %v", items, err)
	}
	if got, err := q.Route(t.Context(), items[0]); err != nil || got != src {
		t.Fatalf("Route = %+v, %v", got, err)
	}
	var held *port.HeldError
	if _, err := q.Route(t.Context(), carrier.Item{ID: "b", Claim: "1"}); !errors.As(err, &held) {
		t.Fatalf("Route of an unclaimed item = %v, want a held error", err)
	}
	if err := q.Record(t.Context(), items[0], carrier.Outcome{Status: carrier.StatusDelivered}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Route(t.Context(), items[0]); !errors.As(err, &held) {
		t.Fatalf("Route after Record = %v, want the source dropped", err)
	}
}

type heart struct {
	mu     sync.Mutex
	seen   int
	left   bool
	refuse bool
}

func (h *heart) See(context.Context, port.Node) (int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seen++
	if h.refuse {
		return 0, port.ErrRefused
	}
	return 0, nil
}

func (h *heart) Leave(context.Context, port.Node) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.left = true
	return nil
}

func TestBeatLeavesWhenStoppedAndEndsWhenRefused(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &heart{}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := mta.Beat(ctx, h, port.Node{ID: "node-1"}, 10*time.Millisecond, log); err != nil {
		t.Fatal(err)
	}
	if h.seen == 0 || !h.left {
		t.Fatalf("seen %d, left %v", h.seen, h.left)
	}
	refused := &heart{refuse: true}
	if err := mta.Beat(t.Context(), refused, port.Node{ID: "node-1"}, time.Millisecond, log); !errors.Is(err, port.ErrRefused) {
		t.Fatalf("Beat = %v, want port.ErrRefused", err)
	}
}
