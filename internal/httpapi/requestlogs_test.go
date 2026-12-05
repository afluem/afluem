package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestRequestLogsAreAlpha(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	for _, c := range []struct {
		path   string
		status int
	}{
		{"/v1/request-logs", http.StatusNotImplemented},
		{"/v1/request-logs?source=mcp&source=console&status=4xx&actor=key_1&q=emails", http.StatusNotImplemented},
		{"/v1/request-logs?window=7d", http.StatusNotImplemented},
		{"/v1/request-logs?window=30d", http.StatusBadRequest},
		{"/v1/request-logs?window=1h&start=" + since(2) + "&end=" + since(1), http.StatusBadRequest},
		{"/v1/request-logs?start=" + since(2) + "&end=" + since(1), http.StatusNotImplemented},
		{"/v1/request-logs?source=cron", http.StatusBadRequest},
		{"/v1/request-logs?status=3xx", http.StatusBadRequest},
		{"/v1/request-logs?start=2026-12-01T00:00:00Z", http.StatusBadRequest},
		{"/v1/request-logs?start=2026-12-02T00:00:00Z&end=2026-12-01T00:00:00Z", http.StatusBadRequest},
		{"/v1/request-logs?limit=0", http.StatusBadRequest},
		{"/v1/request-logs?cursor=nope", http.StatusBadRequest},
		{"/v1/request-logs/req_01", http.StatusNotImplemented},
	} {
		var p Problem
		a.do(http.MethodGet, c.path, "", c.status, &p)
		if p.Status != c.status {
			t.Errorf("%s: problem %+v", c.path, p)
		}
	}
}

func since(hours int) string {
	return time.Now().Add(-time.Duration(hours) * time.Hour).UTC().Format(time.RFC3339)
}
