package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/retention"
)

func TestMcpClientsListAndDisconnect(t *testing.T) {
	f := startOAuth(t)
	var empty McpClientList
	f.a.do(http.MethodGet, "/v1/mcp/clients", "", http.StatusOK, &empty)
	if empty.Total != 0 || len(empty.Data) != 0 || empty.HasMore {
		t.Fatalf("empty list %+v", empty)
	}
	for _, path := range []string{"/v1/mcp/clients?limit=0", "/v1/mcp/clients?cursor=nope"} {
		f.a.do(http.MethodGet, path, "", http.StatusBadRequest, nil)
	}

	f.tokens()
	bia := member(t, f.a)
	if _, err := f.a.pool.Exec(t.Context(), `
WITH g AS (
  INSERT INTO oauth_grants (client_id, user_id, scope, created_at)
  SELECT $1, id, 'mcp', now() - interval '1 day' FROM users WHERE email = 'bia@example.com' RETURNING id
)
INSERT INTO oauth_tokens (token_hash, grant_id, kind, expires_at) SELECT sha256('bia'::bytea), id, 'refresh', now() + interval '1 day' FROM g`, testClient); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.pool.Exec(t.Context(), `
WITH g AS (
  INSERT INTO oauth_grants (client_id, user_id, scope, created_at)
  SELECT $1, id, 'mcp', now() - interval '2 days' FROM users WHERE email = 'bia@example.com' RETURNING id
)
INSERT INTO oauth_tokens (token_hash, grant_id, kind, expires_at) SELECT sha256('old'::bytea), id, 'refresh', now() - interval '1 second' FROM g`, testClient); err != nil {
		t.Fatal(err)
	}

	var list McpClientList
	f.a.do(http.MethodGet, "/v1/mcp/clients", "", http.StatusOK, &list)
	if list.Total != 2 || len(list.Data) != 2 {
		t.Fatalf("list %+v", list)
	}
	ana, other := list.Data[0], list.Data[1]
	if ana.Name != "Claude Code" || ana.AuthorizedBy != "ana@example.com" || ana.LastUsedAt != nil || other.AuthorizedBy != "bia@example.com" {
		t.Fatalf("clients %+v", list.Data)
	}
	var first McpClientList
	f.a.do(http.MethodGet, "/v1/mcp/clients?limit=1", "", http.StatusOK, &first)
	if len(first.Data) != 1 || !first.HasMore || first.NextCursor == nil {
		t.Errorf("first page %+v", first)
	}

	bia.do(http.MethodDelete, "/v1/mcp/clients/"+ana.Id, "", http.StatusForbidden, nil)
	bia.do(http.MethodDelete, "/v1/mcp/clients/mcp_01", "", http.StatusNotFound, nil)
	bia.do(http.MethodDelete, "/v1/mcp/clients/"+other.Id, "", http.StatusNoContent, nil)
	bia.do(http.MethodDelete, "/v1/mcp/clients/"+other.Id, "", http.StatusNotFound, nil)
	f.a.do(http.MethodDelete, "/v1/mcp/clients/"+ana.Id, "", http.StatusNoContent, nil)

	f.a.do(http.MethodGet, "/v1/mcp/clients", "", http.StatusOK, &list)
	keep := &retention.Retention{Pool: f.a.pool, Now: time.Now}
	if _, err := keep.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	var tokens int
	if err := f.a.pool.QueryRow(t.Context(), `SELECT count(*) FROM oauth_tokens`).Scan(&tokens); err != nil || list.Total != 0 || tokens != 0 {
		t.Errorf("after disconnect: %d clients, %d tokens, %v", list.Total, tokens, err)
	}
}
