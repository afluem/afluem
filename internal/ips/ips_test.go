package ips_test

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/ips/ipstest"
	"github.com/afluem/afluem/internal/nodes"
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

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestAllocate(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	id := defaultPool(t, q)
	cloud := ipstest.New()
	if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: "node-a", Interface: "eni-1"}); err != nil {
		t.Fatal(err)
	}
	ip, err := ips.Allocate(t.Context(), pool, cloud, id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if deref(ip.PublicAddress) == "" || deref(ip.PrivateAddress) == "" || ip.NetworkInterfaceID != "eni-1" || ip.State != "provisioning" || !ip.AllocatedAt.Valid || ip.AssociationID == nil {
		t.Fatalf("recorded %+v", ip)
	}
	if deref(ip.NodeID) != "node-a" {
		t.Fatalf("the address belongs to node %q, want node-a, the node on eni-1", deref(ip.NodeID))
	}
	if alloc := deref(ip.AllocationID); cloud.Allocated[alloc] != deref(ip.PublicAddress) || cloud.Tags[alloc] != ip.ID.String() || len(cloud.Private) != 1 {
		t.Errorf("cloud %+v", cloud)
	}

	cloud.Fail["associate"] = true
	if _, err := ips.Allocate(t.Context(), pool, cloud, id, time.Now()); err == nil {
		t.Fatal("an association failure allocated an address")
	}
	if len(cloud.Allocated) != 1 || len(cloud.Private) != 1 {
		t.Errorf("the failed allocation left %d Elastic IPs and %d private addresses, want 1 and 1", len(cloud.Allocated), len(cloud.Private))
	}
	all, _ := q.ListAllIPs(t.Context())
	if len(all) != 1 {
		t.Errorf("%d rows, want 1: the failed one is deleted", len(all))
	}
}

func TestReconcilerRepairsAndReportsDrift(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	id := defaultPool(t, q)
	cloud := ipstest.New()
	now := time.Now()
	if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: "node-a", Interface: "eni-1"}); err != nil {
		t.Fatal(err)
	}
	r := &ips.Reconciler{Pool: pool, Cloud: cloud, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	kept, err := ips.Allocate(t.Context(), pool, cloud, id, now)
	if err != nil {
		t.Fatal(err)
	}

	pending, err := q.InsertPendingIP(t.Context(), store.InsertPendingIPParams{PoolID: id, NetworkInterfaceID: "eni-1"})
	if err != nil {
		t.Fatal(err)
	}
	private, _ := cloud.AssignPrivateAddress(t.Context(), "eni-1")
	if err := q.SetIPPrivate(t.Context(), store.SetIPPrivateParams{ID: pending.ID, PrivateAddress: &private}); err != nil {
		t.Fatal(err)
	}
	crashed, crashedPublic, _ := cloud.AllocateAddress(t.Context(), pending.ID.String())
	if _, err := cloud.AssociateAddress(t.Context(), crashed, "eni-1", private); err != nil {
		t.Fatal(err)
	}
	orphan, orphanPublic, _ := cloud.AllocateAddress(t.Context(), "00000000-0000-0000-0000-000000000000")
	strayPrivate, _ := cloud.AssignPrivateAddress(t.Context(), "eni-1")

	if err := r.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	repaired, err := q.GetIPByAddress(t.Context(), &crashedPublic)
	if err != nil || deref(repaired.AllocationID) != crashed || !repaired.AllocatedAt.Valid {
		t.Fatalf("the crashed allocation was not recorded from its tag: %+v %v", repaired, err)
	}
	drift := func() map[string]string {
		rows, err := q.ListIPDrift(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, d := range rows {
			out[d.Kind] = d.Address
		}
		return out
	}
	if got := drift(); len(got) != 2 || got[ips.DriftOrphan] != orphanPublic || got[ips.DriftOrphanPrivate] != strayPrivate {
		t.Fatalf("drift %v, want the orphan %s and the stray %s", got, orphanPublic, strayPrivate)
	}

	delete(cloud.Associated, deref(kept.AllocationID))
	_ = cloud.ReleaseAddress(t.Context(), orphan)
	_ = cloud.UnassignPrivateAddress(t.Context(), "eni-1", strayPrivate)
	_ = cloud.ReleaseAddress(t.Context(), crashed)
	if err := r.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := drift(); len(got) != 2 || got[ips.DriftAssociationLost] != deref(kept.PublicAddress) || got[ips.DriftMissing] != crashedPublic {
		t.Fatalf("drift %v, want the lost association of %s and the missing %s", got, deref(kept.PublicAddress), crashedPublic)
	}
	if len(cloud.Allocated) != 1 {
		t.Errorf("the reconciler released something: %v", cloud.Allocated)
	}

	stale, err := q.InsertPendingIP(t.Context(), store.InsertPendingIPParams{PoolID: id, NetworkInterfaceID: "eni-1"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	if err := r.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, _ := q.ListAllIPs(t.Context())
	for _, row := range rows {
		if row.ID == stale.ID {
			t.Error("a row that never got an Elastic IP survived 15 minutes")
		}
	}
}

func TestProvisionerNamesTheAddressAndConfirmsItsReverseDNS(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	cloud := ipstest.New()
	ip, err := ips.Allocate(t.Context(), pool, cloud, defaultPool(t, q), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	public, allocation := deref(ip.PublicAddress), deref(ip.AllocationID)
	name := ips.HostnameOf(ip.Number, "mail.example.com")
	now := time.Now()
	resolver := ipstest.Resolver{}
	p := &ips.Provisioner{Pool: pool, Cloud: cloud, Resolver: resolver, Hostname: "mail.example.com",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Retry: time.Minute, Now: func() time.Time { return now }}
	step := func() store.Ip {
		t.Helper()
		now = now.Add(2 * time.Minute)
		if worked, err := p.Step(t.Context()); !worked || err != nil {
			t.Fatalf("step: %v %v", worked, err)
		}
		got, err := q.GetIPByAddress(t.Context(), &public)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	waits := func(got store.Ip, want string) {
		t.Helper()
		if got.ReverseDnsAt.Valid || deref(got.LastError) != want {
			t.Fatalf("waits for %q, got %q (%+v)", want, deref(got.LastError), got)
		}
	}

	if got := step(); !got.BlocklistsAt.Valid {
		t.Fatalf("an address no list knows did not pass the blocklists: %+v", got)
	}
	got := step()
	waits(got, "publish an A record "+name+" -> "+public+"; reverse DNS waits for it")
	if deref(got.Hostname) != name || got.PtrRequestedAt.Valid {
		t.Fatalf("named %q, requested %v", deref(got.Hostname), got.PtrRequestedAt)
	}
	if worked, _ := p.Step(t.Context()); worked {
		t.Fatal("a postponed address ran again before its retry")
	}

	resolver[name] = []string{public}
	cloud.Pending[allocation] = true
	got = step()
	if !got.PtrRequestedAt.Valid || cloud.Reverse[allocation] != name || got.ReverseDnsAt.Valid {
		t.Fatalf("after the A record: %+v, cloud %v", got, cloud.Reverse)
	}
	waits(step(), "Amazon EC2 is applying the reverse DNS "+public+" -> "+name)

	delete(cloud.Pending, allocation)
	waits(step(), "the reverse DNS of "+public+" does not return "+name+" yet")

	resolver[public] = []string{name + "."}
	got = step()
	if !got.ReverseDnsAt.Valid || deref(got.Ptr) != name || got.LastError != nil {
		t.Fatalf("confirmed: %+v", got)
	}

	unnamed := &ips.Provisioner{Pool: pool, Cloud: cloud, Resolver: resolver, Log: p.Log, Retry: time.Minute, Now: func() time.Time { return now }}
	other, _ := ips.Allocate(t.Context(), pool, cloud, defaultPool(t, q), now)
	for range 3 {
		now = now.Add(2 * time.Minute)
		if _, err := unnamed.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	got, _ = q.GetIPByAddress(t.Context(), other.PublicAddress)
	if deref(got.LastError) != ips.ErrNoHostname.Error() || got.Hostname != nil {
		t.Errorf("without a hostname: %+v", got)
	}
}

func TestBlocklistsRunBeforeReverseDNSAndAListedAddressIsReplaced(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	cloud := ipstest.New()
	ip, err := ips.Allocate(t.Context(), pool, cloud, defaultPool(t, q), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	public := deref(ip.PublicAddress)
	octets := strings.Split(public, ".")
	reversed := octets[3] + "." + octets[2] + "." + octets[1] + "." + octets[0]
	zones := ips.Zones("secret-key")
	if zones[0].Name != "zen.spamhaus.org" || zones[0].Query != "secret-key.zen.dq.spamhaus.net" || len(ips.Zones("")) != 3 {
		t.Fatalf("zones %+v", zones)
	}
	resolver := ipstest.Resolver{reversed + ".secret-key.zen.dq.spamhaus.net": {"127.255.255.254"}}
	current := public
	now := time.Now()
	p := &ips.Provisioner{Pool: pool, Cloud: cloud, Resolver: resolver, Hostname: "mail.example.com", Zones: zones,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Retry: time.Minute, Now: func() time.Time { return now }}
	step := func() store.Ip {
		t.Helper()
		now = now.Add(2 * time.Hour)
		if _, err := p.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		got, _ := q.GetIPByAddress(t.Context(), &current)
		return got
	}

	got := step()
	if got.BlocklistsAt.Valid || deref(got.LastError) != "no usable answer from zen.spamhaus.org; asking again" {
		t.Fatalf("a Spamhaus error code: %+v", got)
	}
	resolver[reversed+".secret-key.zen.dq.spamhaus.net"] = []string{"127.0.0.2"}
	got = step()
	if got.BlocklistsAt.Valid || got.PtrRequestedAt.Valid || deref(got.LastError) != public+" is listed on zen.spamhaus.org (127.0.0.2); replace it while its reverse DNS is not set" {
		t.Fatalf("a listed address: %+v", got)
	}
	lists, _ := q.ListIPBlocklists(t.Context(), got.ID)
	if len(lists) != 4 || !lists[3].Listed || lists[3].Zone != "zen.spamhaus.org" {
		t.Fatalf("stored lists %+v", lists)
	}

	fresh, err := ips.Replace(t.Context(), pool, cloud, public, now)
	if err != nil {
		t.Fatal(err)
	}
	if deref(fresh.PublicAddress) == public || cloud.Allocated[deref(ip.AllocationID)] != "" || len(cloud.Allocated) != 1 || len(cloud.Private) != 1 {
		t.Fatalf("replace left %+v, cloud %+v", fresh, cloud)
	}
	if _, err := q.GetIPByAddress(t.Context(), &public); err == nil {
		t.Error("the replaced address is still recorded")
	}

	newPublic := deref(fresh.PublicAddress)
	current = newPublic
	got = step()
	if !got.BlocklistsAt.Valid {
		t.Fatalf("a clean address did not pass: %+v", got)
	}
	resolver[ips.HostnameOf(got.Number, "mail.example.com")] = []string{newPublic}
	step()
	if _, err := ips.Replace(t.Context(), pool, cloud, newPublic, now); !errors.Is(err, ips.ErrHasReverseDNS) {
		t.Fatalf("an address with reverse DNS requested was replaced: %v", err)
	}
}

func TestAdoptRecordsATaggedAddressAndNeverReleasesIt(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	id := defaultPool(t, q)
	cloud := ipstest.New()
	now := time.Now()

	warmed := cloud.Foreign("198.51.100.20", true)
	cloud.Reverse[warmed] = "mta7.example.org"
	private, _ := cloud.AssignPrivateAddress(t.Context(), "eni-1")
	if _, err := cloud.AssociateAddress(t.Context(), warmed, "eni-1", private); err != nil {
		t.Fatal(err)
	}
	loose := cloud.Foreign("198.51.100.21", true)
	untagged := cloud.Foreign("198.51.100.22", false)
	elsewhere := cloud.Foreign("198.51.100.23", true)
	cloud.Elsewhere[elsewhere] = "eni-other"

	found, err := ips.Discover(t.Context(), pool, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 4 || found[0].Public != "198.51.100.20" || !found[0].Adoptable || found[2].Adoptable || found[3].Adoptable ||
		!strings.Contains(found[2].Reason, "create-tags --resources "+untagged) || !strings.Contains(found[3].Reason, "eni-other") {
		t.Fatalf("discovered %+v", found)
	}

	for alloc, want := range map[string]error{untagged: ips.ErrUntagged, elsewhere: ips.ErrElsewhere, "eipalloc-none": ips.ErrNoAddress} {
		if _, err := ips.Adopt(t.Context(), pool, cloud, id, alloc, false, now); !errors.Is(err, want) {
			t.Errorf("adopt %s: %v, want %v", alloc, err, want)
		}
	}

	ip, err := ips.Adopt(t.Context(), pool, cloud, id, warmed, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if !ip.Warmed || ip.ManagedBy != ips.ManagedExternal || deref(ip.PrivateAddress) != private || deref(ip.Hostname) != "mta7.example.org" || !ip.PtrRequestedAt.Valid ||
		deref(ip.AssociationID) != "eipassoc-"+warmed || len(cloud.Private) != 1 {
		t.Fatalf("adopted with its reverse DNS %+v", ip)
	}
	if _, err := ips.Adopt(t.Context(), pool, cloud, id, warmed, false, now); !errors.Is(err, ips.ErrRecorded) {
		t.Errorf("adopting twice: %v", err)
	}

	cloud.Fail["associate"] = true
	if _, err := ips.Adopt(t.Context(), pool, cloud, id, loose, false, now); err == nil {
		t.Fatal("a failed association adopted the address")
	}
	if _, ok := cloud.Allocated[loose]; !ok || len(cloud.Private) != 1 {
		t.Fatalf("the failed adoption released the Elastic IP or left a private address: %+v", cloud)
	}
	delete(cloud.Fail, "associate")
	fresh, err := ips.Adopt(t.Context(), pool, cloud, id, loose, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Warmed || fresh.Hostname != nil || fresh.PtrRequestedAt.Valid || cloud.Associated[loose] != deref(fresh.PrivateAddress) {
		t.Fatalf("adopted without reverse DNS %+v", fresh)
	}
	if _, err := ips.Replace(t.Context(), pool, cloud, "198.51.100.21", now); !errors.Is(err, ips.ErrAdopted) {
		t.Fatalf("replace of an adopted address: %v", err)
	}
	if _, ok := cloud.Allocated[loose]; !ok {
		t.Fatal("an adopted address was released")
	}

	r := &ips.Reconciler{Pool: pool, Cloud: cloud, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	cloud.Untagged[loose] = true
	if err := r.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	drift, _ := q.ListIPDrift(t.Context())
	kinds := map[string]string{}
	for _, d := range drift {
		kinds[d.Address] = d.Kind
	}
	if kinds["198.51.100.21"] != ips.DriftMissing || kinds["198.51.100.23"] != ips.DriftOrphan || kinds["198.51.100.22"] != "" || len(kinds) != 2 {
		t.Fatalf("drift %v: an adopted address that lost its tag, the tagged one elsewhere, and nothing for the untagged", kinds)
	}
}

func TestWarmupStartsOnceReadyAndEnds(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	ready := func(address string, warmed bool) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, blocklists_at, reverse_dns_at, hostname, warmed)
			SELECT id, 'eni-1', $1, '10.0.0.9', 'eipalloc-'||$1, 'eipassoc-'||$1, now(), now(), now(), 'o-'||$1||'.mail.example.com', $2 FROM ip_pools WHERE name = 'default'`, address, warmed); err != nil {
			t.Fatal(err)
		}
	}
	ready("198.51.100.30", false)
	ready("198.51.100.31", true)
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(47 * time.Hour)
	resolver := ipstest.Resolver{"_spf.mail.example.com": {"v=spf1 ip4:198.51.100.31 -all"}}
	p := &ips.Provisioner{Pool: pool, Cloud: ipstest.New(), Resolver: resolver, Hostname: "mail.example.com",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Retry: time.Minute,
		Warmup: ips.Warmup{50, 100}, Now: func() time.Time { return now }}
	state := func(address string) store.Ip {
		t.Helper()
		got, err := q.GetIPByAddress(t.Context(), &address)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for range 3 {
		if _, err := p.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := state("198.51.100.30"); got.State != "provisioning" || got.SpfAt.Valid ||
		deref(got.LastError) != "publish the TXT record _spf.mail.example.com: v=spf1 ip4:198.51.100.30 ip4:198.51.100.31 -all" {
		t.Fatalf("an address the SPF record leaves out: %q %+v", deref(got.LastError), got)
	}
	if got := state("198.51.100.31"); got.State != "active" || !got.SpfAt.Valid {
		t.Fatalf("a warmed address in the SPF record did not become active: %+v", got)
	}
	resolver["_spf.mail.example.com"] = []string{"google-site-verification=x", "v=spf1 ip4:198.51.100.0/24 -all"}
	now = now.Add(2 * time.Minute)
	for range 2 {
		if _, err := p.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := state("198.51.100.30"); got.State != "warming" || !got.WarmupStartedAt.Valid || !got.WarmupStartedAt.Time.Equal(now) {
		t.Fatalf("a ready address did not start its warm-up: %+v", got)
	}
	if got := state("198.51.100.31"); got.State != "active" {
		t.Fatalf("a warmed address did not skip the warm-up: %+v", got)
	}

	now = now.Add(2 * time.Hour)
	if _, err := p.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := state("198.51.100.30"); got.State != "warming" {
		t.Fatalf("the warm-up ended on its second day: %+v", got)
	}
	now = now.Add(24 * time.Hour)
	if _, err := p.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := state("198.51.100.30"); got.State != "active" {
		t.Fatalf("the warm-up did not end after its last day: %+v", got)
	}
}

func TestWarmupDaysAreUTCDays(t *testing.T) {
	w := ips.Warmup{50, 100, 500}
	start := time.Date(2026, 12, 2, 23, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		at    time.Time
		day   int
		limit int
		on    bool
	}{
		{start, 1, 50, true},
		{start.Add(31 * time.Minute), 2, 100, true},
		{time.Date(2026, 12, 4, 23, 59, 0, 0, time.UTC), 3, 500, true},
		{time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), 4, 0, false},
	} {
		day := w.Day(start, tc.at)
		limit, on := w.Limit(day)
		if day != tc.day || limit != tc.limit || on != tc.on {
			t.Errorf("%s: day %d limit %d %v, want %d %d %v", tc.at, day, limit, on, tc.day, tc.limit, tc.on)
		}
		if over := start.Before(w.EndsBefore(tc.at)); over != !tc.on {
			t.Errorf("%s: over %v, want %v", tc.at, over, !tc.on)
		}
	}
}

func TestFleetPicksTheLiveNodeWithFewestAddresses(t *testing.T) {
	pool := connectiontest.Database(t)
	q := store.New(pool)
	id := defaultPool(t, q)
	fleet := ips.Fleet{Cloud: ipstest.New(), Pool: pool}
	if _, err := fleet.NetworkInterface(t.Context()); !errors.Is(err, ips.ErrNoNode) {
		t.Fatalf("without a delivery node: %v, want ErrNoNode", err)
	}
	if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: "dev"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fleet.NetworkInterface(t.Context()); !errors.Is(err, ips.ErrNoNode) {
		t.Fatalf("with a node off EC2 only: %v, want ErrNoNode", err)
	}
	for _, eni := range []string{"eni-a", "eni-a", "eni-b"} {
		if _, err := q.InsertPendingIP(t.Context(), store.InsertPendingIPParams{PoolID: id, NetworkInterfaceID: eni}); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []nodes.Node{{ID: "node-a", Interface: "eni-a"}, {ID: "node-b", Interface: "eni-b"}} {
		if moved, err := nodes.See(t.Context(), pool, n); err != nil || moved == 0 {
			t.Fatalf("%s took %d addresses: %v", n.ID, moved, err)
		}
	}
	if eni, err := fleet.NetworkInterface(t.Context()); eni != "eni-b" || err != nil {
		t.Fatalf("picked %q %v, want eni-b, whose node owns 1 address against 2", eni, err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE mta_nodes SET seen_at = now() - interval '5 minutes' WHERE id = 'node-b'`); err != nil {
		t.Fatal(err)
	}
	if eni, err := fleet.NetworkInterface(t.Context()); eni != "eni-a" || err != nil {
		t.Fatalf("picked %q %v, want eni-a: node-b stopped beating", eni, err)
	}
	owners := map[string]int{}
	rows, _ := q.ListAllIPs(t.Context())
	for _, r := range rows {
		owners[deref(r.NodeID)]++
	}
	if owners["node-a"] != 2 || owners["node-b"] != 1 {
		t.Fatalf("owners %v", owners)
	}
}

func TestReconcilerCallsNothingWithoutAddressesOrNodes(t *testing.T) {
	pool := connectiontest.Database(t)
	cloud := ipstest.New()
	cloud.Fail["list"] = true
	r := &ips.Reconciler{Pool: pool, Cloud: cloud, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: time.Now}
	if err := r.Once(t.Context()); err != nil {
		t.Fatalf("an instance with no address and no delivery node on EC2 asked EC2: %v", err)
	}
	if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: "node-a", Interface: "eni-1"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Once(t.Context()); err == nil {
		t.Fatal("a delivery node on EC2 was not reconciled")
	}
}
