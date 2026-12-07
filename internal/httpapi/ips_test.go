package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/store"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/ips/ipstest"
	"github.com/afluem/afluem/internal/nodes"
)

func TestIPs(t *testing.T) {
	pool := connectiontest.Database(t)
	cloud := ipstest.New()
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", IPs: cloud, Warmup: ips.Warmup{50, 100}}), pool: pool}

	var pools IpPoolList
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	if len(pools.Data) != 1 || pools.Data[0].Name != "default" || len(pools.Data[0].Ips) != 0 || pools.Data[0].Sources == nil {
		t.Fatalf("pools %+v", pools.Data)
	}
	id := pools.Data[0].Name

	var added IpAddress
	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusCreated, &added)
	if added.State != IpStateProvisioning || added.PtrState != IpPtrStateMissing || added.Provisioning == nil || len(*added.Provisioning) != 5 {
		t.Fatalf("added %+v", added)
	}
	steps := *added.Provisioning
	if steps[0].Step != IpProvisioningStepStepAllocate || steps[0].State != IpProvisioningStepStateDone || steps[0].FinishedAt == nil ||
		steps[1].State != IpProvisioningStepStateRunning || steps[2].State != IpProvisioningStepStatePending {
		t.Errorf("steps %+v", steps)
	}

	var detail IpDetail
	a.do(http.MethodGet, "/v1/ips/"+added.Address, "", http.StatusOK, &detail)
	if detail.IpPool != "default" || detail.Helo != "mail.example.com" || detail.Mailboxes == nil || detail.Blocklists == nil {
		t.Fatalf("detail %+v", detail)
	}
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	if len(pools.Data[0].Ips) != 1 || pools.Data[0].Ips[0].Address != added.Address {
		t.Errorf("pool after add %+v", pools.Data[0].Ips)
	}

	if detail.Helo != "mail.example.com" {
		t.Errorf("an address without a name says HELO %q, want the instance's hostname", detail.Helo)
	}

	var spare, replaced IpAddress
	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusCreated, &spare)
	a.do(http.MethodPost, "/v1/ips/"+spare.Address+"/replace", "", http.StatusCreated, &replaced)
	if replaced.Address == spare.Address || replaced.State != IpStateProvisioning {
		t.Fatalf("replaced %+v", replaced)
	}
	a.do(http.MethodGet, "/v1/ips/"+spare.Address, "", http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/ips/198.51.100.9/replace", "", http.StatusNotFound, nil)

	name := ""
	resolver := ipstest.Resolver{"_spf.mail.example.com": {"v=spf1 ip4:" + added.Address + " -all"}}
	p := &ips.Provisioner{Pool: pool, Cloud: cloud, Resolver: resolver, Hostname: "mail.example.com",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Retry: time.Nanosecond, Warmup: ips.Warmup{50, 100}, Now: time.Now}
	for range 20 {
		if _, err := p.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		a.do(http.MethodGet, "/v1/ips/"+added.Address, "", http.StatusOK, &detail)
		name = detail.Helo
		resolver[name] = []string{added.Address}
		resolver[added.Address] = []string{name}
		time.Sleep(time.Millisecond)
	}
	var done IpDetail
	a.do(http.MethodGet, "/v1/ips/"+added.Address, "", http.StatusOK, &done)
	if done.Helo == "mail.example.com" || done.PtrState != IpPtrStateMatches || done.Ptr == nil || *done.Ptr != done.Helo ||
		done.State != IpStateWarming || done.Provisioning != nil || len(done.Blocklists) != 0 {
		t.Fatalf("after the reverse DNS: %+v", done)
	}
	if w := done.Warmup; w == nil || w.Day != 1 || w.Days != 2 || w.DailyLimit != 50 {
		t.Fatalf("warm-up %+v", done.Warmup)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ip_sends (ip_id, hour, sent) SELECT id, date_trunc('hour', now()), 7 FROM ips WHERE public_address = $1`, added.Address); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	for _, ip := range pools.Data[0].Ips {
		if ip.Address == added.Address && (ip.Sent24h != 7 || ip.Warmup == nil || ip.Warmup.DailyLimit != 50) {
			t.Errorf("listed warming address %+v", ip)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ip_rollups (ip_id, hour, mailbox, delivered, deferred, returned)
		SELECT id, date_trunc('hour', now()), m, d, f, r FROM ips, (VALUES ('gmail', 8, 2, 0), ('other', 0, 0, 1)) v(m, d, f, r) WHERE public_address = $1
		UNION ALL SELECT id, date_trunc('hour', now()) - interval '2 days', 'gmail', 50, 50, 0 FROM ips WHERE public_address = $1`, added.Address); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/ips/"+added.Address, "", http.StatusOK, &done)
	if done.Sent24h != 7 || done.DeferredRate24h == nil || *done.DeferredRate24h != float32(2.0/11.0) {
		t.Errorf("detail sent_24h %d, deferred rate %v", done.Sent24h, done.DeferredRate24h)
	}
	if len(done.Mailboxes) != 2 || done.Mailboxes[0].Mailbox.Id != "gmail" || done.Mailboxes[0].Delivered != 8 || done.Mailboxes[0].Deferred != 2 ||
		done.Mailboxes[1].Mailbox.Id != "other" || done.Mailboxes[1].Returned != 1 {
		t.Errorf("mailboxes %+v", done.Mailboxes)
	}
	if done.WarmupDays == nil || len(*done.WarmupDays) != 1 || (*done.WarmupDays)[0].Day != 1 || (*done.WarmupDays)[0].DailyLimit != 50 ||
		(*done.WarmupDays)[0].Sent != 7 || (*done.WarmupDays)[0].Date.Format(time.DateOnly) != time.Now().UTC().Format(time.DateOnly) {
		t.Errorf("warm-up days %+v", done.WarmupDays)
	}
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	for _, ip := range pools.Data[0].Ips {
		if ip.Address == added.Address && (ip.DeferredRate24h == nil || *ip.DeferredRate24h != float32(2.0/11.0)) {
			t.Errorf("listed deferred rate %v", ip.DeferredRate24h)
		}
	}

	a.do(http.MethodPost, "/v1/ips/"+added.Address+"/replace", "", http.StatusConflict, nil)

	var waiting IpDetail
	a.do(http.MethodGet, "/v1/ips/"+replaced.Address, "", http.StatusOK, &waiting)
	if st := (*waiting.Provisioning)[2]; st.State != IpProvisioningStepStateRunning || st.Detail == nil ||
		*st.Detail != "publish an A record "+waiting.Helo+" -> "+replaced.Address+"; reverse DNS waits for it" {
		t.Errorf("the waiting step does not say what to publish: %+v", st)
	}

	var fresh IpAddress
	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusCreated, &fresh)
	other := &ips.Provisioner{Pool: pool, Cloud: cloud, Resolver: resolver, Zones: []ips.Zone{{Name: "bl.example", Query: "bl.example"}},
		Log: p.Log, Retry: time.Hour, Now: func() time.Time { return time.Now().Add(time.Minute) }}
	for range 3 {
		if _, err := other.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var checked IpDetail
	a.do(http.MethodGet, "/v1/ips/"+fresh.Address, "", http.StatusOK, &checked)
	if (*checked.Provisioning)[1].State != IpProvisioningStepStateDone || len(checked.Blocklists) != 1 || checked.Blocklists[0].Zone != "bl.example" || checked.Blocklists[0].Listed {
		t.Errorf("after the blocklists %+v", checked)
	}

	a.do(http.MethodGet, "/v1/ips/198.51.100.9", "", http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/ip-pools/00000000-0000-0000-0000-000000000000/ips", "", http.StatusNotFound, nil)
	cloud.Fail["allocate"] = true
	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusBadGateway, nil)
	off := &api{t: t, h: New(Deps{Pool: pool}), pool: pool}
	off.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusServiceUnavailable, nil)

	cloud.Fail["allocate"] = false
	fleet := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", IPs: ips.Fleet{Cloud: cloud, Pool: pool}}), pool: pool}
	var noNode struct{ Detail string }
	fleet.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusConflict, &noNode)
	if !strings.Contains(noNode.Detail, "AFLUEM_MODES including delivery") {
		t.Fatalf("Add IP without a delivery node: %q", noNode.Detail)
	}
	if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: "mta-1", Interface: "eni-7"}); err != nil {
		t.Fatal(err)
	}
	var placed IpAddress
	fleet.do(http.MethodPost, "/v1/ip-pools/"+id+"/ips", "", http.StatusCreated, &placed)
	var owner, eni string
	if err := pool.QueryRow(t.Context(), `SELECT node_id, network_interface_id FROM ips WHERE public_address = $1`, placed.Address).Scan(&owner, &eni); err != nil || owner != "mta-1" || eni != "eni-7" {
		t.Fatalf("the new address is on %q of %q: %v", eni, owner, err)
	}
}

func TestAdoptIp(t *testing.T) {
	pool := connectiontest.Database(t)
	cloud := ipstest.New()
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", IPs: cloud}), pool: pool}
	var pools IpPoolList
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	id := pools.Data[0].Name

	warmed := cloud.Foreign("198.51.100.20", true)
	cloud.Reverse[warmed] = "mta7.example.org"
	untagged := cloud.Foreign("198.51.100.22", false)

	var found DiscoveredIpList
	a.do(http.MethodGet, "/v1/ips/discovered", "", http.StatusOK, &found)
	if len(found.Data) != 2 || !found.Data[0].Adoptable || found.Data[1].Adoptable || found.Data[1].Tagged || found.Data[1].Reason == nil {
		t.Fatalf("discovered %+v", found.Data)
	}

	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/adopt", `{"allocation_id":"`+untagged+`"}`, http.StatusConflict, nil)
	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/adopt", `{"allocation_id":"eipalloc-none"}`, http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/ip-pools/00000000-0000-0000-0000-000000000000/adopt", `{"allocation_id":"`+warmed+`"}`, http.StatusNotFound, nil)
	var adopted IpAddress
	a.do(http.MethodPost, "/v1/ip-pools/"+id+"/adopt", `{"allocation_id":"`+warmed+`"}`, http.StatusCreated, &adopted)
	if adopted.Address != "198.51.100.20" || adopted.ManagedBy == nil || *adopted.ManagedBy != IpAddressManagedByExternal || adopted.State != IpStateProvisioning {
		t.Fatalf("adopted %+v", adopted)
	}
	var detail IpDetail
	a.do(http.MethodGet, "/v1/ips/198.51.100.20", "", http.StatusOK, &detail)
	if detail.Helo != "mta7.example.org" || detail.ManagedBy == nil || *detail.ManagedBy != IpDetailManagedByExternal {
		t.Errorf("detail %+v", detail)
	}
	a.do(http.MethodPost, "/v1/ips/198.51.100.20/replace", "", http.StatusConflict, nil)
	a.do(http.MethodGet, "/v1/ips/discovered", "", http.StatusOK, &found)
	if len(found.Data) != 1 {
		t.Errorf("an adopted address is still discovered: %+v", found.Data)
	}

	off := &api{t: t, h: New(Deps{Pool: pool}), pool: pool}
	off.do(http.MethodGet, "/v1/ips/discovered", "", http.StatusServiceUnavailable, nil)
}

func TestIpPoolsMovePauseResume(t *testing.T) {
	pool := connectiontest.Database(t)
	cloud := ipstest.New()
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", IPs: cloud}), pool: pool}
	var pools IpPoolList
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	def := pools.Data[0].Name
	var ip IpAddress
	a.do(http.MethodPost, "/v1/ip-pools/"+def+"/ips", "", http.StatusCreated, &ip)

	var bulk IpPool
	a.do(http.MethodPost, "/v1/ip-pools", `{"name":"bulk"}`, http.StatusCreated, &bulk)
	if bulk.Name != "bulk" || len(bulk.Ips) != 0 {
		t.Fatalf("created %+v", bulk)
	}
	a.do(http.MethodPost, "/v1/ip-pools", `{"name":"bulk"}`, http.StatusConflict, nil)
	a.do(http.MethodPost, "/v1/ip-pools", `{"name":"Bulk Mail"}`, http.StatusBadRequest, nil)

	a.do(http.MethodPost, "/v1/ips/"+ip.Address+"/move", `{"ip_pool":"bulk"}`, http.StatusOK, nil)
	a.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pools)
	for _, p := range pools.Data {
		if want := map[string]int{"bulk": 1, "default": 0}[p.Name]; len(p.Ips) != want {
			t.Errorf("pool %s has %d addresses after the move, want %d", p.Name, len(p.Ips), want)
		}
	}
	var missing, notEmpty, taken struct{ Code string }
	a.do(http.MethodPost, "/v1/ips/"+ip.Address+"/move", `{"ip_pool":"nope"}`, http.StatusUnprocessableEntity, &missing)
	if missing.Code != "pool_not_found" {
		t.Errorf("moving to an unknown pool: %+v", missing)
	}
	a.do(http.MethodPost, "/v1/ips/198.51.100.9/move", `{"ip_pool":"bulk"}`, http.StatusNotFound, nil)
	a.do(http.MethodDelete, "/v1/ip-pools/bulk", "", http.StatusConflict, &notEmpty)
	if notEmpty.Code != "pool_not_empty" {
		t.Errorf("deleting a pool with addresses: %+v", notEmpty)
	}
	a.do(http.MethodDelete, "/v1/ip-pools/"+def, "", http.StatusConflict, nil)
	a.do(http.MethodPost, "/v1/ip-pools", `{"name":"bulk"}`, http.StatusConflict, &taken)
	if taken.Code != "pool_name_taken" {
		t.Errorf("a second pool named bulk: %+v", taken)
	}

	var paused, again, resumed IpAddress
	a.do(http.MethodPost, "/v1/ips/"+ip.Address+"/pause", `{"reason":"Listed on zen.spamhaus.org"}`, http.StatusOK, &paused)
	if paused.State != IpStatePaused || paused.PausedAt == nil || store.Deref(paused.PauseReason) != "Listed on zen.spamhaus.org" {
		t.Fatalf("paused %+v", paused)
	}
	a.do(http.MethodPost, "/v1/ips/"+ip.Address+"/pause", "", http.StatusOK, &again)
	if again.PausedAt == nil || !again.PausedAt.Equal(*paused.PausedAt) || again.PauseReason != nil {
		t.Errorf("pausing again %+v, want the first time kept", again)
	}
	var detail IpDetail
	a.do(http.MethodGet, "/v1/ips/"+ip.Address, "", http.StatusOK, &detail)
	if detail.State != IpStatePaused || detail.PausedAt == nil {
		t.Errorf("detail of a paused address %+v", detail)
	}
	a.do(http.MethodPost, "/v1/ips/"+ip.Address+"/resume", "", http.StatusOK, &resumed)
	if resumed.State != IpStateProvisioning || resumed.PausedAt != nil {
		t.Errorf("resumed %+v", resumed)
	}
	a.do(http.MethodPost, "/v1/ips/198.51.100.9/pause", "", http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/ips/198.51.100.9/resume", "", http.StatusNotFound, nil)

	a.do(http.MethodPost, "/v1/ips/"+ip.Address+"/move", `{"ip_pool":"default"}`, http.StatusOK, nil)
	a.do(http.MethodDelete, "/v1/ip-pools/bulk", "", http.StatusNoContent, nil)
	var gone struct{ Code string }
	a.do(http.MethodDelete, "/v1/ip-pools/bulk", "", http.StatusNotFound, &gone)
	if gone.Code != "pool_not_found" {
		t.Errorf("deleting an unknown pool: %+v", gone)
	}
}

func TestGetIpShowsTheLastSevenDaysOfTheWarmup(t *testing.T) {
	pool := connectiontest.Database(t)
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", Warmup: ips.Warmup{10, 20, 30, 40, 50, 60, 70, 80, 90, 100}}), pool: pool}
	start := ips.DayStart(time.Now()).AddDate(0, 0, -8).Add(13 * time.Hour)
	if _, err := pool.Exec(t.Context(), `WITH ip AS (
			INSERT INTO ips (pool_id, network_interface_id, public_address, state, warmup_started_at)
			SELECT id, 'eni-1', '203.0.113.40', 'warming', $1 FROM ip_pools WHERE name = 'default' RETURNING id)
		INSERT INTO ip_sends (ip_id, hour, sent) SELECT id, h, n FROM ip,
			(VALUES ($1::timestamptz, 9), ($1::timestamptz + interval '2 days', 25), ($1::timestamptz + interval '2 days 5 hours', 4), ($1::timestamptz + interval '8 days', 61)) v(h, n)`, start); err != nil {
		t.Fatal(err)
	}
	var d IpDetail
	a.do(http.MethodGet, "/v1/ips/203.0.113.40", "", http.StatusOK, &d)
	if d.Warmup == nil || d.Warmup.Day != 9 || d.Warmup.DailyLimit != 90 || d.WarmupDays == nil || len(*d.WarmupDays) != 7 {
		t.Fatalf("warm-up %+v, days %+v", d.Warmup, d.WarmupDays)
	}
	days := *d.WarmupDays
	if days[0].Day != 3 || days[0].DailyLimit != 30 || days[0].Sent != 29 || days[0].Date.Format(time.DateOnly) != start.AddDate(0, 0, 2).Format(time.DateOnly) {
		t.Errorf("first day shown %+v", days[0])
	}
	if days[1].Sent != 0 || days[6].Day != 9 || days[6].Sent != 61 {
		t.Errorf("days %+v", days)
	}
}
