package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/secrets"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

type mcpServer struct {
	t      *testing.T
	a      *api
	url    string
	full   ApiKeyCreated
	sender ApiKeyCreated
}

func startMCP(t *testing.T) *mcpServer {
	t.Helper()
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	d := Deps{Pool: pool, Secrets: box, Hostname: "mail.example.com", Enqueuer: &mta.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}}
	srv := httptest.NewServer(MCP(d))
	t.Cleanup(srv.Close)
	m := &mcpServer{t: t, a: &api{t: t, pool: pool, h: New(d)}, url: srv.URL}
	m.a.do(http.MethodPost, "/v1/api-keys", `{"name":"agent","permission":"full_access"}`, http.StatusCreated, &m.full)
	m.a.do(http.MethodPost, "/v1/api-keys", `{"name":"billing"}`, http.StatusCreated, &m.sender)
	return m
}

func (m *mcpServer) connect(token string) (*mcp.ClientSession, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	return c.Connect(m.t.Context(), &mcp.StreamableClientTransport{Endpoint: m.url, HTTPClient: &http.Client{Transport: bearer{token}}, MaxRetries: -1}, nil)
}

func (m *mcpServer) status(token string) int {
	m.t.Helper()
	req, _ := http.NewRequestWithContext(m.t.Context(), http.MethodPost, m.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		m.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d contents", name, len(res.Content))
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func TestMCPNeedsAFullAccessKey(t *testing.T) {
	m := startMCP(t)
	if got := m.status(""); got != http.StatusUnauthorized {
		t.Errorf("no key: %d", got)
	}
	if got := m.status("afl_aaaaaaaa_" + strings.Repeat("A", 43)); got != http.StatusUnauthorized {
		t.Errorf("unknown key: %d", got)
	}
	if got := m.status(m.sender.Key); got != http.StatusForbidden {
		t.Errorf("sending_access key: %d", got)
	}
	if _, err := m.connect(m.sender.Key); err == nil {
		t.Error("a sending_access key connected")
	}
	cs, err := m.connect(m.full.Key)
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()

	m.a.do(http.MethodDelete, "/v1/api-keys/"+m.full.Id, "", http.StatusNoContent, nil)
	if got := m.status(m.full.Key); got != http.StatusUnauthorized {
		t.Errorf("revoked key: %d", got)
	}
}

func TestMCPTools(t *testing.T) {
	m := startMCP(t)
	cs, err := m.connect(m.full.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	list, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range list.Tools {
		names = append(names, tl.Name)
		if tl.Description == "" || tl.InputSchema == nil {
			t.Errorf("%s: no description or input schema", tl.Name)
		}
		readOnly := tl.Annotations != nil && tl.Annotations.ReadOnlyHint
		if readOnly == (tl.Name == "send_email" || tl.Name == "check_domain") {
			t.Errorf("%s: read only %v", tl.Name, readOnly)
		}
	}
	slices.Sort(names)
	want := []string{"check_domain", "get_delivery_stats", "get_domain", "get_instance", "get_ip", "get_message", "get_queue", "get_sending_limits", "get_suppression",
		"list_dmarc_reports", "list_dmarc_sources", "list_domains", "list_findings", "list_ip_pools", "list_messages", "list_reply_stats", "list_source_stats", "list_suppressions", "send_email"}
	if !slices.Equal(names, want) {
		t.Fatalf("tools %v", names)
	}

	text, isErr := call(t, cs, "list_domains", map[string]any{})
	var domainList DomainList
	if err := json.Unmarshal([]byte(text), &domainList); isErr || err != nil || len(domainList.Data) != 1 || domainList.Data[0].Name != "example.com" {
		t.Fatalf("list_domains %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "get_domain", map[string]any{"id": "missing"}); !isErr || !strings.Contains(text, "domain") {
		t.Fatalf("get_domain missing: %v %s", isErr, text)
	}

	text, isErr = call(t, cs, "send_email", map[string]any{
		"from": "billing@example.com", "to": []string{"ana@example.org"}, "subject": "Receipt", "text": "Paid.", "idempotency_key": "order-1",
	})
	var queued EmailQueued
	if err := json.Unmarshal([]byte(text), &queued); isErr || err != nil || len(queued.Data) != 1 {
		t.Fatalf("send_email %v %s", isErr, text)
	}
	var source string
	if err := m.a.pool.QueryRow(t.Context(), `SELECT source_id FROM messages WHERE id = $1`, queued.Data[0].Id).Scan(&source); err != nil || source != m.full.Id {
		t.Fatalf("source %q %v, want the key %s", source, err, m.full.Id)
	}
	again, _ := call(t, cs, "send_email", map[string]any{
		"from": "billing@example.com", "to": []string{"ana@example.org"}, "subject": "Receipt", "text": "Paid.", "idempotency_key": "order-1",
	})
	if again != text {
		t.Fatalf("idempotent retry answered %s, want %s", again, text)
	}
	if text, isErr = call(t, cs, "send_email", map[string]any{"from": "billing@unknown.example", "to": []string{"ana@example.org"}, "subject": "Hi", "text": "Hi."}); !isErr || !strings.Contains(text, "not a sending domain") {
		t.Fatalf("unknown domain: %v %s", isErr, text)
	}

	text, isErr = call(t, cs, "get_message", map[string]any{"id": queued.Data[0].Id})
	if isErr || !strings.Contains(text, queued.Data[0].Id) || !strings.Contains(text, "ana@example.org") {
		t.Fatalf("get_message %v %s", isErr, text)
	}
	text, isErr = call(t, cs, "list_messages", map[string]any{"q": "ana", "status": []string{"sent"}, "window": "1h", "limit": 5})
	var msgs MessageList
	if err := json.Unmarshal([]byte(text), &msgs); isErr || err != nil || len(msgs.Data) != 1 {
		t.Fatalf("list_messages %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "list_messages", map[string]any{"window": "30d"}); !isErr || !strings.Contains(text, "window") {
		t.Fatalf("bad window: %v %s", isErr, text)
	}
	text, isErr = call(t, cs, "list_source_stats", map[string]any{"window": "1h"})
	var sources SourceStatsList
	if err := json.Unmarshal([]byte(text), &sources); isErr || err != nil || len(sources.Data) != 1 || sources.Data[0].Source.Name != "agent" {
		t.Fatalf("list_source_stats %v %s", isErr, text)
	}
	if text, isErr := call(t, cs, "list_dmarc_sources", map[string]any{"window": "30d"}); isErr || !strings.Contains(text, `"window":"30d"`) {
		t.Errorf("list_dmarc_sources: %v %s", isErr, text)
	}
	if text, isErr := call(t, cs, "list_dmarc_reports", map[string]any{"window": "1h"}); !isErr || !strings.Contains(text, "7d, 30d") {
		t.Errorf("list_dmarc_reports with a wrong window: %v %s", isErr, text)
	}
	text, isErr = call(t, cs, "get_queue", map[string]any{"provider": []string{"other"}, "sending_domain": []string{"example.com"}})
	var queue QueueSnapshot
	if err := json.Unmarshal([]byte(text), &queue); isErr || err != nil || queue.Total != 1 || len(queue.Providers) != 1 || queue.Providers[0].Provider.Id != "other" {
		t.Fatalf("get_queue %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "get_queue", map[string]any{"provider": []string{"gmail"}}); isErr || !strings.Contains(text, `"total":0`) {
		t.Errorf("get_queue for gmail: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "get_queue", map[string]any{"sending_domain": []string{"example.net"}}); isErr || !strings.Contains(text, `"total":0`) {
		t.Errorf("get_queue for example.net: %v %s", isErr, text)
	}
	text, isErr = call(t, cs, "get_instance", map[string]any{})
	var inst Instance
	if err := json.Unmarshal([]byte(text), &inst); isErr || err != nil || inst.Hostname != "mail.example.com" || inst.Queue.Messages != 1 {
		t.Fatalf("get_instance %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "list_reply_stats", map[string]any{"class": "deferred", "window": "1h", "limit": 5, "samples": 2}); isErr || !strings.Contains(text, `"window":"1h"`) {
		t.Errorf("list_reply_stats: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "list_reply_stats", map[string]any{"class": "bounced"}); !isErr || !strings.Contains(text, "class") {
		t.Errorf("list_reply_stats with a wrong class: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "list_reply_stats", map[string]any{"limit": 101}); !isErr || !strings.Contains(text, "limit") {
		t.Errorf("list_reply_stats with a wrong limit: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "list_reply_stats", map[string]any{"samples": 6}); !isErr || !strings.Contains(text, "samples") {
		t.Errorf("list_reply_stats with too many samples: %v %s", isErr, text)
	}
	for _, name := range []string{"list_ip_pools", "get_delivery_stats", "get_sending_limits", "list_suppressions", "list_dmarc_reports", "list_findings"} {
		if text, isErr := call(t, cs, name, map[string]any{}); isErr || !json.Valid([]byte(text)) {
			t.Errorf("%s: %v %s", name, isErr, text)
		}
	}
	if text, isErr := call(t, cs, "get_suppression", map[string]any{"recipient": "ana@example.org"}); !isErr || !strings.Contains(text, "not suppressed") {
		t.Errorf("get_suppression: %v %s", isErr, text)
	}
}
