package nodes_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/nodes"
	"github.com/afluem/afluem/internal/retention"
)

func age(t *testing.T, pool *pgxpool.Pool, id, by string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `UPDATE mta_nodes SET seen_at = now() - $2::interval WHERE id = $1`, id, by); err != nil {
		t.Fatal(err)
	}
}

func owner(t *testing.T, pool *pgxpool.Pool, address string) string {
	t.Helper()
	var node *string
	if err := pool.QueryRow(t.Context(), `SELECT node_id FROM ips WHERE private_address = $1`, address).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if node == nil {
		return ""
	}
	return *node
}

func TestASecondProcessWithTheSameIDWaitsForTheFirstToStop(t *testing.T) {
	pool := connectiontest.Database(t)
	first := nodes.Node{ID: "mta-1", Instance: uuid.New()}
	second := nodes.Node{ID: "mta-1", Instance: uuid.New()}
	if _, err := nodes.See(t.Context(), pool, first); err != nil {
		t.Fatal(err)
	}
	if _, err := nodes.See(t.Context(), pool, second); !errors.Is(err, nodes.ErrIDTaken) {
		t.Fatalf("a second live process with the id: %v, want ErrIDTaken", err)
	}
	if _, err := nodes.See(t.Context(), pool, first); err != nil {
		t.Fatalf("the first process's beat: %v", err)
	}
	age(t, pool, "mta-1", "2 minutes")
	if _, err := nodes.See(t.Context(), pool, second); err != nil {
		t.Fatalf("after the first process stopped: %v", err)
	}
	if _, err := nodes.See(t.Context(), pool, first); !errors.Is(err, nodes.ErrIDTaken) {
		t.Fatalf("the old process coming back: %v, want ErrIDTaken", err)
	}
}

func TestOneLiveNodePerInterface(t *testing.T) {
	pool := connectiontest.Database(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, public_address, private_address, network_interface_id, state)
		SELECT id, '203.0.113.10', '10.0.0.5', 'eni-1', 'active' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	a := nodes.Node{ID: "mta-a", Instance: uuid.New(), Interface: "eni-1"}
	b := nodes.Node{ID: "mta-b", Instance: uuid.New(), Interface: "eni-1"}
	if moved, err := nodes.See(t.Context(), pool, a); err != nil || moved != 1 {
		t.Fatalf("moved %d: %v, want the interface's address", moved, err)
	}
	if _, err := nodes.See(t.Context(), pool, b); !errors.Is(err, nodes.ErrInterfaceTaken) {
		t.Fatalf("a second node on a live node's interface: %v, want ErrInterfaceTaken", err)
	}
	age(t, pool, "mta-a", "2 minutes")
	if moved, err := nodes.See(t.Context(), pool, b); err != nil || moved != 1 {
		t.Fatalf("after the first node stopped: moved %d: %v", moved, err)
	}
	if got := owner(t, pool, "10.0.0.5"); got != "mta-b" {
		t.Fatalf("the address belongs to %q", got)
	}
}

func TestOffEC2ANodeAdoptsTheAddressesNoLiveNodeOwns(t *testing.T) {
	pool := connectiontest.Database(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, public_address, private_address, network_interface_id, state)
		SELECT id, '203.0.113.10', '10.0.0.5', 'eni-host', 'active' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	a := nodes.Node{ID: "mta-a", Instance: uuid.New(), Addresses: []string{"10.0.0.5", "127.0.0.1"}}
	b := nodes.Node{ID: "mta-b", Instance: uuid.New(), Addresses: []string{"10.0.0.5"}}
	if moved, err := nodes.See(t.Context(), pool, a); err != nil || moved != 1 {
		t.Fatalf("moved %d: %v, want the unowned address adopted", moved, err)
	}
	if moved, err := nodes.See(t.Context(), pool, b); err != nil || moved != 0 {
		t.Fatalf("moved %d: %v, want the live node's address left alone", moved, err)
	}
	age(t, pool, "mta-a", "2 minutes")
	if moved, err := nodes.See(t.Context(), pool, b); err != nil || moved != 1 {
		t.Fatalf("moved %d: %v, want the stopped node's address adopted", moved, err)
	}
	if got := owner(t, pool, "10.0.0.5"); got != "mta-b" {
		t.Fatalf("the address belongs to %q", got)
	}
}

func TestNodesStoppedForADayAreForgotten(t *testing.T) {
	pool := connectiontest.Database(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, public_address, private_address, network_interface_id, state)
		SELECT id, '203.0.113.10', '10.0.0.5', 'eni-host', 'active' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: "mta-old", Instance: uuid.New(), Addresses: []string{"10.0.0.5"}}); err != nil {
		t.Fatal(err)
	}
	age(t, pool, "mta-old", "25 hours")
	all, err := nodes.All(t.Context(), pool)
	if err != nil || len(all) != 0 {
		t.Fatalf("a node stopped for a day is listed: %+v %v", all, err)
	}
	keep := &retention.Retention{Pool: pool, Now: time.Now}
	if _, err := keep.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_nodes WHERE id = 'mta-old'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows of the old node: %v", left, err)
	}
	if got := owner(t, pool, "10.0.0.5"); got != "" {
		t.Fatalf("the forgotten node's address still belongs to %q", got)
	}
}

func TestAStoppedNodeLetsItsReplacementStartAtOnce(t *testing.T) {
	pool := connectiontest.Database(t)
	old := nodes.Node{ID: "mta-1", Instance: uuid.New(), Interface: "eni-1"}
	if _, err := nodes.See(t.Context(), pool, old); err != nil {
		t.Fatal(err)
	}
	if err := nodes.Leave(t.Context(), pool, old); err != nil {
		t.Fatal(err)
	}
	if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: "mta-1", Instance: uuid.New(), Interface: "eni-1"}); err != nil {
		t.Fatalf("the replacement of a stopped node: %v", err)
	}
}
