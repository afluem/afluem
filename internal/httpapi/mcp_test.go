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
	d := Deps{Pool: pool, Secrets: box, Hostname: "mail.example.com", PublicURL: "https://mail.example.com/", Enqueuer: &mta.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}}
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
	code, _ := m.answer(token)
	return code
}

// answer is the status and WWW-Authenticate of a tools/list with token.
func (m *mcpServer) answer(token string) (int, string) {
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
	return resp.StatusCode, resp.Header.Get("WWW-Authenticate")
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
	const challenge = `Bearer error="invalid_token", resource_metadata="https://mail.example.com/.well-known/oauth-protected-resource/mcp", scope="mcp"`
	if code, got := m.answer(""); code != http.StatusUnauthorized || !strings.Contains(got, `resource_metadata="https://mail.example.com/.well-known/oauth-protected-resource/mcp"`) {
		t.Errorf("no key: %d %q", code, got)
	}
	if code, got := m.answer("afl_aaaaaaaa_" + strings.Repeat("A", 43)); code != http.StatusUnauthorized || got != challenge {
		t.Errorf("unknown key: %d %q", code, got)
	}
	if code, got := m.answer(m.sender.Key); code != http.StatusForbidden || !strings.Contains(got, `scope="mcp"`) {
		t.Errorf("sending_access key: %d %q", code, got)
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
		destructive := tl.Annotations != nil && tl.Annotations.DestructiveHint != nil && *tl.Annotations.DestructiveHint
		writes := slices.Contains([]string{"send_email", "check_domain", "add_domain", "add_suppression", "resume_queue", "retry_queue", "resume_ip"}, tl.Name)
		stops := slices.Contains([]string{"remove_suppression", "pause_queue", "pause_ip"}, tl.Name)
		if readOnly == (writes || stops) || destructive != stops {
			t.Errorf("%s: read only %v, destructive %v", tl.Name, readOnly, destructive)
		}
	}
	slices.Sort(names)
	want := []string{"add_domain", "add_suppression", "check_domain", "get_delivery_stats", "get_dmarc_series", "get_domain", "get_instance", "get_ip", "get_message", "get_queue", "get_sending_limits", "get_suppression",
		"list_dmarc_reports", "list_dmarc_sources", "list_domains", "list_findings", "list_ip_pools", "list_messages", "list_reply_stats", "list_report_fields", "list_reports", "list_source_stats", "list_suppressions", "list_tls_reports",
		"pause_ip", "pause_queue", "query_report", "remove_suppression", "resume_ip", "resume_queue", "retry_queue", "run_report", "send_email"}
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
	if text, isErr := call(t, cs, "list_dmarc_sources", map[string]any{"class": "threat"}); isErr || !strings.Contains(text, `"totals"`) {
		t.Errorf("list_dmarc_sources by class: %v %s", isErr, text)
	}
	if text, isErr := call(t, cs, "list_dmarc_sources", map[string]any{"class": "spoofed"}); !isErr || !strings.Contains(text, "compliant, forwarded, noncompliant, threat") {
		t.Errorf("list_dmarc_sources with a wrong class: %v %s", isErr, text)
	}
	if text, isErr := call(t, cs, "get_dmarc_series", map[string]any{"window": "7d"}); isErr || !strings.Contains(text, `"noncompliant"`) {
		t.Errorf("get_dmarc_series: %v %s", isErr, text)
	}
	if text, isErr := call(t, cs, "list_dmarc_reports", map[string]any{"window": "1h"}); !isErr || !strings.Contains(text, "7d, 30d") {
		t.Errorf("list_dmarc_reports with a wrong window: %v %s", isErr, text)
	}
	if text, isErr := call(t, cs, "list_tls_reports", map[string]any{"window": "30d"}); isErr || !strings.Contains(text, `"window":"30d"`) || !strings.Contains(text, `"data":[]`) {
		t.Errorf("list_tls_reports: %v %s", isErr, text)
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

func TestMCPWriteTools(t *testing.T) {
	m := startMCP(t)
	cs, err := m.connect(m.full.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	ok := func(name string, args map[string]any, want string) {
		t.Helper()
		if text, isErr := call(t, cs, name, args); isErr || !strings.Contains(text, want) {
			t.Errorf("%s %v: %v %s", name, args, isErr, text)
		}
	}
	fails := func(name string, args map[string]any, want string) {
		t.Helper()
		if text, isErr := call(t, cs, name, args); !isErr || !strings.Contains(text, want) {
			t.Errorf("%s %v should fail with %q: %v %s", name, args, want, isErr, text)
		}
	}

	ok("add_domain", map[string]any{"name": "example.net"}, `"name":"example.net"`)
	fails("add_domain", map[string]any{"name": "example.net"}, "already on this instance")
	ok("list_domains", map[string]any{}, "example.net")

	ok("add_suppression", map[string]any{"recipient": "ana@Example.org", "note": "asked by phone"}, `"recipient":"ana@example.org"`)
	fails("add_suppression", map[string]any{"recipient": "ana@example.org"}, "already has a record")
	ok("get_suppression", map[string]any{"recipient": "ana@example.org"}, "asked by phone")
	ok("add_suppression", map[string]any{"recipient": "bia@example.org", "topic": "*marketing"}, `"topic":"*marketing"`)
	ok("remove_suppression", map[string]any{"recipient": "ana@example.org", "topic": "*"}, "{}")
	ok("get_suppression", map[string]any{"recipient": "ana@example.org"}, `"transactional":"not_suppressed"`)
	fails("remove_suppression", map[string]any{"recipient": "ana@example.org", "topic": "*"}, "ana@example.org")
	ok("get_suppression", map[string]any{"recipient": "bia@example.org"}, "*marketing")

	ok("pause_queue", map[string]any{"provider": "gmail"}, `"paused_at"`)
	fails("retry_queue", map[string]any{"provider": "gmail"}, "is paused")
	ok("get_queue", map[string]any{"provider": []string{"gmail"}}, `"paused_at"`)
	ok("resume_queue", map[string]any{"provider": "gmail"}, `"id":"gmail"`)
	ok("retry_queue", map[string]any{"provider": "gmail"}, `"retried":0`)
	if text, _ := call(t, cs, "get_queue", map[string]any{"provider": []string{"gmail"}}); strings.Contains(text, `"paused_at"`) {
		t.Errorf("gmail still paused: %s", text)
	}
	fails("pause_queue", map[string]any{"provider": "aol"}, "no mailbox provider aol")

	fails("pause_ip", map[string]any{"address": "203.0.113.9"}, "no sending address 203.0.113.9")
	if _, err := m.a.pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address) SELECT id, 'eni-1', '203.0.113.9' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	ok("pause_ip", map[string]any{"address": "203.0.113.9", "reason": "Listed on zen.spamhaus.org"}, `"reason":"Listed on zen.spamhaus.org"`)
	ok("get_ip", map[string]any{"address": "203.0.113.9"}, `"state":"paused"`)
	ok("resume_ip", map[string]any{"address": "203.0.113.9"}, "203.0.113.9")
	if text, _ := call(t, cs, "get_ip", map[string]any{"address": "203.0.113.9"}); strings.Contains(text, `"paused"`) {
		t.Errorf("address still paused: %s", text)
	}
}

func TestMCPReportTools(t *testing.T) {
	m := startMCP(t)
	m.a.signIn()
	cs, err := m.connect(m.full.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	hour := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	if _, err := m.a.pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, sent, delivered) VALUES ($1, 'gmail', 'example.com', 10, 9)`, hour); err != nil {
		t.Fatal(err)
	}
	var shared, private SavedReport
	m.a.do(http.MethodPost, "/v1/reports", `{"name":"Shared","shared":true,"definition":{"dataset":"deliveries","metrics":["sent"],"dimensions":["provider"],"window":"24h"}}`, http.StatusCreated, &shared)
	m.a.do(http.MethodPost, "/v1/reports", `{"name":"Private","definition":{"dataset":"deliveries","metrics":["sent"],"window":"24h"}}`, http.StatusCreated, &private)

	text, isErr := call(t, cs, "list_report_fields", map[string]any{})
	if isErr || !strings.Contains(text, `"tls_reports"`) {
		t.Fatalf("list_report_fields: %s", text)
	}
	text, isErr = call(t, cs, "query_report", map[string]any{"dataset": "deliveries", "metrics": []string{"sent"}, "dimensions": []string{"provider"}, "window": "24h"})
	if isErr || !strings.Contains(text, `"columns":["provider","provider_id","sent"]`) || !strings.Contains(text, `"rows":[["Gmail","gmail","10"]]`) {
		t.Fatalf("query_report: %s", text)
	}
	if text, isErr = call(t, cs, "query_report", map[string]any{"dataset": "deliveries", "metrics": []string{"opens"}, "window": "24h"}); !isErr || !strings.Contains(text, "opens") {
		t.Fatalf("query_report with an unknown metric: %v %s", isErr, text)
	}
	text, isErr = call(t, cs, "list_reports", map[string]any{})
	if isErr || !strings.Contains(text, shared.Id) || strings.Contains(text, private.Id) || !strings.Contains(text, "builtin-tls-by-provider") {
		t.Fatalf("list_reports: %s", text)
	}
	if text, isErr = call(t, cs, "run_report", map[string]any{"id": shared.Id}); isErr || !strings.Contains(text, `["Gmail","gmail","10"]`) {
		t.Fatalf("run_report: %s", text)
	}
	if text, isErr = call(t, cs, "run_report", map[string]any{"id": private.Id}); !isErr || text != "no such report" {
		t.Fatalf("run_report of a private report: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "run_report", map[string]any{"id": "builtin-deliveries-by-provider"}); isErr || !strings.Contains(text, "sent_previous") {
		t.Fatalf("run_report of a built-in: %s", text)
	}
}
