package httpapi

import (
	"net/http"
	"testing"

	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestMcpClientsAreAlpha(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/v1/mcp/clients", http.StatusNotImplemented},
		{http.MethodGet, "/v1/mcp/clients?limit=0", http.StatusBadRequest},
		{http.MethodGet, "/v1/mcp/clients?cursor=nope", http.StatusBadRequest},
		{http.MethodDelete, "/v1/mcp/clients/mcp_01", http.StatusNotImplemented},
	} {
		var p Problem
		a.do(c.method, c.path, "", c.status, &p)
		if p.Status != c.status {
			t.Errorf("%s %s: problem %+v", c.method, c.path, p)
		}
	}
}
