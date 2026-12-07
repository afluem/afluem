package queue_test

import (
	"bytes"
	"encoding/base64"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/afluem/carrier/carriertest"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
)

func nodeDeliverer(t *testing.T, pool *pgxpool.Pool, server *mx, node string, now *time.Time) *deliverer {
	t.Helper()
	addNode(t, pool, node)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	clock := func() time.Time { return *now }
	return &deliverer{
		Pool: pool, Node: node, Secrets: box, Resolver: localMX, Hostname: "mail.example.com", Port: server.port(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Interval: time.Second, Batch: 10, PerDomain: 1,
		RetryBase: time.Minute, RetryMax: time.Hour, GiveUpAfter: 3 * time.Hour, Lease: time.Minute, Now: clock,
		Jitter: func() float64 { return 0.999 }, Destination: carriertest.AnyDestination,
	}
}

func TestEachNodeSendsFromTheAddressesItOwns(t *testing.T) {
	server := newMX(t, nil)
	now := time.Now()
	pool, e, _ := setup(t, server, localMX, &now)
	var east pgtype.UUID
	if err := pool.QueryRow(t.Context(), `INSERT INTO ip_pools (name) VALUES ('east') RETURNING id`).Scan(&east); err != nil {
		t.Fatal(err)
	}
	addNode(t, pool, "node-a")
	addNode(t, pool, "node-b")
	if _, err := pool.Exec(t.Context(), `UPDATE ips SET node_id = 'node-a'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state, node_id)
		VALUES ($1, 'eni-2', '203.0.113.20', '127.0.0.1', 'eipalloc-2', 'eipassoc-2', now(), now(), 'o2.mail.example.com', 'active', 'node-b')`, east); err != nil {
		t.Fatal(err)
	}
	a, b := nodeDeliverer(t, pool, server, "node-a", &now), nodeDeliverer(t, pool, server, "node-b", &now)
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"ana@example.org"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"bia@example.org"}, PoolID: east}); err != nil {
		t.Fatal(err)
	}
	test, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: []string{"tiago.ferraz@example.org"}, PoolID: east, First: true})
	if err != nil {
		t.Fatal(err)
	}

	if n, err := b.Once(t.Context()); n != 2 || err != nil {
		t.Fatalf("node-b claimed %d: %v, want the 2 rows of the pool it sends for", n, err)
	}
	if state, _ := messageState(t, pool, test[0].ID); state != "delivered" {
		t.Fatalf("the test send of east is %s", state)
	}
	var left string
	if err := pool.QueryRow(t.Context(), `SELECT recipient FROM mta_queue`).Scan(&left); err != nil || left != "ana@example.org" {
		t.Fatalf("left in the queue %q %v, want the default pool's row for node-a", left, err)
	}
	if n, err := b.Once(t.Context()); n != 0 || err != nil {
		t.Fatalf("node-b claimed %d: %v, a row of a pool it has no address in", n, err)
	}
	if n, err := a.Once(t.Context()); n != 1 || err != nil {
		t.Fatalf("node-a claimed %d: %v", n, err)
	}
	rows, err := pool.Query(t.Context(), `SELECT m.recipient, s.ip FROM mta_sessions s JOIN messages m ON m.id = s.message_id ORDER BY m.recipient`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var to, ip string
		if err := rows.Scan(&to, &ip); err != nil {
			t.Fatal(err)
		}
		got[to] = ip
	}
	want := map[string]string{"ana@example.org": "203.0.113.10", "bia@example.org": "203.0.113.20", "tiago.ferraz@example.org": "203.0.113.20"}
	for to, ip := range want {
		if got[to] != ip {
			t.Errorf("%s left from %q, want %s", to, got[to], ip)
		}
	}
}

func TestDestinationLimitsCountEachNodesOwnRows(t *testing.T) {
	server := newMX(t, nil)
	now := time.Now()
	pool, e, _ := setup(t, server, localMX, &now)
	addNode(t, pool, "node-a")
	addNode(t, pool, "node-b")
	if _, err := pool.Exec(t.Context(), `UPDATE ips SET node_id = 'node-a'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state, node_id)
		SELECT id, 'eni-2', '203.0.113.20', '127.0.0.1', 'eipalloc-2', 'eipassoc-2', now(), now(), 'o2.mail.example.com', 'active', 'node-b' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	var to []string
	for _, l := range []string{"a", "b", "c", "d", "e", "f"} {
		to = append(to, l+"@example.org")
	}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: signedFrom(), To: to}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE mta_queue SET state = 'sending', node_id = 'node-a', next_attempt_at = now() + interval '1 hour'
		WHERE recipient IN ('a@example.org', 'b@example.org')`); err != nil {
		t.Fatal(err)
	}
	a, b := nodeDeliverer(t, pool, server, "node-a", &now), nodeDeliverer(t, pool, server, "node-b", &now)
	if n, err := a.Once(t.Context()); n != 0 || err != nil {
		t.Fatalf("node-a claimed %d: %v, past twice its one session to example.org with 2 rows in sending", n, err)
	}
	if n, err := b.Once(t.Context()); n != 2 || err != nil {
		t.Fatalf("node-b claimed %d: %v, want twice its own one session: node-a's rows are not its own", n, err)
	}
	var claimed int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_sessions WHERE ip = '203.0.113.20'`).Scan(&claimed); err != nil || claimed != 2 {
		t.Fatalf("%d sessions from node-b's address: %v", claimed, err)
	}
}
