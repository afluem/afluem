package httpapi

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/nodes"
)

func TestNodesListEveryNodeWithItsSettings(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	var list NodeList
	a.do(http.MethodGet, "/v1/nodes", "", http.StatusOK, &list)
	if len(list.Data) != 0 {
		t.Fatalf("nodes before any beat %+v", list.Data)
	}
	for id, settings := range map[string]string{"mta-1": `{"batch":50,"rate":100,"per_mailbox":8}`, "mta-2": `{"batch":30,"per_domain":3}`} {
		if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: id, Instance: uuid.New(), Interface: "eni-" + id, Settings: []byte(settings)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `UPDATE mta_nodes SET seen_at = now() - interval '1 hour' WHERE id = 'mta-2'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, node_id) SELECT id, 'eni-mta-1', '203.0.113.9', 'mta-1' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/nodes", "", http.StatusOK, &list)
	if len(list.Data) != 2 {
		t.Fatalf("nodes %+v", list.Data)
	}
	one, two := list.Data[0], list.Data[1]
	if one.Id != "mta-1" || !one.Live || one.Addresses != 1 || one.Interface == nil || *one.Interface != "eni-mta-1" ||
		one.Settings != (NodeSettings{Batch: 50, MessagesPerSecond: 100, SessionsPerMailbox: 8, SessionsPerDomain: 5}) {
		t.Errorf("live node %+v", one)
	}
	if two.Id != "mta-2" || two.Live || two.Addresses != 0 || two.Settings.SessionsPerDomain != 3 || two.LastSeenAt.After(one.LastSeenAt) {
		t.Errorf("stopped node %+v", two)
	}

	var ip IpDetail
	a.do(http.MethodGet, "/v1/ips/203.0.113.9", "", http.StatusOK, &ip)
	if ip.Node == nil || *ip.Node != "mta-1" {
		t.Errorf("the address names its node: %+v", ip.Node)
	}
}
