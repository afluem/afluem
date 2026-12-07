package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/afluem/carrier"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/nodes"
	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/track/links"
)

// Node is port.Delivery and port.Heartbeat over PostgreSQL for one
// delivery node: it claims the rows of the pools where the node owns a
// sending address, signs them and picks their source addresses, records
// their outcomes in batches, reads MTA-STS policies, and registers the
// node with its settings.
type Node struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// ID is the node's id (AFLUEM_NODE_ID): it claims only the rows of
	// pools with a sending address it owns (ips.node_id), sends them only
	// from those, and counts only its own rows in sending against each
	// destination's limit.
	ID string
	// Hostname is AFLUEM_HOSTNAME, the name the instance's inbound
	// answers for.
	Hostname string
	// Settings are the node's delivery settings: the instance rate and
	// the sessions per destination that cap a claim.
	Settings port.Settings
	// Secrets opens the DKIM keys the messages are signed with at claim.
	Secrets *secrets.Box
	// Tracking signs the tracked links of a body that tracks opens or
	// clicks; nil sends such a body untracked.
	Tracking *links.Keys
	// Lease is how long a claimed row may stay in sending before a later
	// claim takes it back, such as after a crash. Claims compare due times
	// and leases with the database's clock, which every node shares.
	Lease time.Duration
	// RetryBase and RetryMax bound the wait after a deferral without
	// Outcome.NotBefore: RetryBase doubled per attempt, capped at
	// RetryMax, with jitter.
	RetryBase, RetryMax time.Duration
	// GiveUpAfter is the age at which a message still not delivered
	// bounces as expired.
	GiveUpAfter time.Duration
	// Warmup limits what an address in its warm-up sends each UTC day.
	Warmup ips.Warmup
	// TLSReports counts each session's TLS result for TLS reporting.
	TLSReports bool
	// Policies finds the MTA-STS policy of a recipient domain; nil
	// delivers as if no domain had one.
	Policies interface {
		Lookup(ctx context.Context, domain string) (*mtasts.Policy, error)
	}
	// Jitter is uniform in [0, 1); nil uses math/rand.
	Jitter func() float64
	Now    func() time.Time

	mu sync.Mutex
	// cursor is, per pool, the last lane the walk of the previous claim
	// reached; the next claim walks on from it.
	cursor map[pgtype.UUID]lane
}

var (
	_ port.Delivery  = (*Node)(nil)
	_ port.Heartbeat = (*Node)(nil)
)

// lane is the rows of one pool to one destination from one sending
// domain: what a claim takes in order of due time.
type lane struct {
	pool                       pgtype.UUID
	destination, sendingDomain string
}

// claimHead is how many due rows per row wanted Claim reads from the
// head of each pool to find the lanes of the oldest rows, and claimWalk
// how many lanes it visits per pool beyond them, in name order from where
// the previous claim stopped, so a lane behind a capped backlog is found
// in a bounded number of steps whatever the backlog.
const (
	claimHead = 2
	claimWalk = 4
)

func (n *Node) connections(mailbox string) int { return max(n.Settings.Connections(mailbox), 1) }

func (n *Node) backoff(attempts int32) time.Duration {
	return delivery.Backoff(int(attempts), n.RetryBase, n.RetryMax, n.jitter())
}

func (n *Node) jitter() float64 {
	if n.Jitter != nil {
		return n.Jitter()
	}
	return rand.Float64() //nolint:gosec // G404: jitter needs no secrecy
}

// Claim takes back rows whose lease ran out, then claims up to max due
// rows within the instance's rate: it lists the ready lanes of the pools
// where the node owns a sending address (the lanes of the oldest due
// rows, then a bounded walk over the others), leaves out a lane whose
// mailbox is paused or whose sending domain its provider holds, and a
// destination whose rows in sending on this node reach its limit
// (Settings.Connections), and shares max among the lanes one row at a
// time, oldest lane first. Each item is signed (build) and carries the
// address it leaves from (sources). A failed claim counts in
// afluem_queue_claim_errors_total.
func (n *Node) Claim(ctx context.Context, max int) ([]port.Item, error) {
	items, err := n.claim(ctx, max)
	if err != nil {
		metrics.QueueClaimErrors.Inc()
	}
	return items, err
}

func (n *Node) claim(ctx context.Context, want int) ([]port.Item, error) {
	db := store.New(n.Pool)
	if _, err := db.ReapMTAQueue(ctx); err != nil {
		return nil, fmt.Errorf("queue: reap: %w", err)
	}
	lanes, err := n.ready(ctx, db, want)
	if err != nil {
		return nil, err
	}
	shares := share(lanes, want, n.connections)
	total := 0
	for _, s := range shares {
		total += int(s.n)
	}
	if total == 0 {
		return nil, nil
	}
	rate := n.Settings.Rate
	if rate > 0 {
		granted, err := db.TakeSendTokens(ctx, store.TakeSendTokensParams{Burst: float64(rate), Rate: float64(rate), Want: int32(total)}) //nolint:gosec // G115: at most want
		if err != nil {
			return nil, fmt.Errorf("queue: take send tokens: %w", err)
		}
		if granted == 0 {
			return nil, nil
		}
		shares = trim(shares, int(granted))
		total = int(granted)
	}
	p := store.ClaimMTAQueueParams{LeaseSeconds: n.Lease.Seconds(), Node: n.ID, Max: int32(total)} //nolint:gosec // G115: at most want
	for _, s := range shares {
		p.Pools = append(p.Pools, s.pool)
		p.Destinations = append(p.Destinations, s.destination)
		p.SendingDomains = append(p.SendingDomains, s.sendingDomain)
		p.Counts = append(p.Counts, s.n)
	}
	rows, err := db.ClaimMTAQueue(ctx, p)
	var items []port.Item
	if err == nil {
		slices.SortFunc(rows, func(a, b store.MtaQueue) int { return a.CreatedAt.Time.Compare(b.CreatedAt.Time) })
		items, err = n.build(ctx, rows)
	}
	if err == nil {
		items, err = n.sources(ctx, rows, items)
	}
	if rate > 0 && total > len(items) {
		if rerr := db.ReturnSendTokens(ctx, store.ReturnSendTokensParams{N: float64(total - len(items)), Burst: float64(rate)}); rerr != nil {
			n.Log.WarnContext(ctx, "send tokens not returned", "error", rerr)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("queue: claim: %w", err)
	}
	return items, nil
}

// ready lists the lanes of the node's pools with due rows and moves each
// pool's walk cursor: on past the last lane walked, or back to the start
// when the walk reached the end of the pool.
func (n *Node) ready(ctx context.Context, db *store.Queries, want int) ([]store.ReadyMTALanesRow, error) {
	n.mu.Lock()
	p := store.ReadyMTALanesParams{
		Node: n.ID, Max: int32(want), Head: int32(want * claimHead), Walk: int32(want * claimWalk), //nolint:gosec // G115: a small batch size
		AfterPools: []pgtype.UUID{}, AfterDestinations: []string{}, AfterSendingDomains: []string{},
	}
	for pool, c := range n.cursor {
		p.AfterPools = append(p.AfterPools, pool)
		p.AfterDestinations = append(p.AfterDestinations, c.destination)
		p.AfterSendingDomains = append(p.AfterSendingDomains, c.sendingDomain)
	}
	n.mu.Unlock()
	rows, err := db.ReadyMTALanes(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("queue: ready lanes: %w", err)
	}
	walked := map[pgtype.UUID]int{}
	next := map[pgtype.UUID]lane{}
	for _, r := range rows {
		if r.Walked {
			walked[r.PoolID]++
			next[r.PoolID] = lane{pool: r.PoolID, destination: r.Destination, sendingDomain: r.SendingDomain}
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cursor = map[pgtype.UUID]lane{}
	for pool, k := range walked {
		if k >= int(p.Walk) {
			n.cursor[pool] = next[pool]
		}
	}
	return rows, nil
}

// claimShare is how many rows one claim takes from one lane.
type claimShare struct {
	lane
	n int32
}

// share hands out want rows among the lanes, one row per lane per round,
// oldest due lane first, within each destination's free sessions: twice
// the mailbox's connections per address the node owns in the pool, less
// the node's rows of that destination already in sending.
func share(lanes []store.ReadyMTALanesRow, want int, connections func(string) int) []claimShare {
	type dest struct {
		pool        pgtype.UUID
		destination string
	}
	free := map[dest]int{}
	var open []store.ReadyMTALanesRow
	for _, l := range lanes {
		if l.Held || l.Due == 0 {
			continue
		}
		d := dest{l.PoolID, l.Destination}
		if _, ok := free[d]; !ok {
			free[d] = 2*int(max(l.Addresses, 1))*connections(l.Mailbox) - int(l.Sending)
		}
		open = append(open, l)
	}
	slices.SortStableFunc(open, func(a, b store.ReadyMTALanesRow) int { return a.DueAt.Time.Compare(b.DueAt.Time) })
	out := make([]claimShare, len(open))
	for i, l := range open {
		out[i].lane = lane{pool: l.PoolID, destination: l.Destination, sendingDomain: l.SendingDomain}
	}
	for given := true; want > 0 && given; {
		given = false
		for i, l := range open {
			d := dest{l.PoolID, l.Destination}
			if want == 0 || free[d] <= 0 || out[i].n >= l.Due {
				continue
			}
			out[i].n++
			free[d]--
			want--
			given = true
		}
	}
	return slices.DeleteFunc(out, func(s claimShare) bool { return s.n == 0 })
}

// trim cuts the shares to n rows, keeping the first lanes' rows.
func trim(shares []claimShare, n int) []claimShare {
	out := shares[:0]
	for _, s := range shares {
		if n == 0 {
			break
		}
		s.n = min(s.n, int32(n)) //nolint:gosec // G115: n is at most the batch
		n -= int(s.n)
		out = append(out, s)
	}
	return out
}

// sources gives each built item an address of its row's pool that this
// node owns, whose reverse DNS is confirmed, that is not paused and that
// is under its warm-up limit for today, at random, and counts the items
// against their addresses: one read of the addresses per pool and one
// count per address, instead of one per message. An item without such an
// address goes back with the reason: after its backoff when the pool has
// no ready address, at the next UTC day when every address sent its
// warm-up limit.
func (n *Node) sources(ctx context.Context, rows []store.MtaQueue, items []port.Item) ([]port.Item, error) {
	byID := make(map[string]store.MtaQueue, len(rows))
	for _, r := range rows {
		byID[r.ID.String()] = r
	}
	var pools []pgtype.UUID
	byPool := map[pgtype.UUID][]int{}
	for i, it := range items {
		pool := byID[it.ID].PoolID
		if _, ok := byPool[pool]; !ok {
			pools = append(pools, pool)
		}
		byPool[pool] = append(byPool[pool], i)
	}
	now := n.Now()
	keep := make([]bool, len(items))
	db := store.New(n.Pool)
	for _, pool := range pools {
		idx := byPool[pool]
		ready, err := db.ListNodeSendingIPs(ctx, store.ListNodeSendingIPsParams{PoolID: pool, Node: n.ID})
		if err != nil {
			return nil, fmt.Errorf("read the pool's addresses: %w", err)
		}
		if len(ready) == 0 {
			for _, i := range idx {
				r := byID[items[i].ID]
				n.putBack(ctx, r, "route: the pool has no address ready to send on node "+fmt.Sprintf("%q", n.ID)+": an address sends once its reverse DNS is confirmed and it is not paused", n.backoff(r.Attempts))
			}
			continue
		}
		taken, err := n.reserve(ctx, ready, len(idx), now)
		if err != nil {
			return nil, fmt.Errorf("count the addresses' mail: %w", err)
		}
		for k, i := range idx {
			if k >= len(taken) {
				n.putBack(ctx, byID[items[i].ID], "route: every address of the pool sent its warm-up limit for today", ips.DayStart(now).Add(24*time.Hour).Sub(now))
				continue
			}
			src, err := sourceOf(taken[k])
			if err != nil {
				r := byID[items[i].ID]
				n.putBack(ctx, r, "route: "+err.Error(), n.backoff(r.Attempts))
				continue
			}
			items[i].Source, keep[i] = src, true
		}
	}
	out := items[:0]
	for i, it := range items {
		if keep[i] {
			out = append(out, it)
		}
	}
	return out, nil
}

func sourceOf(ip store.Ip) (carrier.Source, error) {
	addr, err := netip.ParseAddr(store.Deref(ip.PublicAddress))
	if err != nil {
		return carrier.Source{}, fmt.Errorf("the address %q: %w", store.Deref(ip.PublicAddress), err)
	}
	return carrier.Source{Addr: addr, Local: &net.TCPAddr{IP: net.ParseIP(store.Deref(ip.PrivateAddress))}, HELO: store.Deref(ip.Hostname)}, nil
}

// reserve picks an address for each of want messages at random among
// the ready ones, and counts them: an address past its warm-up without a
// limit, one in its warm-up up to what is left of its daily limit, under
// a lock of its row. It returns fewer addresses than want when the
// warm-up limits leave no room for the rest.
func (n *Node) reserve(ctx context.Context, ready []store.Ip, want int, now time.Time) ([]store.Ip, error) {
	hour := store.Time(now.UTC().Truncate(time.Hour))
	room := make([]int, len(ready))
	for i, ip := range ready {
		room[i] = -1
		if ip.State == "warming" && ip.WarmupStartedAt.Valid {
			if limit, warming := n.Warmup.Limit(n.Warmup.Day(ip.WarmupStartedAt.Time, now)); warming {
				room[i] = limit
			}
		}
	}
	counts := make([]int, len(ready))
	err := pgx.BeginFunc(ctx, n.Pool, func(tx pgx.Tx) error {
		clear(counts)
		q := store.New(tx)
		left := slices.Clone(room)
		for i, ip := range ready {
			if left[i] < 0 {
				continue
			}
			if _, err := q.LockIP(ctx, ip.ID); err != nil {
				return err
			}
			sent, err := q.IPSentSince(ctx, store.IPSentSinceParams{IpID: ip.ID, Since: store.Time(ips.DayStart(now))})
			if err != nil {
				return err
			}
			left[i] = max(left[i]-int(sent), 0)
		}
		for range want {
			var open []int
			for i, l := range left {
				if l != 0 {
					open = append(open, i)
				}
			}
			if len(open) == 0 {
				break
			}
			i := open[rand.IntN(len(open))] //nolint:gosec // G404: spreading mail over addresses needs no secrecy
			counts[i]++
			if left[i] > 0 {
				left[i]--
			}
		}
		for i, ip := range ready {
			if counts[i] > 0 {
				if err := q.AddIPSend(ctx, store.AddIPSendParams{IpID: ip.ID, Hour: hour, Sent: int32(counts[i])}); err != nil { //nolint:gosec // G115: at most the batch
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []store.Ip
	for i, ip := range ready {
		for range counts[i] {
			out = append(out, ip)
		}
	}
	rand.Shuffle(len(out), func(a, b int) { out[a], out[b] = out[b], out[a] }) //nolint:gosec // G404: as above
	return out, nil
}

// putBack returns a claimed row that is not handed out to the queue,
// due after delay on the database's clock with reason as its last error;
// a row it cannot put back returns when its lease ends.
func (n *Node) putBack(ctx context.Context, row store.MtaQueue, reason string, delay time.Duration) {
	_, err := store.New(n.Pool).RescheduleMTAQueue(context.WithoutCancel(ctx), store.RescheduleMTAQueueParams{ID: row.ID, DelaySeconds: seconds(delay), LastError: &reason})
	if err != nil {
		n.Log.WarnContext(ctx, "claimed row not put back", "id", row.ID.String(), "reason", reason, "error", err)
	}
}

// Policy is the MTA-STS policy of domain in enforce or testing mode, nil
// for none; a policy it cannot read holds the item (port.Held).
func (n *Node) Policy(ctx context.Context, domain string) (*carrier.TLSPolicy, error) {
	if n.Policies == nil {
		return nil, nil
	}
	p, err := n.Policies.Lookup(ctx, domain)
	if err != nil {
		return nil, port.Held("read the MTA-STS policy of %s: %v", domain, err)
	}
	if p == nil || p.Mode == mtasts.ModeNone {
		return nil, nil
	}
	return &carrier.TLSPolicy{Type: carrier.PolicySTS, ID: p.ID, Enforce: p.Enforced(), MX: p.MX}, nil
}

func record(n port.Node) (nodes.Node, error) {
	settings, err := json.Marshal(n.Settings)
	if err != nil {
		return nodes.Node{}, err
	}
	return nodes.Node{ID: n.ID, Instance: n.Instance, Interface: n.Interface, Addresses: n.Addresses, Settings: settings}, nil
}

// See records the node and its settings in mta_nodes (nodes.See); a
// node whose id or interface another live process holds is refused
// (port.ErrRefused).
func (n *Node) See(ctx context.Context, p port.Node) (int64, error) {
	r, err := record(p)
	if err != nil {
		return 0, err
	}
	moved, err := nodes.See(ctx, n.Pool, r)
	if errors.Is(err, nodes.ErrIDTaken) || errors.Is(err, nodes.ErrInterfaceTaken) {
		return 0, fmt.Errorf("%w: %w", port.ErrRefused, err)
	}
	return moved, err
}

// Leave marks the node stopped (nodes.Leave).
func (n *Node) Leave(ctx context.Context, p port.Node) error {
	r, err := record(p)
	if err != nil {
		return err
	}
	return nodes.Leave(ctx, n.Pool, r)
}
