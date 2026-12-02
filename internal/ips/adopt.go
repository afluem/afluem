package ips

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Who may release an address: the instance, for one it allocated, or only
// its owner, for one it adopted.
const (
	ManagedAfluem   = "afluem"
	ManagedExternal = "external"
)

// Errors of Adopt and Replace.
var (
	ErrNoAddress = errors.New("ips: no Elastic IP with that allocation ID in the Region")
	ErrUntagged  = errors.New("ips: the Elastic IP is not tagged afluem=sending; tag it to adopt it")
	ErrRecorded  = errors.New("ips: a sending address already records that Elastic IP")
	ErrElsewhere = errors.New("ips: the Elastic IP is associated with another network interface; disassociate it first")
	ErrAdopted   = errors.New("ips: the address was adopted; only its owner releases it")
)

// Discovered is an Elastic IP of the Region that no sending address
// records.
type Discovered struct {
	Address
	Adoptable bool
	// Reason says why it cannot be adopted, when it cannot.
	Reason string
}

// Discover lists the Elastic IPs that no sending address records.
func Discover(ctx context.Context, pool *pgxpool.Pool, cloud Cloud) ([]Discovered, error) {
	eni, err := cloud.NetworkInterface(ctx)
	if err != nil {
		return nil, fmt.Errorf("ips: network interface: %w", err)
	}
	addrs, err := cloud.ListAddresses(ctx)
	if err != nil {
		return nil, fmt.Errorf("ips: list addresses: %w", err)
	}
	rows, err := store.New(pool).ListAllIPs(ctx)
	if err != nil {
		return nil, fmt.Errorf("ips: rows: %w", err)
	}
	recorded := map[string]bool{}
	for _, r := range rows {
		if r.AllocationID != nil {
			recorded[*r.AllocationID] = true
		}
	}
	var out []Discovered
	for _, a := range addrs {
		if recorded[a.AllocationID] {
			continue
		}
		d := Discovered{Address: a, Adoptable: true}
		switch {
		case !a.Tagged:
			d.Adoptable, d.Reason = false, fmt.Sprintf("Tag it afluem=sending to adopt it: aws ec2 create-tags --resources %s --tags Key=afluem,Value=sending", a.AllocationID)
		case a.Interface != "" && a.Interface != eni:
			d.Adoptable, d.Reason = false, fmt.Sprintf("It is associated with %s; disassociate it to adopt it here.", a.Interface)
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Discovered) int { return compareAddr(a.Public, b.Public) })
	return out, nil
}

// Adopt records an Elastic IP tagged afluem=sending that no sending
// address records, associates it with a new private address of the
// instance when it is not associated, and keeps the reverse DNS it has.
// A failure undoes the private address and the row; Adopt never releases
// the Elastic IP.
// A warmed address skips the warm-up once it is ready to send.
func Adopt(ctx context.Context, pool *pgxpool.Pool, cloud Cloud, poolID pgtype.UUID, allocationID string, warmed bool, now time.Time) (store.Ip, error) {
	eni, err := cloud.NetworkInterface(ctx)
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: network interface: %w", err)
	}
	addrs, err := cloud.ListAddresses(ctx)
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: list addresses: %w", err)
	}
	i := slices.IndexFunc(addrs, func(a Address) bool { return a.AllocationID == allocationID })
	if i < 0 {
		return store.Ip{}, ErrNoAddress
	}
	a := addrs[i]
	switch {
	case !a.Tagged:
		return store.Ip{}, ErrUntagged
	case a.Interface != "" && a.Interface != eni:
		return store.Ip{}, ErrElsewhere
	}
	q := store.New(pool)
	if _, err := q.GetIPByAllocation(ctx, &allocationID); err == nil {
		return store.Ip{}, ErrRecorded
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return store.Ip{}, err
	}
	ptr, _, err := cloud.ReverseDNS(ctx, allocationID)
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: read reverse DNS: %w", err)
	}

	row, err := q.InsertAdoptedIP(ctx, store.InsertAdoptedIPParams{PoolID: poolID, NetworkInterfaceID: eni, AllocationID: &a.AllocationID, PublicAddress: &a.Public, Warmed: warmed})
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
	private, association := a.Private, a.AssociationID
	if association == "" {
		if private, err = cloud.AssignPrivateAddress(ctx, eni); err != nil {
			return fail("assign private address", err)
		}
		undo = append(undo, func() { _ = cloud.UnassignPrivateAddress(bg, eni, private) })
	}
	if err := q.SetIPPrivate(ctx, store.SetIPPrivateParams{ID: row.ID, PrivateAddress: &private}); err != nil {
		return fail("record private address "+private, err)
	}
	if association == "" {
		if association, err = cloud.AssociateAddress(ctx, allocationID, eni, private); err != nil {
			return fail("associate address", err)
		}
	}
	if ptr != "" {
		if err := q.SetIPAdoptedReverseDNS(ctx, store.SetIPAdoptedReverseDNSParams{ID: row.ID, Hostname: &ptr, At: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
			return fail("record reverse DNS "+ptr, err)
		}
	}
	ip, err := q.SetIPAssociation(ctx, store.SetIPAssociationParams{ID: row.ID, AssociationID: &association, AllocatedAt: pgtype.Timestamptz{Time: now, Valid: true}})
	if err != nil {
		return store.Ip{}, fmt.Errorf("ips: record association %s of %s: %w", association, a.Public, err)
	}
	return ip, nil
}

func compareAddr(a, b string) int {
	x, errX := netip.ParseAddr(a)
	y, errY := netip.ParseAddr(b)
	if errX != nil || errY != nil {
		return strings.Compare(a, b)
	}
	return x.Compare(y)
}
