package dmarc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Resolver looks the names of an address up, and the addresses of a name.
type Resolver interface {
	LookupAddr(ctx context.Context, address string) ([]string, error)
	LookupHost(ctx context.Context, name string) ([]string, error)
}

// Namer looks up the reverse DNS of the source addresses the DMARC reports
// name, so a source can be told by its sender rather than its address. A
// name counts only when it resolves back to the address, since whoever
// holds an address can publish any reverse name for it.
type Namer struct {
	Pool     *pgxpool.Pool
	Resolver Resolver
	Log      *slog.Logger
	// Interval is how often it looks for addresses to name.
	Interval time.Duration
	// Refresh is how long a name holds before it is looked up again.
	Refresh time.Duration
	// Retry is how long a failed lookup waits before the next try.
	Retry time.Duration
	// Timeout bounds each address's lookups.
	Timeout time.Duration
	// Batch is how many addresses it names per pass.
	Batch int32
	Now   func() time.Time
}

// Run names addresses until ctx is done.
func (n *Namer) Run(ctx context.Context) error {
	t := time.NewTicker(n.Interval)
	defer t.Stop()
	for {
		if _, err := n.Once(ctx); err != nil {
			n.Log.WarnContext(ctx, "dmarc source names failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Once names the addresses that have no name or a stale one, up to Batch,
// and returns how many it looked up. A failed lookup keeps the name the
// address had and is tried again after Retry.
func (n *Namer) Once(ctx context.Context) (int, error) {
	now := n.Now()
	q := store.New(n.Pool)
	due, err := q.DMARCSourceIPsDue(ctx, store.DMARCSourceIPsDueParams{StaleBefore: pgtype.Timestamptz{Time: now.Add(-n.Refresh), Valid: true}, Max: n.Batch})
	if err != nil {
		return 0, fmt.Errorf("dmarc: addresses to name: %w", err)
	}
	for _, ip := range due {
		ptr, confirmed, lookupErr := n.name(ctx, ip)
		at := now
		var last *string
		if lookupErr != nil {
			msg := lookupErr.Error()
			last = &msg
			at = now.Add(n.Retry - n.Refresh)
		}
		err := q.UpsertDMARCSourceName(ctx, store.UpsertDMARCSourceNameParams{
			SourceIp: ip, Ptr: ptr, Confirmed: confirmed, LookedUpAt: pgtype.Timestamptz{Time: at, Valid: true}, LastError: last,
		})
		if err != nil {
			return 0, fmt.Errorf("dmarc: store the name of %s: %w", ip, err)
		}
	}
	return len(due), nil
}

// name returns the reverse DNS name of ip: the first that resolves back to
// it, confirmed, or else the first, unconfirmed. An address without a
// name is not an error.
func (n *Namer) name(ctx context.Context, ip netip.Addr) (*string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, n.Timeout)
	defer cancel()
	names, err := n.Resolver.LookupAddr(ctx, ip.String())
	if notFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var first string
	for _, raw := range names {
		name := strings.TrimSuffix(strings.ToLower(raw), ".")
		if name == "" {
			continue
		}
		if first == "" {
			first = name
		}
		addrs, err := n.Resolver.LookupHost(ctx, name)
		if err != nil && !notFound(err) {
			return nil, false, err
		}
		if slices.ContainsFunc(addrs, func(a string) bool {
			parsed, err := netip.ParseAddr(a)
			return err == nil && parsed.Unmap() == ip
		}) {
			return &name, true, nil
		}
	}
	if first == "" {
		return nil, false, nil
	}
	return &first, false, nil
}

func notFound(err error) bool {
	var dns *net.DNSError
	return errors.As(err, &dns) && dns.IsNotFound
}
