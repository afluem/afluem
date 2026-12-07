package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/oauth"

	"github.com/afluem/afluem/internal/retention"
)

func TestCheckRedirectURI(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://app.example.com/callback":                     true,
		"http://127.0.0.1:53682/callback":                      true,
		"http://localhost:6274/oauth/callback":                 true,
		"http://[::1]:8000/cb":                                 true,
		"cursor://anysphere.cursor-mcp/oauth/callback":         true,
		"vscode://vscode.github-authentication/did":            true,
		"com.example.app:/oauth2redirect":                      true,
		"http://app.example.com/callback":                      false,
		"http://127.0.0.1.example.com/cb":                      false,
		"https://app.example.com/cb#frag":                      false,
		"https://ana@app.example.com/cb":                       false,
		"javascript:alert(1)":                                  false,
		"data:text/html,hi":                                    false,
		"file:///etc/passwd":                                   false,
		"/callback":                                            false,
		"https:///callback":                                    false,
		"https://app.example.com/" + strings.Repeat("a", 2000): false,
	} {
		if err := checkRedirectURI(raw); (err == nil) != ok {
			t.Errorf("%.60s: %v", raw, err)
		}
	}
}

func TestRedirectMatchesLoopbackOnAnyPort(t *testing.T) {
	reg := []string{"http://127.0.0.1:33418/callback", "https://app.example.com/cb", "http://localhost/cb?x=1"}
	for given, ok := range map[string]bool{
		"http://127.0.0.1:33418/callback": true,
		"http://127.0.0.1:50001/callback": true,
		"http://127.0.0.1:50001/other":    false,
		"http://localhost:50001/callback": false,
		"http://localhost:9/cb?x=1":       true,
		"http://localhost:9/cb?x=2":       false,
		"https://app.example.com/cb":      true,
		"https://app.example.com:444/cb":  false,
	} {
		if got := oauth.RedirectMatches(reg, given); got != ok {
			t.Errorf("%s: %v", given, got)
		}
	}
}

func (f *oauthFlow) register(body string) (int, map[string]any) {
	f.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	f.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" || rec.Header().Get("Cache-Control") != "no-store" {
		f.t.Errorf("register headers %v", rec.Header())
	}
	return rec.Code, out
}

func TestOAuthRegisterChecksTheMetadata(t *testing.T) {
	f := startOAuth(t)
	for body, want := range map[string]string{
		`nope`: "invalid_client_metadata",
		`{}`:   "invalid_redirect_uri",
		`{"redirect_uris":["http://app.example.com/cb"]}`:                                               "invalid_redirect_uri",
		`{"redirect_uris":["https://a.example/cb"],"token_endpoint_auth_method":"client_secret_basic"}`: "invalid_client_metadata",
		`{"redirect_uris":["https://a.example/cb"],"grant_types":["client_credentials"]}`:               "invalid_client_metadata",
		`{"redirect_uris":["https://a.example/cb"],"response_types":["token"]}`:                         "invalid_client_metadata",
		`{"redirect_uris":["https://a.example/cb"],"scope":"admin"}`:                                    "invalid_client_metadata",
		`{"redirect_uris":["https://a.example/cb"],"client_name":"a\nb"}`:                               "invalid_client_metadata",
		`{"redirect_uris":["https://a.example/cb"],"client_name":"` + strings.Repeat("x", 101) + `"}`:   "invalid_client_metadata",
	} {
		if status, out := f.register(body); status != http.StatusBadRequest || out["error"] != want {
			t.Errorf("%.60s: %d %v", body, status, out)
		}
	}
	status, out := f.register(`{"redirect_uris":["https://a.example/cb"]}`)
	if status != http.StatusCreated || out["client_name"] != "Unnamed client" || out["token_endpoint_auth_method"] != "none" {
		t.Errorf("unnamed: %d %v", status, out)
	}
}

func TestOAuthRegisterBoundsUnusedClients(t *testing.T) {
	f := startOAuth(t)
	if _, err := f.a.pool.Exec(t.Context(), `
INSERT INTO oauth_clients (id, name, redirect_uris, created_at)
SELECT 'cli_old_' || i, 'Old', ARRAY['https://a.example/cb'], now() - interval '2 days' FROM generate_series(1, 5) i`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.pool.Exec(t.Context(), `
INSERT INTO oauth_clients (id, name, redirect_uris, created_at)
SELECT 'cli_new_' || i, 'New', ARRAY['https://a.example/cb'], now() FROM generate_series(1, $1::int - 1) i`, oauth.MaxUnusedClients); err != nil {
		t.Fatal(err)
	}
	if status, out := f.register(`{"redirect_uris":["https://a.example/cb"],"client_name":"Spam"}`); status != http.StatusTooManyRequests || out["error"] != "temporarily_unavailable" {
		t.Errorf("over the bound: %d %v", status, out)
	}
	keep := &retention.Retention{Pool: f.a.pool, Now: time.Now}
	if _, err := keep.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT count(*) FROM oauth_clients WHERE id LIKE 'cli_old_%'`); n != 0 {
		t.Errorf("%d clients unused for a day are kept", n)
	}
	if n := f.count(`SELECT count(*) FROM oauth_clients WHERE id = 'cli_claude_code'`); n != 1 {
		t.Errorf("a client with no grant registered today was deleted")
	}
}

func TestOAuthRegisteredClientSignsInToMCP(t *testing.T) {
	f := startOAuth(t)
	status, out := f.register(`{"client_name":"Claude Code (afluem)","redirect_uris":["http://localhost:33418/callback"],"grant_types":["authorization_code","refresh_token"],"response_types":["code"],"token_endpoint_auth_method":"none"}`)
	id, _ := out["client_id"].(string)
	if status != http.StatusCreated || !strings.HasPrefix(id, oauth.ClientIDPrefix) || len(id) != len(oauth.ClientIDPrefix)+22 {
		t.Fatalf("register: %d %v", status, out)
	}
	redirect := "http://localhost:51234/callback"
	p := valid()
	p.Set("client_id", id)
	p.Set("redirect_uri", redirect)
	if u := f.authorize(p); u.Path != ConsentPath || u.Query().Get("client_id") != id {
		t.Fatalf("authorize on another loopback port: %s", u)
	}
	var c OAuthConsent
	f.a.do(http.MethodGet, "/v1/oauth/consent?"+url.Values{"client_id": {id}, "redirect_uri": {redirect}}.Encode(), "", http.StatusOK, &c)
	if c.ClientName != "Claude Code (afluem)" {
		t.Fatalf("consent %+v", c)
	}
	raw, _ := json.Marshal(map[string]any{"client_id": id, "redirect_uri": redirect, "code_challenge": challengeOf(testVerifier), "code_challenge_method": "S256", "state": "st-1", "allow": true})
	var back OAuthRedirect
	f.a.do(http.MethodPost, "/v1/oauth/consent", string(raw), http.StatusOK, &back)
	u, _ := url.Parse(back.RedirectTo)
	if u.Host != "localhost:51234" {
		t.Fatalf("redirect %s", u)
	}
	form := exchange(u.Query().Get("code"), testVerifier)
	form.Set("client_id", id)
	form.Set("redirect_uri", redirect)
	status, body := f.token(form)
	token, _ := body["access_token"].(string)
	if status != http.StatusOK || token == "" {
		t.Fatalf("token: %d %v", status, body)
	}

	srv := httptest.NewServer(MCP(f.d))
	t.Cleanup(srv.Close)
	m := &mcpServer{t: t, a: f.a, url: srv.URL}
	cs, err := m.connect(token)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	if res, isErr := call(t, cs, "list_domains", map[string]any{}); isErr {
		t.Errorf("list_domains: %s", res)
	}
}
