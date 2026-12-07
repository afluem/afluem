// Package nodes records the delivery nodes of the instance in mta_nodes:
// each process of the delivery role registers its id (AFLUEM_NODE_ID)
// under a token of its own boot, with the EC2 network interface it sends
// from and its effective delivery settings, takes ownership of the
// sending addresses on that interface, or off EC2 of the addresses
// configured on the host that no live node owns (ips.node_id), and beats
// while it runs. The edge reads it to tell whether a test send can be
// delivered and what the sending limits are, and the jobs role to know
// which interfaces to provision and reconcile.
package nodes

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Stale is how long after its last beat a node counts as stopped: its id
// and its interface are free for another process, and off EC2 its
// addresses for another node that has them.
const Stale = 90 * time.Second

// Forget is how long after its last beat a node's row is left out of All
// and deleted by retention, which leaves its addresses without an owner.
const Forget = 24 * time.Hour

// Errors of See.
var (
	ErrIDTaken        = errors.New("nodes: another live process holds this AFLUEM_NODE_ID; give each delivery node its own id, or wait 90 seconds after the old process stopped")
	ErrInterfaceTaken = errors.New("nodes: another live delivery node sends from this network interface; run one delivery node per interface")
)

// Node is one delivery node.
type Node struct {
	ID string
	// Instance is the token of this process's boot: a second process with
	// the same ID is refused while this one beats.
	Instance uuid.UUID
	// Interface is the EC2 network interface its sending addresses are
	// on; empty off EC2.
	Interface string
	// Addresses are the private addresses configured on the host; off EC2
	// the node adopts the sending addresses among them that no live node
	// owns.
	Addresses []string
	// Settings are the node's effective delivery settings as JSON; nil
	// stores an empty object.
	Settings []byte
}

// See records n as running now and gives it its sending addresses: those
// on its interface on EC2, else those configured on its host that no live
// node owns. It returns how many addresses changed owner, ErrIDTaken while
// another live process holds the id, and ErrInterfaceTaken while another
// live node holds the interface.
func See(ctx context.Context, pool *pgxpool.Pool, n Node) (int64, error) {
	q := store.New(pool)
	var eni *string
	if n.Interface != "" {
		eni = &n.Interface
		if err := q.ReleaseStaleInterface(ctx, store.ReleaseStaleInterfaceParams{NetworkInterfaceID: n.Interface, ID: n.ID, StaleSeconds: Stale.Seconds()}); err != nil {
			return 0, fmt.Errorf("nodes: free the interface of a stopped node: %w", err)
		}
	}
	settings := n.Settings
	if settings == nil {
		settings = []byte("{}")
	}
	rows, err := q.SeeMTANode(ctx, store.SeeMTANodeParams{
		ID: n.ID, Instance: pgtype.UUID{Bytes: n.Instance, Valid: true}, NetworkInterfaceID: eni, StaleSeconds: Stale.Seconds(), Settings: settings,
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return 0, ErrInterfaceTaken
	}
	if err != nil {
		return 0, fmt.Errorf("nodes: record %s: %w", n.ID, err)
	}
	if len(rows) == 0 {
		return 0, ErrIDTaken
	}
	if n.Interface != "" {
		moved, err := q.OwnInterfaceIPs(ctx, store.OwnInterfaceIPsParams{Node: n.ID, NetworkInterfaceID: n.Interface})
		if err != nil {
			return 0, fmt.Errorf("nodes: own the addresses of %s: %w", n.Interface, err)
		}
		return moved, nil
	}
	if len(n.Addresses) == 0 {
		return 0, nil
	}
	moved, err := q.AdoptLocalIPs(ctx, store.AdoptLocalIPsParams{Node: n.ID, Addresses: n.Addresses, StaleSeconds: Stale.Seconds()})
	if err != nil {
		return 0, fmt.Errorf("nodes: adopt the host's addresses: %w", err)
	}
	return moved, nil
}

// Leave marks n stopped, so a process that replaces it starts at once
// rather than after Stale.
func Leave(ctx context.Context, pool *pgxpool.Pool, n Node) error {
	err := store.New(pool).LeaveMTANode(ctx, store.LeaveMTANodeParams{
		ID: n.ID, Instance: pgtype.UUID{Bytes: n.Instance, Valid: true}, StaleSeconds: Stale.Seconds(),
	})
	if err != nil {
		return fmt.Errorf("nodes: leave %s: %w", n.ID, err)
	}
	return nil
}

// Live returns the nodes that beat within Stale, with how many sending
// addresses each owns.
func Live(ctx context.Context, pool *pgxpool.Pool) ([]store.ListLiveMTANodesRow, error) {
	rows, err := store.New(pool).ListLiveMTANodes(ctx, Stale.Seconds())
	if err != nil {
		return nil, fmt.Errorf("nodes: live: %w", err)
	}
	return rows, nil
}

// All returns every node not yet forgotten, whether each beat within
// Stale, and how many sending addresses each owns.
func All(ctx context.Context, pool *pgxpool.Pool) ([]store.ListMTANodesRow, error) {
	rows, err := store.New(pool).ListMTANodes(ctx, store.ListMTANodesParams{StaleSeconds: Stale.Seconds(), ForgetSeconds: Forget.Seconds()})
	if err != nil {
		return nil, fmt.Errorf("nodes: all: %w", err)
	}
	return rows, nil
}

// Interfaces returns the network interfaces of the live nodes.
func Interfaces(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := store.New(pool).ListMTANodeInterfaces(ctx, Stale.Seconds())
	if err != nil {
		return nil, fmt.Errorf("nodes: interfaces: %w", err)
	}
	return rows, nil
}
