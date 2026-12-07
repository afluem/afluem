package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/afluem/afluem/internal/oauth"
)

// ListMcpClients answers the grants of MCP clients still in force,
// newest first: not revoked and with a token that has not expired.
func (s Server) ListMcpClients(ctx context.Context, req ListMcpClientsRequestObject) (ListMcpClientsResponseObject, error) {
	offset, limit, err := page(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	total, rows, err := oauth.Grants(ctx, s.pool, offset, limit, time.Now())
	if err != nil {
		return nil, err
	}
	out := ListMcpClients200JSONResponse{Total: total, Data: []McpClient{}}
	for _, r := range rows {
		c := McpClient{Id: r.ID.String(), Name: r.Name, AuthorizedBy: openapi_types.Email(r.Email), CreatedAt: r.CreatedAt.Time.UTC()}
		if r.LastUsedAt.Valid {
			c.LastUsedAt = new(r.LastUsedAt.Time.UTC())
		}
		out.Data = append(out.Data, c)
	}
	if end := offset + len(rows); end < total {
		out.HasMore, out.NextCursor = true, nextCursor(end)
	}
	return out, nil
}

// DisconnectMcpClient revokes a grant and deletes its tokens; only the
// person who authorized it or an admin may.
func (s Server) DisconnectMcpClient(ctx context.Context, req DisconnectMcpClientRequestObject) (DisconnectMcpClientResponseObject, error) {
	err := oauth.Disconnect(ctx, s.pool, req.Id, sessionUser(ctx), time.Now())
	switch {
	case errors.Is(err, oauth.ErrNoGrant):
		return nil, notFound("no connected MCP client has this id")
	case errors.Is(err, oauth.ErrNotAuthorizer):
		return nil, problem{http.StatusForbidden, codeAdminRequired, "only the person who authorized the client or an admin may disconnect it"}
	case err != nil:
		return nil, err
	}
	return DisconnectMcpClient204Response{}, nil
}
