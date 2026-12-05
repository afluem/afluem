package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/afluem/afluem/internal/store"
)

// ListMcpClients answers the grants of MCP clients still in force,
// newest first: not revoked and with a token that has not expired.
func (s Server) ListMcpClients(ctx context.Context, req ListMcpClientsRequestObject) (ListMcpClientsResponseObject, error) {
	offset, limit, err := page(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	now := ts(time.Now())
	total, err := q.CountOAuthGrants(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("count mcp clients: %w", err)
	}
	rows, err := q.ListOAuthGrants(ctx, store.ListOAuthGrantsParams{
		Now: now, RowLimit: int32(limit), RowOffset: int32(min(offset, int(total))), //nolint:gosec // G115: limit is at most 100 and offset at most the count
	})
	if err != nil {
		return nil, fmt.Errorf("list mcp clients: %w", err)
	}
	out := ListMcpClients200JSONResponse{Total: int(total), Data: []McpClient{}}
	for _, r := range rows {
		c := McpClient{Id: r.ID.String(), Name: r.Name, AuthorizedBy: openapi_types.Email(r.Email), CreatedAt: r.CreatedAt.Time.UTC()}
		if r.LastUsedAt.Valid {
			c.LastUsedAt = new(r.LastUsedAt.Time.UTC())
		}
		out.Data = append(out.Data, c)
	}
	if end := offset + len(rows); end < int(total) {
		out.HasMore, out.NextCursor = true, nextCursor(end)
	}
	return out, nil
}

// DisconnectMcpClient revokes a grant and deletes its tokens; only the
// person who authorized it or an admin may.
func (s Server) DisconnectMcpClient(ctx context.Context, req DisconnectMcpClientRequestObject) (DisconnectMcpClientResponseObject, error) {
	gone := notFound("no connected MCP client has this id")
	id, err := uuid.Parse(req.Id)
	if err != nil {
		return nil, gone
	}
	user := sessionUser(ctx)
	err = inTx(ctx, s.pool, func(q *store.Queries) error {
		g, err := q.GetOAuthGrant(ctx, pgtype.UUID{Bytes: id, Valid: true})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && g.RevokedAt.Valid) {
			return gone
		}
		if err != nil {
			return fmt.Errorf("disconnect mcp client: %w", err)
		}
		if g.UserID != user.ID && user.Role != string(UserRoleAdmin) {
			return problem{http.StatusForbidden, "only the person who authorized the client or an admin may disconnect it"}
		}
		now := ts(time.Now())
		if err := q.RevokeOAuthGrant(ctx, store.RevokeOAuthGrantParams{ID: g.ID, At: now}); err != nil {
			return fmt.Errorf("disconnect mcp client: %w", err)
		}
		return q.DeleteRevokedOAuthTokens(ctx, now)
	})
	if err != nil {
		return nil, err
	}
	return DisconnectMcpClient204Response{}, nil
}
