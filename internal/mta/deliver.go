// Package mta is the delivery engine of a delivery node: it delivers
// what the node claims through port.Delivery to each recipient domain's
// MX with a carrier.Engine, from the source address each item carries,
// and hands the outcomes back in batches. It holds no database access of
// its own: the queue, the addresses and the policies are behind the port.
package mta

import (
	"context"
	"crypto/x509"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/afluem/carrier"

	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/port"
)

// Deliverer delivers the queue to each recipient domain's MX through a
// carrier.Engine: sessions stay open between messages, and each path, a
// sending address and a mailbox provider, adapts its connections and
// pauses on the provider's signals.
type Deliverer struct {
	// Port is where the node claims and records.
	Port     port.Delivery
	Resolver carrier.Resolver
	// Hostname is the EHLO name of an address that has none of its own.
	Hostname string
	// MXPort is the port of every MX: 25, other than in tests.
	MXPort int
	Log    *slog.Logger
	// Interval is how often Run looks for due items.
	Interval time.Duration
	// Settings hold the batch, how many items one pass claims and
	// delivers at once, and the sessions per path.
	Settings port.Settings
	// Destination allows an MX address the engine may connect to; nil is
	// carrier.PublicOnly, which refuses loopback, private, link-local and
	// other non-public addresses. Tests on 127.0.0.1 set
	// carriertest.AnyDestination.
	Destination func(netip.Addr) bool
	// RootCAs verifies an MX certificate under an enforced MTA-STS policy;
	// nil uses the system's roots.
	RootCAs *x509.CertPool
	Now     func() time.Time

	once   sync.Once
	engine *carrier.Engine
}

// Engine is the carrier.Engine of the Deliverer, built from the fields
// on first use; the engine's sessions and path state live as long as the
// Deliverer.
func (d *Deliverer) Engine() *carrier.Engine {
	d.once.Do(func() {
		q := NewQueue(d.Port)
		d.engine = &carrier.Engine{
			Queue: q, Resolver: d.Resolver,
			Dialer: carrier.Dialer{HELO: d.Hostname, Port: d.MXPort, RootCAs: d.RootCAs},
			Route:  q.Route, Connections: d.connections, Destination: d.Destination,
			Batch: d.Settings.Batch, Interval: d.Interval, Now: d.Now, Log: d.Log,
			TLSPolicy:     d.Port.Policy,
			OnRecordError: func(carrier.Item, carrier.Outcome, error) { metrics.QueueRecordErrors.Inc() },
		}
	})
	return d.engine
}

// Run delivers until ctx is done.
func (d *Deliverer) Run(ctx context.Context) error {
	return d.Engine().Run(ctx)
}

func (d *Deliverer) connections(_ netip.Addr, provider string) int {
	if slices.ContainsFunc(carrier.DefaultProviders, func(p carrier.Provider) bool { return p.Name == provider }) {
		return d.Settings.PerMailbox
	}
	return d.Settings.PerDomain
}

// Queue is the carrier.Queue of a node over a port.Delivery. Claim keeps
// the source address of each item for Route; Record hands the outcomes
// that arrive while a batch is being stored to the port as the next
// batch, so the outcomes of concurrent deliveries share one call and
// its writes once per batch.
type Queue struct {
	port port.Delivery

	mu      sync.Mutex
	sources map[string]carrier.Source

	rec     sync.Mutex
	pending []recordCall
	busy    bool
}

type recordCall struct {
	attempt port.Attempt
	done    chan error
}

// NewQueue returns the carrier.Queue over p.
func NewQueue(p port.Delivery) *Queue {
	return &Queue{port: p, sources: map[string]carrier.Source{}}
}

func sourceKey(item carrier.Item) string { return item.ID + "/" + item.Claim }

// Claim takes up to max items from the port.
func (q *Queue) Claim(ctx context.Context, max int) ([]carrier.Item, error) {
	items, err := q.port.Claim(ctx, max)
	if err != nil {
		return nil, err
	}
	out := make([]carrier.Item, len(items))
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, it := range items {
		q.sources[sourceKey(it.Item)] = it.Source
		out[i] = it.Item
	}
	return out, nil
}

// Route is the source address the port gave the item at its claim.
func (q *Queue) Route(_ context.Context, item carrier.Item) (carrier.Source, error) {
	q.mu.Lock()
	src, ok := q.sources[sourceKey(item)]
	q.mu.Unlock()
	if !ok {
		return carrier.Source{}, port.Held("no source address was claimed for %s", item.ID)
	}
	return src, nil
}

// Record stores out through the port, in one call with the outcomes of
// the other deliveries that end meanwhile, and returns the port's error
// for out.
func (q *Queue) Record(ctx context.Context, item carrier.Item, out carrier.Outcome) error {
	c := recordCall{attempt: port.Attempt{Item: item, Outcome: out}, done: make(chan error, 1)}
	q.rec.Lock()
	q.pending = append(q.pending, c)
	if q.busy {
		q.rec.Unlock()
		err := <-c.done
		q.forget(item, err)
		return err
	}
	q.busy = true
	for len(q.pending) > 0 {
		batch := q.pending
		q.pending = nil
		q.rec.Unlock()
		q.store(context.WithoutCancel(ctx), batch)
		q.rec.Lock()
	}
	q.busy = false
	q.rec.Unlock()
	err := <-c.done
	q.forget(item, err)
	return err
}

func (q *Queue) store(ctx context.Context, batch []recordCall) {
	attempts := make([]port.Attempt, len(batch))
	for i, c := range batch {
		attempts[i] = c.attempt
	}
	errs := q.port.Record(ctx, attempts)
	for i, c := range batch {
		var err error
		if i < len(errs) {
			err = errs[i]
		}
		c.done <- err
	}
}

// forget drops the source of an item whose outcome is stored.
func (q *Queue) forget(item carrier.Item, err error) {
	if err != nil {
		return
	}
	q.mu.Lock()
	delete(q.sources, sourceKey(item))
	q.mu.Unlock()
}

// Beat records the node through h every interval until ctx ends; the
// caller records it once first, so a refused start stops the process
// before it claims. A beat the port refuses (port.ErrRefused), such as
// for an id or an interface another live process holds, ends Beat with
// that error, which stops this node.
// When ctx ends, Beat marks the node stopped, so a process that replaces
// it starts at once.
func Beat(ctx context.Context, h port.Heartbeat, n port.Node, every time.Duration, log *slog.Logger) error {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := h.Leave(lctx, n); err != nil {
				log.WarnContext(lctx, "delivery node stop", "node", n.ID, "error", err)
			}
			return nil
		case <-t.C:
		}
		moved, err := h.See(ctx, n)
		switch {
		case errors.Is(err, port.ErrRefused):
			return err
		case err != nil && ctx.Err() == nil:
			log.WarnContext(ctx, "delivery node heartbeat", "node", n.ID, "error", err)
		case moved > 0:
			log.InfoContext(ctx, "delivery node owns more sending addresses", "node", n.ID, "interface", n.Interface, "addresses", moved)
		}
	}
}
