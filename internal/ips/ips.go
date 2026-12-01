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
	// AllocateAddress allocates an Elastic IP.
	AllocateAddress(ctx context.Context) (allocationID, address string, err error)
	// ReleaseAddress releases an Elastic IP.
	ReleaseAddress(ctx context.Context, allocationID string) error
	// AssociateAddress associates an Elastic IP with a private address.
	AssociateAddress(ctx context.Context, allocationID, eni, private string) (string, error)
	// SetReverseDNS sets the reverse DNS of an Elastic IP.
	SetReverseDNS(ctx context.Context, allocationID, name string) error
}

// Resolver looks names up in DNS.
type Resolver interface {
	LookupHost(ctx context.Context, name string) ([]string, error)
}

// ErrNoHostname means AFLUEM_HOSTNAME is not set, so an address cannot
// get its reverse DNS.
var ErrNoHostname = errors.New("ips: AFLUEM_HOSTNAME is not set")

// Allocate gives the pool a new address: a private address on the
// instance's interface, an Elastic IP, and their association. A failure
// undoes what was done before it, so no address is left unrecorded.
func Allocate(ctx context.Context, pool *pgxpool.Pool, cloud Cloud, poolID pgtype.UUID, now time.Time) (store.Ip, error) {
	eni, err := cloud.NetworkInterface(ctx)
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: network interface: %w", err)
	}
	private, err := cloud.AssignPrivateAddress(ctx, eni)
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: assign private address: %w", err)
	}
	undo := func() { _ = cloud.UnassignPrivateAddress(context.WithoutCancel(ctx), eni, private) }
	allocation, public, err := cloud.AllocateAddress(ctx)
	if err != nil {
		undo()
		return store.Ip{}, fmt.Errorf("ips: allocate address: %w", err)
	}
	release := func() { _ = cloud.ReleaseAddress(context.WithoutCancel(ctx), allocation) }
	association, err := cloud.AssociateAddress(ctx, allocation, eni, private)
	if err != nil {
		release()
		undo()
		return store.Ip{}, fmt.Errorf("ips: associate address: %w", err)
	}
	ip, err := store.New(pool).InsertIP(ctx, store.InsertIPParams{
		PoolID: poolID, PublicAddress: public, PrivateAddress: private, NetworkInterfaceID: eni,
		AllocationID: allocation, AssociationID: association, AllocatedAt: pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: record address %s (allocation %s, private %s on %s): %w", public, allocation, private, eni, err)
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

// reverseDNS sets the PTR of the address to the hostname once the
// hostname's A record names the address, as Amazon EC2 requires.
func (p *Provisioner) reverseDNS(ctx context.Context, q *store.Queries, ip store.Ip, now time.Time) error {
	later := func(msg string) error {
		return q.PostponeIP(ctx, store.PostponeIPParams{ID: ip.ID, LastError: &msg, NextAttemptAt: pgtype.Timestamptz{Time: now.Add(p.Retry), Valid: true}})
	}
	if p.Hostname == "" {
		return later(ErrNoHostname.Error())
	}
	addrs, err := p.Resolver.LookupHost(ctx, p.Hostname)
	if err != nil || !slices.Contains(addrs, ip.PublicAddress) {
		return later(fmt.Sprintf("publish an A record %s -> %s; reverse DNS waits for it", p.Hostname, ip.PublicAddress))
	}
	if err := p.Cloud.SetReverseDNS(ctx, ip.AllocationID, p.Hostname); err != nil {
		return later("set reverse DNS: " + err.Error())
	}
	host := p.Hostname
	return q.SetIPReverseDNS(ctx, store.SetIPReverseDNSParams{ID: ip.ID, Ptr: &host, At: pgtype.Timestamptz{Time: now, Valid: true}})
}
