// Package ips provisions the instance's sending addresses on Amazon EC2:
// a secondary private address on the instance's network interface, an
// Elastic IP associated with it, and the reverse DNS of the Elastic IP,
// set to the instance's hostname once its A record names the address.
package ips

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Cloud is what the instance asks of Amazon EC2. Every call names the
// instance's own network interface; nothing touches another instance.
type Cloud interface {
	// NetworkInterface returns the instance's primary network interface.
	NetworkInterface(ctx context.Context) (string, error)
	// AssignPrivateAddress adds a secondary private address to eni.
	AssignPrivateAddress(ctx context.Context, eni string) (string, error)
	// UnassignPrivateAddress removes a secondary private address.
	UnassignPrivateAddress(ctx context.Context, eni, address string) error
	// AllocateAddress allocates an Elastic IP tagged afluem=sending and
	// afluem-ip=ipID, so the reconciler can tie it to its row.
	AllocateAddress(ctx context.Context, ipID string) (allocationID, address string, err error)
	// ReleaseAddress releases an Elastic IP.
	ReleaseAddress(ctx context.Context, allocationID string) error
	// AssociateAddress associates an Elastic IP with a private address.
	AssociateAddress(ctx context.Context, allocationID, eni, private string) (string, error)
	// SetReverseDNS asks Amazon EC2 to set the reverse DNS of an Elastic
	// IP; the change applies later.
	SetReverseDNS(ctx context.Context, allocationID, name string) error
	// ReverseDNS returns the reverse DNS record of an Elastic IP and
	// whether a requested change is still pending.
	ReverseDNS(ctx context.Context, allocationID string) (ptr string, pending bool, err error)
	// ListAddresses returns the Elastic IPs tagged afluem=sending.
	ListAddresses(ctx context.Context) ([]Address, error)
	// PrivateAddresses returns the secondary private addresses of eni.
	PrivateAddresses(ctx context.Context, eni string) ([]string, error)
}

// Address is an Elastic IP as Amazon EC2 reports it.
type Address struct {
	AllocationID, Public string
	// IPID is the afluem-ip tag: the row the address was allocated for.
	IPID string
	// Interface and Private are where it is associated; empty when it is
	// not.
	Interface, Private, AssociationID string
}

// Resolver looks names and addresses up in DNS.
type Resolver interface {
	LookupHost(ctx context.Context, name string) ([]string, error)
	LookupAddr(ctx context.Context, address string) ([]string, error)
}

// HostnameOf is the name of the address numbered n under the instance's
// hostname: its reverse DNS and the name it gives in HELO.
func HostnameOf(n int32, instance string) string {
	return fmt.Sprintf("o%d.%s", n, instance)
}

// ErrNoHostname means AFLUEM_HOSTNAME is not set, so an address cannot
// get its reverse DNS.
var ErrNoHostname = errors.New("ips: AFLUEM_HOSTNAME is not set")

// Allocate gives the pool a new address: a private address on the
// instance's interface, an Elastic IP tagged with the row's ID, and their
// association. The row is written before any call to Amazon EC2 and each
// result is recorded as it returns, so a crash leaves a row or a tagged
// address the reconciler finds; a failure undoes the calls before it and
// deletes the row.
func Allocate(ctx context.Context, pool *pgxpool.Pool, cloud Cloud, poolID pgtype.UUID, now time.Time) (store.Ip, error) {
	eni, err := cloud.NetworkInterface(ctx)
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: network interface: %w", err)
	}
	q := store.New(pool)
	row, err := q.InsertPendingIP(ctx, store.InsertPendingIPParams{PoolID: poolID, NetworkInterfaceID: eni})
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: record address: %w", err)
	}
	bg := context.WithoutCancel(ctx)
	var undo []func()
	fail := func(step string, err error) (store.Ip, error) {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
		_ = q.DeleteIP(bg, row.ID)
		return store.Ip{}, fmt.Errorf("ips: %s: %w", step, err)
	}
	private, err := cloud.AssignPrivateAddress(ctx, eni)
	if err != nil {
		return fail("assign private address", err)
	}
	undo = append(undo, func() { _ = cloud.UnassignPrivateAddress(bg, eni, private) })
	if err := q.SetIPPrivate(ctx, store.SetIPPrivateParams{ID: row.ID, PrivateAddress: &private}); err != nil {
		return fail("record private address "+private, err)
	}
	allocation, public, err := cloud.AllocateAddress(ctx, row.ID.String())
	if err != nil {
		return fail("allocate address", err)
	}
	undo = append(undo, func() { _ = cloud.ReleaseAddress(bg, allocation) })
	if err := q.SetIPAllocation(ctx, store.SetIPAllocationParams{ID: row.ID, AllocationID: &allocation, PublicAddress: &public}); err != nil {
		return fail("record allocation "+allocation, err)
	}
	association, err := cloud.AssociateAddress(ctx, allocation, eni, private)
	if err != nil {
		return fail("associate address", err)
	}
	ip, err := q.SetIPAssociation(ctx, store.SetIPAssociationParams{ID: row.ID, AssociationID: &association, AllocatedAt: pgtype.Timestamptz{Time: now, Valid: true}})
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: record association %s of %s: %w", association, public, err)
	}
	return ip, nil
}

// Provisioner runs the steps of the addresses that provision.
type Provisioner struct {
	Pool     *pgxpool.Pool
	Cloud    Cloud
	Resolver Resolver
	Hostname string
	Log      *slog.Logger
	// Interval is how often it looks for due addresses; Retry is how long
	// a step waits before it tries again.
	Interval, Retry time.Duration
	Now             func() time.Time
}

// Run provisions due addresses until ctx is done.
func (p *Provisioner) Run(ctx context.Context) error {
	t := time.NewTicker(p.Interval)
	defer t.Stop()
	for {
		for {
			worked, err := p.Step(ctx)
			if err != nil {
				p.Log.WarnContext(ctx, "address provisioning failed", "error", err)
			}
			if !worked || err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Step runs the next step of one due address and reports whether it
// found one.
func (p *Provisioner) Step(ctx context.Context) (bool, error) {
	now := p.Now()
	worked := false
	err := pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		ip, err := q.ClaimProvisioningIP(ctx, pgtype.Timestamptz{Time: now, Valid: true})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		worked = true
		if !ip.ReverseDnsAt.Valid {
			return p.reverseDNS(ctx, q, ip, now)
		}
		return q.PostponeIP(ctx, store.PostponeIPParams{ID: ip.ID, LastError: nil, NextAttemptAt: pgtype.Timestamptz{Time: now.Add(time.Hour), Valid: true}})
	})
	return worked, err
}

// reverseDNS gives the address its own name and makes its reverse DNS
// that name, in three moves a retry resumes: name the address
// o<n>.<hostname>; once that name's A record is the address, ask Amazon
// EC2 for the reverse DNS; once EC2 no longer reports the change pending
// and DNS answers both ways (forward-confirmed reverse DNS), record it.
func (p *Provisioner) reverseDNS(ctx context.Context, q *store.Queries, ip store.Ip, now time.Time) error {
	later := func(msg string) error {
		return q.PostponeIP(ctx, store.PostponeIPParams{ID: ip.ID, LastError: &msg, NextAttemptAt: pgtype.Timestamptz{Time: now.Add(p.Retry), Valid: true}})
	}
	public, allocation := deref(ip.PublicAddress), deref(ip.AllocationID)
	name := deref(ip.Hostname)
	if name == "" {
		if p.Hostname == "" {
			return later(ErrNoHostname.Error())
		}
		name = HostnameOf(ip.Number, p.Hostname)
		if err := q.SetIPHostname(ctx, store.SetIPHostnameParams{ID: ip.ID, Hostname: &name}); err != nil {
			return err
		}
	}
	if !ip.PtrRequestedAt.Valid {
		addrs, err := p.Resolver.LookupHost(ctx, name)
		if err != nil || !slices.Contains(addrs, public) {
			return later(fmt.Sprintf("publish an A record %s -> %s; reverse DNS waits for it", name, public))
		}
		if err := p.Cloud.SetReverseDNS(ctx, allocation, name); err != nil {
			return later("set reverse DNS: " + err.Error())
		}
		return q.SetIPReverseDNSRequested(ctx, store.SetIPReverseDNSRequestedParams{
			ID: ip.ID, At: pgtype.Timestamptz{Time: now, Valid: true}, NextAttemptAt: pgtype.Timestamptz{Time: now.Add(p.Retry), Valid: true},
		})
	}
	_, pending, err := p.Cloud.ReverseDNS(ctx, allocation)
	if err != nil {
		return later("read reverse DNS: " + err.Error())
	}
	if pending {
		return later(fmt.Sprintf("Amazon EC2 is applying the reverse DNS %s -> %s", public, name))
	}
	names, err := p.Resolver.LookupAddr(ctx, public)
	if err != nil || !slices.ContainsFunc(names, func(n string) bool { return strings.TrimSuffix(n, ".") == name }) {
		return later(fmt.Sprintf("the reverse DNS of %s does not return %s yet", public, name))
	}
	addrs, err := p.Resolver.LookupHost(ctx, name)
	if err != nil || !slices.Contains(addrs, public) {
		return later(fmt.Sprintf("the A record %s no longer returns %s", name, public))
	}
	return q.SetIPReverseDNS(ctx, store.SetIPReverseDNSParams{ID: ip.ID, Ptr: &name, At: pgtype.Timestamptz{Time: now, Valid: true}})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
