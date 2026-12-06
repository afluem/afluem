package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/requestlog"
)

func TestRequestLog(t *testing.T) {
	m := startMCP(t)
	parts := &requestlog.Partitions{Pool: m.a.pool, Log: slog.New(slog.DiscardHandler), Retention: 21 * 24 * time.Hour, Now: time.Now}
	if err := parts.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	queued := m.send(m.sender.Key, `{"from":"billing@example.com","to":["ana@example.org"],"subject":"Receipt","text":"Paid."}`)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/emails?token=abc&page=2", strings.NewReader(`{"from":"billing@example.com"}`))
	req.Header.Set("Authorization", "Bearer afl_nope")
	m.a.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized send: %d", rec.Code)
	}
	cs, err := m.connect(m.token)
	if err != nil {
		t.Fatal(err)
	}
	call(t, cs, "list_domains", map[string]any{})
	if _, failed := call(t, cs, "get_domain", map[string]any{"id": "dom_missing"}); !failed {
		t.Fatal("get_domain of a missing domain did not fail")
	}
	_ = cs.Close()
	if _, err := m.a.pool.Exec(t.Context(), `UPDATE oauth_grants SET revoked_at = now()`); err != nil {
		t.Fatal(err)
	}
	cs, err = m.connect(regrant(t, m.a))
	if err != nil {
		t.Fatal(err)
	}
	call(t, cs, "list_domains", map[string]any{})
	_ = cs.Close()
	var list RequestLogList
	m.a.do(http.MethodGet, "/v1/request-logs?window=1h", "", http.StatusOK, &list)
	m.requests.Flush(t.Context())

	find := func(query string) RequestLogList {
		t.Helper()
		var out RequestLogList
		m.a.do(http.MethodGet, "/v1/request-logs?window=1h&"+query, "", http.StatusOK, &out)
		return out
	}
	sent := find("source=api_key&status=2xx")
	if len(sent.Data) != 1 || sent.Data[0].Operation == nil || *sent.Data[0].Operation != "sendEmail" ||
		sent.Data[0].Actor == nil || sent.Data[0].Actor.Name != "billing" || sent.Data[0].MessageIds == nil ||
		(*sent.Data[0].MessageIds)[0] != queued.Data[0].Id {
		t.Fatalf("send: %+v", sent.Data)
	}
	var detail RequestLogDetail
	m.a.do(http.MethodGet, "/v1/request-logs/"+sent.Data[0].Id, "", http.StatusOK, &detail)
	if detail.Request.Headers["Authorization"] != requestlog.Redacted || detail.Request.Body == nil ||
		!strings.Contains(*detail.Request.Body, `"subject":"Receipt"`) || detail.Response.Body == nil ||
		!strings.Contains(*detail.Response.Body, queued.Data[0].Id) || detail.Status != http.StatusAccepted {
		t.Fatalf("detail: %+v", detail)
	}

	refused := find("source=api_key&status=4xx")
	if len(refused.Data) != 1 || refused.Data[0].Actor != nil || refused.Data[0].Status != http.StatusUnauthorized {
		t.Fatalf("refused: %+v", refused.Data)
	}
	m.a.do(http.MethodGet, "/v1/request-logs/"+refused.Data[0].Id, "", http.StatusOK, &detail)
	if detail.Query == nil || *detail.Query != "page=2&token=[redacted]" {
		t.Fatalf("query: %v", detail.Query)
	}

	console := find("source=console&q=" + url.QueryEscape("auth/signup"))
	if len(console.Data) != 1 || console.Data[0].Actor != nil {
		t.Fatalf("sign up: %+v", console.Data)
	}
	m.a.do(http.MethodGet, "/v1/request-logs/"+console.Data[0].Id, "", http.StatusOK, &detail)
	if detail.Request.Body == nil || strings.Contains(*detail.Request.Body, "correct horse") || !strings.Contains(*detail.Request.Body, requestlog.Redacted) {
		t.Fatalf("sign up body: %v", detail.Request.Body)
	}
	if detail.Response.Headers["Set-Cookie"] != requestlog.Redacted {
		t.Fatalf("sign up headers: %v", detail.Response.Headers)
	}
	keys := find("source=console&q=api-keys")
	if len(keys.Data) != 1 || keys.Data[0].Actor == nil || keys.Data[0].Actor.Type != RequestLogActorTypeUser || keys.Data[0].Actor.Name != "ana@example.com" {
		t.Fatalf("create key: %+v", keys.Data)
	}
	m.a.do(http.MethodGet, "/v1/request-logs/"+keys.Data[0].Id, "", http.StatusOK, &detail)
	if detail.Response.Body == nil || strings.Contains(*detail.Response.Body, m.sender.Key) {
		t.Fatalf("create key response: %v", detail.Response.Body)
	}

	tools := find("source=mcp&q=list_domains")
	if len(tools.Data) != 2 || tools.Data[0].Actor == nil || tools.Data[0].Actor.Type != RequestLogActorTypeMcpClient ||
		tools.Data[0].Actor.Name != "Test" || tools.Data[0].Actor.OnBehalfOf == nil || string(*tools.Data[0].Actor.OnBehalfOf) != "ana@example.com" {
		t.Fatalf("mcp: %+v", tools.Data)
	}
	if all := find("source=mcp"); all.Total < 2 {
		t.Fatalf("mcp requests: %d, want initialize and the tool call", all.Total)
	}
	if lists := find("source=mcp&q=list_domains&actor=cli_test"); lists.Total != 2 {
		t.Fatalf("one client over two grants: %d calls of the actor, want 2", lists.Total)
	}
	m.a.do(http.MethodGet, "/v1/request-logs/"+tools.Data[0].Id, "", http.StatusOK, &detail)
	if detail.Actor == nil || detail.Actor.Id != "cli_test" || detail.Actor.GrantId == nil || *detail.Actor.GrantId == "" {
		t.Fatalf("mcp actor: %+v", detail.Actor)
	}
	missing := find("source=mcp&status=4xx&q=get_domain")
	if len(missing.Data) != 1 || missing.Data[0].Status != http.StatusNotFound {
		t.Fatalf("a failed tool: %+v, want 404 as on /v1", missing.Data)
	}
	if own := find("q=request-logs"); own.Total != 0 {
		t.Fatalf("the log lists its own reads: %+v", own.Data)
	}
	if mine := find("actor=" + keys.Data[0].Actor.Id); mine.Total != 1 {
		t.Fatalf("actor filter: %d", mine.Total)
	}

	page := find("limit=1")
	if !page.HasMore || page.NextCursor == nil {
		t.Fatalf("first page: %+v", page)
	}
	next := find("limit=1&cursor=" + *page.NextCursor)
	if len(next.Data) != 1 || next.Data[0].Id == page.Data[0].Id || next.Data[0].At.After(page.Data[0].At) {
		t.Fatalf("next page: %+v after %+v", next.Data, page.Data)
	}
	var p Problem
	m.a.do(http.MethodGet, "/v1/request-logs?cursor=nope", "", http.StatusBadRequest, &p)
	m.a.do(http.MethodGet, "/v1/request-logs?source=cron", "", http.StatusBadRequest, &p)
	m.a.do(http.MethodGet, "/v1/request-logs?window=1h&start=2026-12-01T00:00:00Z&end=2026-12-02T00:00:00Z", "", http.StatusBadRequest, &p)
	m.a.do(http.MethodGet, "/v1/request-logs/req_nope", "", http.StatusNotFound, &p)
	m.a.do(http.MethodGet, "/v1/request-logs/"+requestlog.NewID(time.Now()), "", http.StatusNotFound, &p)
}
