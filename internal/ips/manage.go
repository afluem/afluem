package ips

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
)

var (
	// ErrNotFound means no sending address has the address.
	ErrNotFound = errors.New("ips: no sending address with this address")
	// ErrPoolNotFound means no pool has the name.
	ErrPoolNotFound = errors.New("ips: no IP pool with this name")
	// ErrPoolName means a pool name is not lowercase letters, digits and
	// hyphens, at most 63, starting with a letter or digit.
	ErrPoolName = errors.New("ips: a pool name is lowercase letters, digits and hyphens, at most 63, starting with a letter or digit")
	// ErrPoolTaken means another pool has the name.
	ErrPoolTaken = errors.New("ips: a pool already has this name")
	// ErrPoolNotEmpty means the pool has addresses or queued mail, or is
	// the default pool.
	ErrPoolNotEmpty = errors.New("ips: the pool has addresses or mail waiting in its queue, or is the default pool")
)

// StateWarming is the state of an address in its warm-up.
const StateWarming = "warming"

var poolName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// PoolID resolves a pool by its name.
func PoolID(ctx context.Context, db store.DBTX, name string) (pgtype.UUID, error) {
	p, err := store.New(db).GetIPPoolByName(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, ErrPoolNotFound
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("ips: pool: %w", err)
	}
	return p.ID, nil
}

// CreatePool creates an empty pool.
func CreatePool(ctx context.Context, db store.DBTX, name string) (store.IpPool, error) {
	if !poolName.MatchString(name) {
		return store.IpPool{}, ErrPoolName
	}
	p, err := store.New(db).InsertIPPool(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.IpPool{}, ErrPoolTaken
	}
	if err != nil {
		return store.IpPool{}, fmt.Errorf("ips: create pool: %w", err)
	}
	return p, nil
}

// DeletePool deletes a pool with no addresses and no queued mail, other
// than the default.
func DeletePool(ctx context.Context, db store.DBTX, name string) error {
	id, err := PoolID(ctx, db, name)
	if err != nil {
		return err
	}
	n, err := store.New(db).DeleteEmptyIPPool(ctx, id)
	if err != nil {
		return fmt.Errorf("ips: delete pool: %w", err)
	}
	if n == 0 {
		return ErrPoolNotEmpty
	}
	return nil
}

// Move moves an address to the pool named pool.
func Move(ctx context.Context, db store.DBTX, address, pool string) (store.Ip, error) {
	id, err := PoolID(ctx, db, pool)
	if err != nil {
		return store.Ip{}, err
	}
	return found(store.New(db).MoveIP(ctx, store.MoveIPParams{PoolID: id, Address: &address}))
}

// Pause stops sending from an address; pausing a paused one keeps when
// it was paused and replaces the reason.
func Pause(ctx context.Context, db store.DBTX, address string, reason *string, now time.Time) (store.Ip, error) {
	return found(store.New(db).PauseIP(ctx, store.PauseIPParams{At: store.Time(now.UTC()), Reason: reason, Address: &address}))
}

// Resume sends from a paused address again.
func Resume(ctx context.Context, db store.DBTX, address string) (store.Ip, error) {
	return found(store.New(db).ResumeIP(ctx, &address))
}

func found(ip store.Ip, err error) (store.Ip, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Ip{}, ErrNotFound
	}
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: %w", err)
	}
	return ip, nil
}

// Use is an address with what it did over the last 24 hours, counted by
// the hour: the messages it sent and the attempts it made, deferred ones
// among them.
type Use struct {
	store.Ip
	Sent               int
	Deferred, Attempts int64
}

// PoolUse is a pool with its addresses and the sources that sent through
// it over the last 24 hours.
type PoolUse struct {
	store.IpPool
	IPs     []Use
	Sources []store.ListPoolSourcesRow
}

// since is the start of the last 24 hours, counted by the hour.
func since(now time.Time) pgtype.Timestamptz {
	return store.Time(now.Add(-24 * time.Hour).Truncate(time.Hour))
}

// Pools answers each pool with its addresses and their use.
func Pools(ctx context.Context, db store.DBTX, now time.Time) ([]PoolUse, error) {
	q := store.New(db)
	pools, err := q.ListIPPools(ctx)
	if err != nil {
		return nil, fmt.Errorf("ips: pools: %w", err)
	}
	addrs, err := q.ListIPs(ctx)
	if err != nil {
		return nil, fmt.Errorf("ips: pools: addresses: %w", err)
	}
	from := since(now)
	counts, err := q.ListIPSentSince(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("ips: pools: sent: %w", err)
	}
	sent := map[pgtype.UUID]int{}
	for _, c := range counts {
		sent[c.IpID] = int(c.Sent)
	}
	outcomes, err := q.ListIPOutcomesSince(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("ips: pools: outcomes: %w", err)
	}
	attempts := map[pgtype.UUID]store.ListIPOutcomesSinceRow{}
	for _, o := range outcomes {
		attempts[o.IpID] = o
	}
	rows, err := q.ListPoolSources(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("ips: pools: sources: %w", err)
	}
	sources := map[pgtype.UUID][]store.ListPoolSourcesRow{}
	for _, r := range rows {
		sources[r.PoolID] = append(sources[r.PoolID], r)
	}
	out := make([]PoolUse, 0, len(pools))
	for _, p := range pools {
		pool := PoolUse{IpPool: p, Sources: sources[p.ID]}
		for _, ip := range addrs {
			if ip.PoolID == p.ID {
				o := attempts[ip.ID]
				pool.IPs = append(pool.IPs, Use{Ip: ip, Sent: sent[ip.ID], Deferred: o.Deferred, Attempts: o.Attempts})
			}
		}
		out = append(out, pool)
	}
	return out, nil
}

// WarmupDay is one day of an address's warm-up: its limit and what the
// address sent.
type WarmupDay struct {
	Day, Limit, Sent int
	Date             time.Time
}

// Detail is one address with its pool's name, what it sent over the last
// 24 hours and what each mailbox did with it, the last 7 days of its
// warm-up and its blocklist checks.
type Detail struct {
	store.Ip
	Pool       string
	Sent       int64
	Mailboxes  []store.ListIPMailboxesRow
	WarmupDays []WarmupDay
	Blocklists []store.IpBlocklist
}

// Get answers one address, its warm-up read against w.
func Get(ctx context.Context, db store.DBTX, address string, w Warmup, now time.Time) (Detail, error) {
	q := store.New(db)
	ip, err := found(q.GetIPByAddress(ctx, &address))
	if err != nil {
		return Detail{}, err
	}
	pool, err := q.GetIPPool(ctx, ip.PoolID)
	if err != nil {
		return Detail{}, fmt.Errorf("ips: get: pool: %w", err)
	}
	out := Detail{Ip: ip, Pool: pool.Name}
	from := since(now)
	if out.Sent, err = q.IPSentSince(ctx, store.IPSentSinceParams{IpID: ip.ID, Since: from}); err != nil {
		return Detail{}, fmt.Errorf("ips: get: sent: %w", err)
	}
	if out.Mailboxes, err = q.ListIPMailboxes(ctx, store.ListIPMailboxesParams{IpID: ip.ID, Since: from}); err != nil {
		return Detail{}, fmt.Errorf("ips: get: mailboxes: %w", err)
	}
	if ip.State == StateWarming && ip.WarmupStartedAt.Valid {
		day := w.Day(ip.WarmupStartedAt.Time, now)
		if _, ok := w.Limit(day); ok {
			if out.WarmupDays, err = warmupDays(ctx, q, ip, w, day); err != nil {
				return Detail{}, err
			}
		}
	}
	if out.Blocklists, err = q.ListIPBlocklists(ctx, ip.ID); err != nil {
		return Detail{}, fmt.Errorf("ips: get: blocklists: %w", err)
	}
	return out, nil
}

// warmupDays answers the last 7 days of a warm-up up to day, with what
// the address sent on each.
func warmupDays(ctx context.Context, q *store.Queries, ip store.Ip, w Warmup, day int) ([]WarmupDay, error) {
	first := max(1, day-6)
	start := DayStart(ip.WarmupStartedAt.Time)
	rows, err := q.ListIPDailySent(ctx, store.ListIPDailySentParams{IpID: ip.ID, Since: store.Time(start.AddDate(0, 0, first-1))})
	if err != nil {
		return nil, fmt.Errorf("ips: warm-up days: %w", err)
	}
	sent := map[string]int{}
	for _, r := range rows {
		sent[r.Day.Time.Format(time.DateOnly)] = int(r.Sent)
	}
	out := make([]WarmupDay, 0, day-first+1)
	for d := first; d <= day; d++ {
		date := start.AddDate(0, 0, d-1)
		limit, _ := w.Limit(d)
		out = append(out, WarmupDay{Day: d, Limit: limit, Sent: sent[date.Format(time.DateOnly)], Date: date})
	}
	return out, nil
}
