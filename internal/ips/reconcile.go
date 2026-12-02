package ips

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Kinds of drift between Amazon EC2 and the instance's records.
const (
	DriftOrphan          = "orphan"
	DriftMissing         = "missing"
	DriftAssociationLost = "association_lost"
	DriftOrphanPrivate   = "orphan_private"
)

// stalePending is how long a row may wait without an Elastic IP before
// the reconciler drops it: Allocate runs in one request, so a row that old
// was left by a crash.
const stalePending = 15 * time.Minute

// Reconciler compares the Elastic IPs tagged afluem=sending and the
// secondary private addresses of the instance's interface with the rows
// of ips. It repairs a row whose allocation a crash left unrecorded when
// the Elastic IP carries the row's ID, drops rows that never got an
// Elastic IP, and records the rest as drift for the findings. It never
// releases or unassigns anything.
type Reconciler struct {
	Pool     *pgxpool.Pool
	Cloud    Cloud
	Log      *slog.Logger
	Interval time.Duration
	Now      func() time.Time
}

// Run reconciles until ctx is done.
func (r *Reconciler) Run(ctx context.Context) error {
	t := time.NewTicker(r.Interval)
	defer t.Stop()
	for {
		if err := r.Once(ctx); err != nil {
			r.Log.WarnContext(ctx, "address reconciliation failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Once reconciles one time.
func (r *Reconciler) Once(ctx context.Context) error {
	now := r.Now()
	q := store.New(r.Pool)
	addrs, err := r.Cloud.ListAddresses(ctx)
	if err != nil {
		return fmt.Errorf("ips: list addresses: %w", err)
	}
	eni, err := r.Cloud.NetworkInterface(ctx)
	if err != nil {
		return fmt.Errorf("ips: network interface: %w", err)
	}
	privates, err := r.Cloud.PrivateAddresses(ctx, eni)
	if err != nil {
		return fmt.Errorf("ips: private addresses: %w", err)
	}
	rows, err := q.ListAllIPs(ctx)
	if err != nil {
		return fmt.Errorf("ips: rows: %w", err)
	}

	byAllocation := map[string]store.Ip{}
	byID := map[string]store.Ip{}
	for _, row := range rows {
		byID[row.ID.String()] = row
		if row.AllocationID != nil {
			byAllocation[*row.AllocationID] = row
		}
	}
	type drift struct{ kind, address, detail string }
	var found []drift
	seen := map[string]bool{}
	owned := map[string]bool{}
	for _, row := range rows {
		if row.PrivateAddress != nil {
			owned[*row.PrivateAddress] = true
		}
	}

	for _, a := range addrs {
		if !a.Tagged {
			if row, ok := byAllocation[a.AllocationID]; ok && row.ManagedBy == ManagedExternal {
				seen[a.AllocationID] = true
				found = append(found, drift{DriftMissing, a.Public, fmt.Sprintf(
					"%s (%s) lost its afluem=sending tag; the instance cannot associate it or set its reverse DNS until it is tagged again.", a.Public, a.AllocationID)})
			}
			continue
		}
		seen[a.AllocationID] = true
		if a.Private != "" {
			owned[a.Private] = true
		}
		row, ok := byAllocation[a.AllocationID]
		if !ok {
			if pending, ok := byID[a.IPID]; ok && pending.AllocationID == nil {
				if err := r.repair(ctx, q, pending, a, now); err != nil {
					return err
				}
				continue
			}
			found = append(found, drift{DriftOrphan, a.Public, fmt.Sprintf(
				"Elastic IP %s (%s) is tagged afluem=sending but no sending address records it; adopt or release it.", a.Public, a.AllocationID)})
			continue
		}
		if row.AssociationID == nil && row.CreatedAt.Time.Before(now.Add(-stalePending)) {
			found = append(found, drift{DriftAssociationLost, a.Public, fmt.Sprintf(
				"%s was allocated but never associated with %s on %s; mail from it cannot leave.", a.Public, deref(row.PrivateAddress), row.NetworkInterfaceID)})
			continue
		}
		if row.AssociationID != nil && (a.AssociationID == "" || a.Private != deref(row.PrivateAddress)) {
			found = append(found, drift{DriftAssociationLost, a.Public, fmt.Sprintf(
				"%s is no longer associated with %s on %s; mail from it cannot leave.", a.Public, deref(row.PrivateAddress), row.NetworkInterfaceID)})
		}
	}
	for _, row := range rows {
		switch {
		case row.AllocationID != nil && !seen[*row.AllocationID]:
			found = append(found, drift{DriftMissing, deref(row.PublicAddress), fmt.Sprintf(
				"%s (%s) is gone from Amazon EC2 or lost its afluem=sending tag.", deref(row.PublicAddress), *row.AllocationID)})
		case row.AllocationID == nil && row.CreatedAt.Time.Before(now.Add(-stalePending)):
			if err := q.DeleteIP(ctx, row.ID); err != nil {
				return fmt.Errorf("ips: drop stale row: %w", err)
			}
			if row.PrivateAddress != nil {
				owned[*row.PrivateAddress] = false
			}
		}
	}
	for _, p := range privates {
		if !owned[p] {
			found = append(found, drift{DriftOrphanPrivate, p, fmt.Sprintf(
				"%s is a secondary private address of %s that no sending address uses; unassign it or add an Elastic IP to it.", p, eni)})
		}
	}

	keep := make([]string, 0, len(found))
	for _, d := range found {
		keep = append(keep, d.kind+" "+d.address)
		if err := q.UpsertIPDrift(ctx, store.UpsertIPDriftParams{Kind: d.kind, Address: d.address, Detail: d.detail, Since: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
			return fmt.Errorf("ips: record drift: %w", err)
		}
	}
	slices.Sort(keep)
	if err := q.ClearIPDrift(ctx, keep); err != nil {
		return fmt.Errorf("ips: clear drift: %w", err)
	}
	return nil
}

// repair records the Elastic IP a crash left out of its row, and its
// association when it is with the row's private address.
func (r *Reconciler) repair(ctx context.Context, q *store.Queries, row store.Ip, a Address, now time.Time) error {
	if err := q.SetIPAllocation(ctx, store.SetIPAllocationParams{ID: row.ID, AllocationID: &a.AllocationID, PublicAddress: &a.Public}); err != nil {
		return fmt.Errorf("ips: repair allocation: %w", err)
	}
	if a.AssociationID != "" && a.Private == deref(row.PrivateAddress) {
		if _, err := q.SetIPAssociation(ctx, store.SetIPAssociationParams{ID: row.ID, AssociationID: &a.AssociationID, AllocatedAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
			return fmt.Errorf("ips: repair association: %w", err)
		}
	}
	r.Log.InfoContext(ctx, "address recorded from its tag", "address", a.Public, "allocation", a.AllocationID)
	return nil
}
