package ips

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/nodes"
)

// ErrNoNode means no delivery node with an EC2 network interface runs, so
// a new address has no instance to go to.
var ErrNoNode = errors.New("ips: no delivery node with an EC2 network interface is running; start afluem with AFLUEM_MODES including delivery on the EC2 instance that sends, or set AFLUEM_EC2_NETWORK_INTERFACE there")

// Fleet is the Cloud of the edge and jobs roles, which do not run on the
// instance that sends: EC2 calls go through Cloud, and NetworkInterface
// is the interface of the live delivery node (mta_nodes) that owns the
// fewest addresses, so a new address goes to a node that sends from it.
type Fleet struct {
	Cloud
	Pool *pgxpool.Pool
}

// NetworkInterface returns the interface of the live delivery node with
// the fewest sending addresses, or ErrNoNode.
func (f Fleet) NetworkInterface(ctx context.Context) (string, error) {
	live, err := nodes.Live(ctx, f.Pool)
	if err != nil {
		return "", fmt.Errorf("ips: %w", err)
	}
	eni, fewest := "", int32(-1)
	for _, n := range live {
		if n.NetworkInterfaceID == nil || *n.NetworkInterfaceID == "" {
			continue
		}
		if fewest < 0 || n.Addresses < fewest {
			eni, fewest = *n.NetworkInterfaceID, n.Addresses
		}
	}
	if eni == "" {
		return "", ErrNoNode
	}
	return eni, nil
}
