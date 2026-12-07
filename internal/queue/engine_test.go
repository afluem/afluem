package queue_test

import (
	"context"
	"crypto/x509"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/afluem/carrier"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/track/links"
)

// deliverer is a delivery node as the delivery role runs it: queue.Node
// behind the port, and the mta engine over it. It is built from its
// fields on the first Once or Run.
type deliverer struct {
	Pool                               *pgxpool.Pool
	Node                               string
	Secrets                            *secrets.Box
	Tracking                           *links.Keys
	Resolver                           carrier.Resolver
	Hostname                           string
	Port                               int
	Log                                *slog.Logger
	Interval                           time.Duration
	Batch, Rate, PerDomain, PerMailbox int
	RetryBase, RetryMax, GiveUpAfter   time.Duration
	Lease                              time.Duration
	Warmup                             ips.Warmup
	TLSReports                         bool
	Policies                           interface {
		Lookup(ctx context.Context, domain string) (*mtasts.Policy, error)
	}
	Destination func(netip.Addr) bool
	RootCAs     *x509.CertPool
	Jitter      func() float64
	Now         func() time.Time

	once sync.Once
	d    *mta.Deliverer
}

func (d *deliverer) settings() port.Settings {
	return port.Settings{Batch: d.Batch, Rate: d.Rate, PerDomain: d.PerDomain, PerMailbox: d.PerMailbox}
}

func (d *deliverer) setup() {
	d.once.Do(func() {
		node := &queue.Node{
			Pool: d.Pool, Log: d.Log, ID: d.Node, Hostname: d.Hostname, Settings: d.settings(), Secrets: d.Secrets, Tracking: d.Tracking,
			Lease: d.Lease, RetryBase: d.RetryBase, RetryMax: d.RetryMax, GiveUpAfter: d.GiveUpAfter, Warmup: d.Warmup,
			TLSReports: d.TLSReports, Policies: d.Policies, Jitter: d.Jitter, Now: d.Now,
		}
		d.d = &mta.Deliverer{
			Port: node, Resolver: d.Resolver, Hostname: d.Hostname, MXPort: d.Port, Log: d.Log, Interval: d.Interval,
			Settings: node.Settings, Destination: d.Destination, RootCAs: d.RootCAs, Now: d.Now,
		}
	})
}

// Once claims up to the batch of due items and delivers them; it
// returns how many it claimed.
func (d *deliverer) Once(ctx context.Context) (int, error) {
	d.setup()
	return d.d.Engine().Once(ctx)
}

func (d *deliverer) Run(ctx context.Context) error {
	d.setup()
	return d.d.Run(ctx)
}

// Connections is the most sessions from one address to the provider of
// mailbox under the deliverer's settings.
func (d *deliverer) Connections(mailbox string) int { return d.settings().Connections(mailbox) }

// testQueue is queue.Node as the engine sees it: a carrier.Queue that
// claims and records one item at a time through mta.Queue.
type testQueue struct {
	*queue.Node
	once sync.Once
	q    *mta.Queue
}

func (t *testQueue) carrier() *mta.Queue {
	t.once.Do(func() { t.q = mta.NewQueue(t.Node) })
	return t.q
}

func (t *testQueue) Claim(ctx context.Context, max int) ([]carrier.Item, error) {
	return t.carrier().Claim(ctx, max)
}

func (t *testQueue) Record(ctx context.Context, item carrier.Item, out carrier.Outcome) error {
	return t.carrier().Record(ctx, item, out)
}

func (t *testQueue) Route(ctx context.Context, item carrier.Item) (carrier.Source, error) {
	return t.carrier().Route(ctx, item)
}
