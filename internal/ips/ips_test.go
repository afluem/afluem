package ips_test

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/ips/ipstest"
	"github.com/afluem/afluem/internal/store"
)

func defaultPool(t *testing.T, q *store.Queries) pgtype.UUID {
	t.Helper()
	pools, err := q.ListIPPools(t.Context())
	if err != nil || len(pools) != 1 || pools[0].Name != "default" {
		t.Fatalf("pools %v, %v", pools, err)
	}
	return pools[0].ID
}

func TestAllocate(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	id := defaultPool(t, q)
	cloud := ipstest.New()
	ip, err := ips.Allocate(t.Context(), pool, cloud, id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if ip.PublicAddress == "" || ip.PrivateAddress == "" || ip.NetworkInterfaceID != "eni-1" || ip.State != "provisioning" || !ip.AllocatedAt.Valid {
		t.Fatalf("recorded %+v", ip)
	}
	if cloud.Allocated[ip.AllocationID] != ip.PublicAddress || len(cloud.Private) != 1 {
		t.Errorf("cloud %+v", cloud)
	}

	cloud.Fail["associate"] = true
	if _, err := ips.Allocate(t.Context(), pool, cloud, id, time.Now()); err == nil {
		t.Fatal("an association failure allocated an address")
	}
	if len(cloud.Allocated) != 1 || len(cloud.Private) != 1 {
		t.Errorf("the failed allocation left %d Elastic IPs and %d private addresses, want 1 and 1", len(cloud.Allocated), len(cloud.Private))
	}
	all, _ := q.ListIPs(t.Context())
	if len(all) != 1 {
		t.Errorf("%d addresses recorded, want 1", len(all))
	}
}

func TestProvisionerSetsReverseDNSOnceTheARecordNamesTheAddress(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	cloud := ipstest.New()
	ip, err := ips.Allocate(t.Context(), pool, cloud, defaultPool(t, q), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	resolver := ipstest.Resolver{}
	p := &ips.Provisioner{Pool: pool, Cloud: cloud, Resolver: resolver, Hostname: "mail.example.com",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Interval: time.Second, Retry: time.Minute, Now: func() time.Time { return now }}

	if worked, err := p.Step(t.Context()); !worked || err != nil {
		t.Fatalf("step: %v %v", worked, err)
	}
	got, _ := q.GetIPByAddress(t.Context(), ip.PublicAddress)
	if got.ReverseDnsAt.Valid || got.LastError == nil || *got.LastError != "publish an A record mail.example.com -> "+ip.PublicAddress+"; reverse DNS waits for it" {
		t.Fatalf("without the A record: %+v", got)
	}
	if worked, _ := p.Step(t.Context()); worked {
		t.Fatal("a postponed address ran again before its retry")
	}

	resolver["mail.example.com"] = []string{"198.51.100.7", ip.PublicAddress}
	now = now.Add(2 * time.Minute)
	if worked, err := p.Step(t.Context()); !worked || err != nil {
		t.Fatalf("step: %v %v", worked, err)
	}
	got, _ = q.GetIPByAddress(t.Context(), ip.PublicAddress)
	if !got.ReverseDnsAt.Valid || got.Ptr == nil || *got.Ptr != "mail.example.com" || got.LastError != nil || cloud.Reverse[ip.AllocationID] != "mail.example.com" {
		t.Errorf("after the A record: %+v, cloud %v", got, cloud.Reverse)
	}

	unnamed := &ips.Provisioner{Pool: pool, Cloud: cloud, Resolver: resolver, Log: p.Log, Interval: time.Second, Retry: time.Minute, Now: func() time.Time { return now }}
	other, _ := ips.Allocate(t.Context(), pool, cloud, defaultPool(t, q), now)
	if _, err := unnamed.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, _ = q.GetIPByAddress(t.Context(), other.PublicAddress)
	if got.LastError == nil || *got.LastError != ips.ErrNoHostname.Error() {
		t.Errorf("without a hostname: %+v", got)
	}
}
