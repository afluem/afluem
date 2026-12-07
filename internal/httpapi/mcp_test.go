package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/oauth"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	authpkg "github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/secrets"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

type mcpServer struct {
	t        *testing.T
	a        *api
	url      string
	token    string
	sender   ApiKeyCreated
	requests *requestlog.Recorder
}

// grant authorizes a client for the signed-in person of a and answers its
// access token, as the token endpoint stores one.
func grant(t *testing.T, a *api, expires time.Duration) string {
	t.Helper()
	if a.cookie == nil {
		a.signIn()
	}
	token := oauth.AccessTokenPrefix + strings.Repeat("T", 43)
	if _, err := a.pool.Exec(t.Context(), `
WITH c AS (
  INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES ('cli_test', 'Test', ARRAY['http://127.0.0.1/cb'], now()) RETURNING id
), g AS (
  INSERT INTO oauth_grants (client_id, user_id, scope, created_at)
  SELECT c.id, u.id, 'mcp', now() FROM c, users u WHERE u.email = 'ana@example.com' RETURNING id
)
INSERT INTO oauth_tokens (token_hash, grant_id, kind, expires_at) SELECT $1, g.id, 'access', $2 FROM g`, authpkg.TokenHash(token), time.Now().Add(expires)); err != nil {
		t.Fatal(err)
	}
	return token
}

// regrant authorizes cli_test again for ana@example.com and answers the
// new grant's access token.
func regrant(t *testing.T, a *api) string {
	t.Helper()
	token := oauth.AccessTokenPrefix + strings.Repeat("U", 43)
	if _, err := a.pool.Exec(t.Context(), `
WITH g AS (
  INSERT INTO oauth_grants (client_id, user_id, scope, created_at)
  SELECT 'cli_test', u.id, 'mcp', now() FROM users u WHERE u.email = 'ana@example.com' RETURNING id
)
INSERT INTO oauth_tokens (token_hash, grant_id, kind, expires_at) SELECT $1, g.id, 'access', $2 FROM g`, authpkg.TokenHash(token), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return token
}

// send queues an email through POST /v1/emails with key.
func (m *mcpServer) send(key, body string) EmailQueued {
	m.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/emails", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	m.a.h.ServeHTTP(rec, req)
	var out EmailQueued
	if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Data) != 1 {
		m.t.Fatalf("send: %d %s", rec.Code, rec.Body)
	}
	return out
}

func startMCP(t *testing.T) *mcpServer {
	t.Helper()
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	requests := requestlog.NewRecorder(pool, slog.New(slog.DiscardHandler), 4096)
	d := Deps{Pool: pool, Requests: requests, Secrets: box, Hostname: "mail.example.com", PublicURL: "https://mail.example.com/", Enqueuer: &queue.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}}
	srv := httptest.NewServer(MCP(d))
	t.Cleanup(srv.Close)
	m := &mcpServer{t: t, a: &api{t: t, pool: pool, h: New(d)}, url: srv.URL, requests: requests}
	m.a.do(http.MethodPost, "/v1/api-keys", `{"name":"billing"}`, http.StatusCreated, &m.sender)
	m.token = grant(t, m.a, time.Hour)
	return m
}

func (m *mcpServer) connect(token string) (*mcp.ClientSession, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	return c.Connect(m.t.Context(), &mcp.StreamableClientTransport{Endpoint: m.url, HTTPClient: &http.Client{Transport: bearer{token}}, MaxRetries: -1}, nil)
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

func TestMCPTakesOnlyAnOAuthAccessToken(t *testing.T) {
	m := startMCP(t)
	const challenge = `Bearer error="invalid_token", resource_metadata="https://mail.example.com/.well-known/oauth-protected-resource/mcp", scope="mcp"`
	if code, got := m.answer(""); code != http.StatusUnauthorized || !strings.Contains(got, `resource_metadata="https://mail.example.com/.well-known/oauth-protected-resource/mcp"`) {
		t.Errorf("no token: %d %q", code, got)
	}
	for name, token := range map[string]string{"an API key": m.sender.Key, "an unknown token": oauth.AccessTokenPrefix + strings.Repeat("A", 43)} {
		if code, got := m.answer(token); code != http.StatusUnauthorized || got != challenge {
			t.Errorf("%s: %d %q", name, code, got)
		}
	}
	if _, err := m.connect(m.sender.Key); err == nil {
		t.Error("an API key connected")
	}
	cs, err := m.connect(m.token)
	if err != nil {
		t.Fatal(err)
	}
	_ = cs.Close()
}

func TestMCPTools(t *testing.T) {
	m := startMCP(t)
	cs, err := m.connect(m.token)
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
		writes := slices.Contains([]string{"check_domain", "add_domain", "add_suppression", "resume_queue", "retry_queue", "resume_ip"}, tl.Name)
		stops := slices.Contains([]string{"remove_suppression", "pause_queue", "pause_ip"}, tl.Name)
		if readOnly == (writes || stops) || destructive != stops {
			t.Errorf("%s: read only %v, destructive %v", tl.Name, readOnly, destructive)
		}
	}
	slices.Sort(names)
	want := []string{"add_domain", "add_suppression", "check_domain", "get_delivery_stats", "get_dmarc_series", "get_domain", "get_instance", "get_ip", "get_message", "get_queue", "get_sending_limits", "get_suppression",
		"list_dmarc_reports", "list_dmarc_sources", "list_domains", "list_findings", "list_ip_pools", "list_messages", "list_reply_stats", "list_report_fields", "list_reports", "list_source_stats", "list_suppressions", "list_tls_reports", "list_webhooks",
		"pause_ip", "pause_queue", "query_report", "remove_suppression", "resume_ip", "resume_queue", "retry_queue", "run_report"}
	if !slices.Equal(names, want) {
		t.Fatalf("tools %v", names)
	}

	text, isErr := call(t, cs, "list_domains", map[string]any{})
	var domainList DomainList
	if err := json.Unmarshal([]byte(text), &domainList); isErr || err != nil || len(domainList.Data) != 1 || domainList.Data[0].Name != "example.com" {
		t.Fatalf("list_domains %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "get_domain", map[string]any{"id": "missing"}); !isErr || !strings.Contains(text, `{"status":404,"code":"not_found","detail":`) {
		t.Fatalf("get_domain missing: %v %s", isErr, text)
	}

	queued := m.send(m.sender.Key, `{"from":"billing@example.com","to":["ana@example.org"],"subject":"Receipt","text":"Paid."}`)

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
	for _, args := range []map[string]any{
		{"mailbox": []string{"other"}, "sending_domain": []string{"example.com"}, "source": []string{m.sender.Id}, "sort": "created_at"},
		{"ip_pool": []string{"default"}, "window": "1h"},
	} {
		text, isErr = call(t, cs, "list_messages", args)
		if err := json.Unmarshal([]byte(text), &msgs); isErr || err != nil || len(msgs.Data) != 1 {
			t.Errorf("list_messages %v: %v %s", args, isErr, text)
		}
	}
	for _, args := range []map[string]any{{"engagement": []string{"opened"}}, {"mailbox": []string{"gmail"}}, {"ip_pool": []string{"bulk"}}} {
		text, isErr = call(t, cs, "list_messages", args)
		if err := json.Unmarshal([]byte(text), &msgs); isErr || err != nil || len(msgs.Data) != 0 {
			t.Errorf("list_messages %v: %v %s", args, isErr, text)
		}
	}
	if text, isErr = call(t, cs, "list_messages", map[string]any{"engagement": []string{"replied"}}); !isErr || !strings.Contains(text, `"code":"invalid_request"`) {
		t.Errorf("a bad engagement filter: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "list_suppressions", map[string]any{"reason": []string{"soft_bounce"}}); !isErr || !strings.Contains(text, "hard_bounce, complaint or manual") {
		t.Errorf("a bad reason filter: %v %s", isErr, text)
	}
	text, isErr = call(t, cs, "list_source_stats", map[string]any{"window": "1h"})
	var sources SourceStatsList
	if err := json.Unmarshal([]byte(text), &sources); isErr || err != nil || len(sources.Data) != 1 || sources.Data[0].Source.Name != "billing" {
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
	text, isErr = call(t, cs, "get_queue", map[string]any{"mailbox": []string{"other"}, "sending_domain": []string{"example.com"}})
	var queue QueueSnapshot
	if err := json.Unmarshal([]byte(text), &queue); isErr || err != nil || queue.Total != 1 || len(queue.Mailboxes) != 1 || queue.Mailboxes[0].Mailbox.Id != "other" {
		t.Fatalf("get_queue %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "get_queue", map[string]any{"mailbox": []string{"gmail"}}); isErr || !strings.Contains(text, `"total":0`) {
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
	cs, err := m.connect(m.token)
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

	ok("pause_queue", map[string]any{"mailbox": "gmail"}, `"paused_at"`)
	fails("retry_queue", map[string]any{"mailbox": "gmail"}, `"code":"queue_paused"`)
	ok("get_queue", map[string]any{"mailbox": []string{"gmail"}}, `"paused_at"`)
	ok("resume_queue", map[string]any{"mailbox": "gmail"}, `"id":"gmail"`)
	ok("retry_queue", map[string]any{"mailbox": "gmail"}, `"retried":0`)
	if text, _ := call(t, cs, "get_queue", map[string]any{"mailbox": []string{"gmail"}}); strings.Contains(text, `"paused_at"`) {
		t.Errorf("gmail still paused: %s", text)
	}
	fails("pause_queue", map[string]any{"mailbox": "aol"}, "no mailbox aol")

	fails("pause_ip", map[string]any{"address": "203.0.113.9"}, "no sending address 203.0.113.9")
	if _, err := m.a.pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address) SELECT id, 'eni-1', '203.0.113.9' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	ok("pause_ip", map[string]any{"address": "203.0.113.9", "reason": "Listed on zen.spamhaus.org"}, `"pause_reason":"Listed on zen.spamhaus.org"`)
	ok("get_ip", map[string]any{"address": "203.0.113.9"}, `"state":"paused"`)
	ok("resume_ip", map[string]any{"address": "203.0.113.9"}, "203.0.113.9")
	if text, _ := call(t, cs, "get_ip", map[string]any{"address": "203.0.113.9"}); strings.Contains(text, `"paused"`) {
		t.Errorf("address still paused: %s", text)
	}

	if _, err := m.a.pool.Exec(t.Context(), `UPDATE users SET role = 'member'`); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string]map[string]any{
		"add_domain": {"name": "example.org"}, "add_suppression": {"recipient": "dora@example.org"},
		"remove_suppression": {"recipient": "bia@example.org", "topic": "*marketing"}, "pause_queue": {"mailbox": "gmail"},
		"resume_queue": {"mailbox": "gmail"}, "retry_queue": {"mailbox": "gmail"}, "pause_ip": {"address": "203.0.113.9"}, "resume_ip": {"address": "203.0.113.9"},
	} {
		fails(name, args, `{"status":403,"code":"admin_required"`)
	}
	ok("get_suppression", map[string]any{"recipient": "bia@example.org"}, "*marketing")
}

func TestMCPReportTools(t *testing.T) {
	m := startMCP(t)
	m.a.signIn()
	cs, err := m.connect(m.token)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	hour := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	if _, err := m.a.pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, sent, delivered) VALUES ($1, 'gmail', 'example.com', 10, 9)`, hour); err != nil {
		t.Fatal(err)
	}
	var shared, private SavedReport
	m.a.do(http.MethodPost, "/v1/reports", `{"name":"Shared","shared":true,"definition":{"dataset":"deliveries","metrics":["sent"],"dimensions":["mailbox"],"window":"24h"}}`, http.StatusCreated, &shared)
	m.a.do(http.MethodPost, "/v1/reports", `{"name":"Private","definition":{"dataset":"deliveries","metrics":["sent"],"window":"24h"}}`, http.StatusCreated, &private)

	text, isErr := call(t, cs, "list_report_fields", map[string]any{})
	if isErr || !strings.Contains(text, `"tls_reports"`) {
		t.Fatalf("list_report_fields: %s", text)
	}
	text, isErr = call(t, cs, "query_report", map[string]any{"dataset": "deliveries", "metrics": []string{"sent"}, "dimensions": []string{"mailbox"}, "window": "24h"})
	if isErr || !strings.Contains(text, `"columns":["mailbox","mailbox_id","sent"]`) || !strings.Contains(text, `"rows":[["Gmail","gmail","10"]]`) {
		t.Fatalf("query_report: %s", text)
	}
	if text, isErr = call(t, cs, "query_report", map[string]any{"dataset": "deliveries", "metrics": []string{"opens"}, "window": "24h"}); !isErr || !strings.Contains(text, "opens") {
		t.Fatalf("query_report with an unknown metric: %v %s", isErr, text)
	}
	text, isErr = call(t, cs, "list_reports", map[string]any{})
	if isErr || !strings.Contains(text, shared.Id) || !strings.Contains(text, private.Id) || !strings.Contains(text, "00000000-0000-7000-8000-000000000004") {
		t.Fatalf("list_reports: %s", text)
	}
	if text, isErr = call(t, cs, "run_report", map[string]any{"id": shared.Id}); isErr || !strings.Contains(text, `["Gmail","gmail","10"]`) {
		t.Fatalf("run_report: %s", text)
	}
	if text, isErr = call(t, cs, "run_report", map[string]any{"id": private.Id}); isErr {
		t.Fatalf("run_report of the person's private report: %s", text)
	}
	bia := member(t, m.a)
	var hers SavedReport
	bia.do(http.MethodPost, "/v1/reports", `{"name":"Hers","definition":{"dataset":"deliveries","metrics":["sent"],"window":"24h"}}`, http.StatusCreated, &hers)
	if text, isErr = call(t, cs, "run_report", map[string]any{"id": hers.Id}); !isErr || text != `{"status":404,"code":"not_found","detail":"no such report"}` {
		t.Fatalf("run_report of another person's private report: %v %s", isErr, text)
	}
	if text, isErr = call(t, cs, "run_report", map[string]any{"id": "00000000-0000-7000-8000-000000000001"}); isErr || !strings.Contains(text, "sent_previous") {
		t.Fatalf("run_report of a built-in: %s", text)
	}
}
