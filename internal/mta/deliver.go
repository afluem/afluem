package mta

import (
	"cmp"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/afluem/bounce"
	"github.com/afluem/carrier"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/store"
)

// Deliverer delivers the queue to each recipient domain's MX through a
// carrier.Engine: sessions stay open between messages, and each path, a
// sending address and a mailbox provider, adapts its connections and
// pauses on the provider's signals.
type Deliverer struct {
	Pool     *pgxpool.Pool
	Resolver carrier.Resolver
	// Hostname is the EHLO name of an address that has none of its own.
	Hostname string
	// Port is the port of every MX: 25, other than in tests.
	Port int
	Log  *slog.Logger
	// Interval is how often Run looks for due rows; Batch how many rows one
	// pass claims and delivers at once.
	Interval time.Duration
	Batch    int
	// RetryBase and RetryMax bound the wait after a temporary failure:
	// RetryBase doubled per attempt, capped at RetryMax, with jitter.
	RetryBase, RetryMax time.Duration
	// GiveUpAfter is the age at which a message still not delivered
	// bounces as expired.
	GiveUpAfter time.Duration
	// PerDomain is the most sessions open at once from one address to one
	// recipient site no known provider hosts; zero means
	// carrier.DefaultConnections.
	PerDomain int
	// Rate is the most messages a second the instance delivers, over every
	// worker, with a burst of one second; zero sets no limit.
	Rate int
	// PerProvider is the most sessions open at once from one address to
	// one known mailbox provider; zero takes carrier.DefaultProviders.
	PerProvider int
	// Destination allows an MX address the engine may connect to; nil is
	// carrier.PublicOnly, which refuses loopback, private, link-local and
	// other non-public addresses. Tests on 127.0.0.1 set
	// carriertest.AnyDestination.
	Destination func(netip.Addr) bool
	// Jitter is uniform in [0, 1); nil uses math/rand.
	Jitter func() float64
	// Lease is how long a claimed row may stay in sending before another
	// pass takes it back, such as after a crash.
	Lease time.Duration
	// Warmup limits what an address in its warm-up sends each UTC day.
	Warmup ips.Warmup
	// Policies finds the MTA-STS policy of a recipient domain; nil
	// delivers as if no domain had one.
	Policies interface {
		Lookup(ctx context.Context, domain string) (*mtasts.Policy, error)
	}
	// RootCAs verifies an MX certificate under an enforced MTA-STS policy;
	// nil uses the system's roots.
	RootCAs *x509.CertPool
	// TLSReports counts each session's TLS result for TLS reporting.
	TLSReports bool
	Now        func() time.Time

	once   sync.Once
	queue  *Queue
	engine *carrier.Engine
}

// setup builds the queue and the engine from the fields on first use; the
// engine's sessions and path state live as long as the Deliverer.
func (d *Deliverer) setup() {
	d.once.Do(func() {
		d.queue = &Queue{
			Pool: d.Pool, Log: d.Log, Lease: d.Lease, Rate: d.Rate, RetryBase: d.RetryBase, RetryMax: d.RetryMax,
			GiveUpAfter: d.GiveUpAfter, TLSReports: d.TLSReports, Jitter: d.Jitter, Now: d.Now,
			Connections: d.Connections,
		}
		d.engine = &carrier.Engine{
			Queue: d.queue, Resolver: d.Resolver,
			Dialer: carrier.Dialer{HELO: d.Hostname, Port: d.Port, RootCAs: d.RootCAs},
			Route:  d.route, Connections: d.connections, Destination: d.Destination,
			Batch: d.Batch, Interval: d.Interval, Now: d.Now, Log: d.Log,
		}
		if d.Policies != nil {
			d.engine.TLSPolicy = d.tlsPolicy
		}
	})
}

// Run delivers until ctx is done.
func (d *Deliverer) Run(ctx context.Context) error {
	d.setup()
	return d.engine.Run(ctx)
}

// Once claims up to Batch due rows and delivers them concurrently. It
// returns how many it claimed.
func (d *Deliverer) Once(ctx context.Context) (int, error) {
	d.setup()
	return d.engine.Once(ctx)
}

// DeliverNow claims the queued row id and delivers it at once, whatever
// its next try, whether its mailbox provider is paused and whether its
// path is paused or at its rate, as a test send asks. It reports false
// when the row is not queued, such as while a pass holds it.
func (d *Deliverer) DeliverNow(ctx context.Context, id string) (bool, error) {
	d.setup()
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		return false, fmt.Errorf("mta: queue id: %w", err)
	}
	row, err := store.New(d.Pool).ClaimMTAQueueRow(ctx, store.ClaimMTAQueueRowParams{ID: key, LeaseUntil: ts(d.Now().Add(d.Lease))})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("mta: claim: %w", err)
	}
	item := itemOf(row)
	item.Force = true
	return true, d.queue.Record(ctx, item, d.engine.Deliver(ctx, item))
}

// carrierNames maps a mailbox provider to its name in
// carrier.DefaultProviders where they differ.
var carrierNames = map[string]string{"gmail": "google"}

// Connections is the most sessions open at once from one address to one
// provider of the given mailbox.
func (d *Deliverer) Connections(mailbox string) int {
	if mailbox == delivery.OtherMailbox.ID {
		return cmp.Or(max(d.PerDomain, 0), carrier.DefaultConnections)
	}
	if d.PerProvider > 0 {
		return d.PerProvider
	}
	name := cmp.Or(carrierNames[mailbox], mailbox)
	if i := slices.IndexFunc(carrier.DefaultProviders, func(p carrier.Provider) bool { return p.Name == name }); i >= 0 {
		return carrier.DefaultProviders[i].Connections
	}
	return carrier.DefaultConnections
}

func (d *Deliverer) connections(_ netip.Addr, provider string) int {
	if slices.ContainsFunc(carrier.DefaultProviders, func(p carrier.Provider) bool { return p.Name == provider }) {
		return d.PerProvider
	}
	return d.PerDomain
}

// Provider is what the sending limits endpoint groups by: the known
// mailbox provider, or the recipient domain for the Other provider.
func Provider(mailbox, domain string) string {
	if mailbox == delivery.OtherMailbox.ID {
		return domain
	}
	return mailbox
}

// heldError is a failure of the instance itself before any session: the
// row waits with reason as its last error and no event.
type heldError struct{ reason string }

func (e *heldError) Error() string { return e.reason }

func held(format string, args ...any) error {
	return &heldError{reason: fmt.Sprintf(format, args...)}
}

// route picks a random address of the row's pool whose reverse DNS is
// confirmed, that is not paused and that is under its warm-up limit for
// today, and counts the attempt against it.
func (d *Deliverer) route(ctx context.Context, item carrier.Item) (carrier.Source, error) {
	var id pgtype.UUID
	if err := id.Scan(item.ID); err != nil {
		return carrier.Source{}, held("queue id %s: %v", item.ID, err)
	}
	q := store.New(d.Pool)
	row, err := q.GetMTAQueue(ctx, id)
	if err != nil {
		return carrier.Source{}, held("read the row: %v", err)
	}
	ready, err := q.ListSendingIPs(ctx, row.PoolID)
	if err != nil {
		return carrier.Source{}, held("read the pool's addresses: %v", err)
	}
	if len(ready) == 0 {
		return carrier.Source{}, held("the pool has no address ready to send: an address sends once its reverse DNS is confirmed and it is not paused")
	}
	ip, ok, err := d.reserve(ctx, ready)
	if err != nil {
		return carrier.Source{}, held("count the address's mail: %v", err)
	}
	if !ok {
		return carrier.Source{}, carrier.DeferUntil(ips.DayStart(d.Now()).Add(24*time.Hour), held("every address of the pool sent its warm-up limit for today"))
	}
	addr, err := netip.ParseAddr(deref(ip.PublicAddress))
	if err != nil {
		return carrier.Source{}, held("the address %q: %v", deref(ip.PublicAddress), err)
	}
	src := carrier.Source{Addr: addr, Local: &net.TCPAddr{IP: net.ParseIP(deref(ip.PrivateAddress))}, HELO: d.Hostname}
	if ip.Hostname != nil {
		src.HELO = *ip.Hostname
	}
	return src, nil
}

// tlsPolicy is the MTA-STS policy of domain in enforce or testing mode,
// nil for none.
func (d *Deliverer) tlsPolicy(ctx context.Context, domain string) (*carrier.TLSPolicy, error) {
	p, err := d.Policies.Lookup(ctx, domain)
	if err != nil {
		return nil, held("read the MTA-STS policy of %s: %v", domain, err)
	}
	if p == nil || p.Mode == mtasts.ModeNone {
		return nil, nil
	}
	return &carrier.TLSPolicy{Type: carrier.PolicySTS, ID: p.ID, Enforce: p.Enforced(), MX: p.MX}, nil
}

// reserve picks an address of the pool at random among those under their
// warm-up limit for today and counts the attempt against it. An address
// past its warm-up is counted without a limit.
func (d *Deliverer) reserve(ctx context.Context, ready []store.Ip) (store.Ip, bool, error) {
	now := d.Now()
	hour := ts(now.UTC().Truncate(time.Hour))
	for _, i := range rand.Perm(len(ready)) { //nolint:gosec // G404: spreading mail over addresses needs no secrecy
		ip := ready[i]
		limit, warming := 0, false
		if ip.State == "warming" && ip.WarmupStartedAt.Valid {
			limit, warming = d.Warmup.Limit(d.Warmup.Day(ip.WarmupStartedAt.Time, now))
		}
		if !warming {
			if err := store.New(d.Pool).AddIPSend(ctx, store.AddIPSendParams{IpID: ip.ID, Hour: hour}); err != nil {
				return store.Ip{}, false, err
			}
			return ip, true, nil
		}
		took := false
		err := pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
			q := store.New(tx)
			if _, err := q.LockIP(ctx, ip.ID); err != nil {
				return err
			}
			sent, err := q.IPSentSince(ctx, store.IPSentSinceParams{IpID: ip.ID, Since: ts(ips.DayStart(now))})
			if err != nil || sent >= int64(limit) {
				return err
			}
			took = true
			return q.AddIPSend(ctx, store.AddIPSendParams{IpID: ip.ID, Hour: hour})
		})
		if err != nil {
			return store.Ip{}, false, err
		}
		if took {
			return ip, true, nil
		}
	}
	return store.Ip{}, false, nil
}

// outcome is a temporary result the expiry turns into a bounce.
type outcome struct {
	typ            delivery.Type
	reply          delivery.Reply
	classification delivery.Classification
	note           string
}

// expired turns the last temporary outcome into a bounce: the message is
// older than GiveUpAfter. The last reply stays, so the reason the
// receiving server kept giving is what the message shows.
func expired(last outcome, after time.Duration) outcome {
	r := last.reply
	if last.note != "" {
		r = delivery.Reply{Text: last.note}
	}
	if r.Code == 0 {
		r.Text = "gave up after " + after.String() + ": " + r.Text
	}
	return outcome{typ: delivery.TypeBounced, reply: r, classification: delivery.Classification{
		Failure: bounce.FailurePermanent, Category: bounce.CategoryExpired, Code: "4.4.7", RulesVersion: bounce.RulesVersion,
	}}
}

func describe(r delivery.Reply) string {
	if r.Code == 0 {
		return r.Text
	}
	return strings.TrimSpace(strconv.Itoa(r.Code) + " " + r.Enhanced + " " + r.Text)
}

// TranscriptLine is one line of a recorded session, stored as JSON in
// mta_sessions.transcript.
type TranscriptLine struct {
	From string   `json:"from"`
	Text string   `json:"text"`
	Ms   *float64 `json:"ms,omitempty"`
}

func redactor(addr string) func(string) string {
	if addr == "" {
		return func(s string) string { return s }
	}
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(addr))
	return func(s string) string { return re.ReplaceAllLiteralString(s, "<recipient>") }
}

func milliseconds(d time.Duration) float64 {
	return float64(d.Round(100*time.Microsecond)) / float64(time.Millisecond)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
