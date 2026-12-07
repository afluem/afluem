package httpapi

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/nodes"
	"github.com/afluem/afluem/internal/port"
)

// ListNodes answers the delivery nodes not yet forgotten, live or not,
// with the settings each published with its last beat.
func (s Server) ListNodes(ctx context.Context, _ ListNodesRequestObject) (ListNodesResponseObject, error) {
	rows, err := nodes.All(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	out := ListNodes200JSONResponse{Data: []Node{}}
	for _, r := range rows {
		var set port.Settings
		if err := json.Unmarshal(r.Settings, &set); err != nil {
			return nil, fmt.Errorf("nodes: settings of %s: %w", r.ID, err)
		}
		out.Data = append(out.Data, Node{
			Id: r.ID, Live: r.Live, StartedAt: r.StartedAt.Time.UTC(), LastSeenAt: r.SeenAt.Time.UTC(),
			Interface: r.NetworkInterfaceID, Addresses: int(r.Addresses),
			Settings: NodeSettings{
				Batch: set.Batch, MessagesPerSecond: set.Rate,
				SessionsPerMailbox: set.PerMailbox, SessionsPerDomain: set.Connections(delivery.OtherMailbox.ID),
			},
		})
	}
	return out, nil
}
