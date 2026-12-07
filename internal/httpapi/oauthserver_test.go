package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/oauth"

	"github.com/afluem/afluem/internal/connection/connectiontest"
)

const (
	testClient   = "cli_claude_code"
	testRedirect = "http://127.0.0.1:53682/callback"
	testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
)

func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type oauthFlow struct {
	t     *testing.T
	a     *api
	h     http.Handler
	d     Deps
	state string
}

func startOAuth(t *testing.T) *oauthFlow {
	t.Helper()
	pool := connectiontest.Database(t)
	d := Deps{Pool: pool, PublicURL: "https://mail.example.com"}
	f := &oauthFlow{t: t, a: &api{t: t, pool: pool, h: New(d)}, h: OAuth(d), d: d, state: "st-1"}
	if _, err := pool.Exec(t.Context(), `INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES ($1, 'Claude Code', ARRAY[$2], now())`, testClient, testRedirect); err != nil {
		t.Fatal(err)
	}
	return f
}

// authorize answers where /oauth/authorize sends the browser.
func (f *oauthFlow) authorize(params url.Values) *url.URL {
	f.t.Helper()
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+params.Encode(), nil))
	if rec.Code != http.StatusFound {
		f.t.Fatalf("authorize: %d %s", rec.Code, rec.Body)
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		f.t.Fatal(err)
	}
	return u
}

func valid() url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {testClient}, "redirect_uri": {testRedirect},
		"code_challenge": {challengeOf(testVerifier)}, "code_challenge_method": {"S256"},
		"scope": {"mcp"}, "resource": {"https://mail.example.com/mcp"}, "state": {"st-1"},
	}
}

// consent answers the consent of the signed-in person and where it sends
// the browser.
func (f *oauthFlow) consent(allow bool, edit func(map[string]any)) *url.URL {
	f.t.Helper()
	body := map[string]any{
		"client_id": testClient, "redirect_uri": testRedirect, "code_challenge": challengeOf(testVerifier),
		"code_challenge_method": "S256", "scope": "mcp", "resource": "https://mail.example.com/mcp", "state": f.state, "allow": allow,
	}
	if edit != nil {
		edit(body)
	}
	raw, _ := json.Marshal(body)
	var out OAuthRedirect
	f.a.do(http.MethodPost, "/v1/oauth/consent", string(raw), http.StatusOK, &out)
	u, err := url.Parse(out.RedirectTo)
	if err != nil {
		f.t.Fatal(err)
	}
	return u
}

func (f *oauthFlow) token(form url.Values) (int, map[string]any) {
	f.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	f.h.ServeHTTP(rec, req)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Header().Get("Cache-Control") != "no-store" && rec.Code != http.StatusMethodNotAllowed {
		f.t.Errorf("token answer without no-store: %v", rec.Header())
	}
	return rec.Code, body
}

// tokens runs the whole flow and answers the access and refresh tokens.
func (f *oauthFlow) tokens() (access, refresh string) {
	f.t.Helper()
	code := f.consent(true, nil).Query().Get("code")
	status, body := f.token(exchange(code, testVerifier))
	access, _ = body["access_token"].(string)
	refresh, _ = body["refresh_token"].(string)
	if status != http.StatusOK || access == "" || refresh == "" {
		f.t.Fatalf("tokens: %d %v", status, body)
	}
	return access, refresh
}

func refreshWith(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {testClient}}
}

func (f *oauthFlow) count(sql string) int {
	f.t.Helper()
	var n int
	if err := f.a.pool.QueryRow(f.t.Context(), sql).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func exchange(code, verifier string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {testClient}, "redirect_uri": {testRedirect}, "code_verifier": {verifier}}
}

func TestOAuthAuthorizeChecksTheRequest(t *testing.T) {
	f := startOAuth(t)
	for name, edit := range map[string]func(url.Values){
		"unknown client":       func(v url.Values) { v.Set("client_id", "cli_other") },
		"unregistered":         func(v url.Values) { v.Set("redirect_uri", "https://evil.example/callback") },
		"no redirect":          func(v url.Values) { v.Del("redirect_uri") },
		"redirect with a path": func(v url.Values) { v.Set("redirect_uri", testRedirect+"/x") },
	} {
		p := valid()
		edit(p)
		if u := f.authorize(p); u.String() != "/authorize?error=invalid_client" {
			t.Errorf("%s: %s", name, u)
		}
	}
	for name, c := range map[string]struct {
		edit func(url.Values)
		want string
	}{
		"implicit":     {func(v url.Values) { v.Set("response_type", "token") }, "unsupported_response_type"},
		"plain PKCE":   {func(v url.Values) { v.Set("code_challenge_method", "plain") }, "invalid_request"},
		"no challenge": {func(v url.Values) { v.Del("code_challenge") }, "invalid_request"},
		"scope":        {func(v url.Values) { v.Set("scope", "mcp admin") }, "invalid_scope"},
		"resource":     {func(v url.Values) { v.Set("resource", "https://evil.example/mcp") }, "invalid_target"},
	} {
		p := valid()
		c.edit(p)
		u := f.authorize(p)
		q := u.Query()
		if u.Host != "127.0.0.1:53682" || q.Get("error") != c.want || q.Get("state") != "st-1" || q.Get("iss") != "https://mail.example.com" || q.Has("code") {
			t.Errorf("%s: %s", name, u)
		}
	}
	u := f.authorize(valid())
	if u.Path != ConsentPath || u.Query().Get("client_id") != testClient || u.Query().Get("code_challenge") != challengeOf(testVerifier) || u.Query().Get("state") != "st-1" {
		t.Fatalf("consent: %s", u)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/oauth/authorize", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST authorize: %d", rec.Code)
	}
}

func TestOAuthConsentAndToken(t *testing.T) {
	f := startOAuth(t)
	var c OAuthConsent
	f.a.do(http.MethodGet, "/v1/oauth/consent?"+url.Values{"client_id": {testClient}, "redirect_uri": {testRedirect}}.Encode(), "", http.StatusOK, &c)
	if c.ClientName != "Claude Code" || c.Scope != "mcp" || c.RedirectUri != testRedirect {
		t.Fatalf("consent %+v", c)
	}
	f.a.do(http.MethodGet, "/v1/oauth/consent?"+url.Values{"client_id": {testClient}, "redirect_uri": {"https://evil.example/cb"}}.Encode(), "", http.StatusBadRequest, nil)
	f.a.do(http.MethodPost, "/v1/oauth/consent", `{"client_id":"cli_other","redirect_uri":"`+testRedirect+`","code_challenge":"x","code_challenge_method":"S256","allow":true}`, http.StatusBadRequest, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/oauth/consent", strings.NewReader(`{}`))
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(f.a.cookie)
	f.a.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("a consent from another origin: %d", rec.Code)
	}

	denied := f.consent(false, nil).Query()
	if denied.Get("error") != "access_denied" || denied.Get("state") != "st-1" || denied.Has("code") {
		t.Errorf("denied: %v", denied)
	}
	if bad := f.consent(true, func(b map[string]any) { b["scope"] = "admin" }).Query(); bad.Get("error") != "invalid_scope" || bad.Has("code") {
		t.Errorf("a consent to another scope: %v", bad)
	}

	burned := f.consent(true, nil).Query().Get("code")
	if code, body := f.token(exchange(burned, strings.Repeat("a", 43))); code != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("wrong verifier: %d %v", code, body)
	}
	if code, body := f.token(exchange(burned, testVerifier)); code != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("a code after a failed exchange: %d %v", code, body)
	}

	allowed := f.consent(true, nil)
	if allowed.Host != "127.0.0.1:53682" || allowed.Query().Get("iss") != "https://mail.example.com" || allowed.Query().Get("state") != "st-1" {
		t.Fatalf("allowed: %s", allowed)
	}
	code := allowed.Query().Get("code")
	for name, c := range map[string]struct {
		form   url.Values
		status int
		want   string
	}{
		"password grant": {url.Values{"grant_type": {"password"}, "client_id": {testClient}}, http.StatusBadRequest, "unsupported_grant_type"},
		"no client":      {url.Values{"grant_type": {"authorization_code"}, "code": {code}}, http.StatusUnauthorized, "invalid_client"},
		"short verifier": {exchange(code, "short"), http.StatusBadRequest, "invalid_request"},
		"other resource": {func() url.Values {
			v := exchange(code, testVerifier)
			v.Set("resource", "https://evil.example/mcp")
			return v
		}(), http.StatusBadRequest, "invalid_target"},
	} {
		if status, body := f.token(c.form); status != c.status || body["error"] != c.want {
			t.Errorf("%s: %d %v", name, status, body)
		}
	}
	status, body := f.token(exchange(code, testVerifier))
	if status != http.StatusOK || body["token_type"] != "Bearer" || body["scope"] != "mcp" || body["expires_in"] != float64(3600) {
		t.Fatalf("exchange: %d %v", status, body)
	}
	token, _ := body["access_token"].(string)
	if !strings.HasPrefix(token, oauth.AccessTokenPrefix) || len(token) != len(oauth.AccessTokenPrefix)+43 {
		t.Fatalf("token %q", token)
	}
	if status, body := f.token(exchange(code, testVerifier)); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("a code used twice: %d %v", status, body)
	}
	var stored int
	if err := f.a.pool.QueryRow(t.Context(), `SELECT count(*) FROM oauth_tokens WHERE token_hash = sha256($1::bytea)`, []byte(token)).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("the token is stored by hash: %d %v", stored, err)
	}

	late := f.consent(true, nil).Query().Get("code")
	if _, err := oauth.Exchange(t.Context(), f.a.pool, late, testClient, testRedirect, testVerifier, time.Now().Add(11*time.Minute)); !errors.Is(err, oauth.ErrInvalidCode) {
		t.Errorf("an expired code: %v", err)
	}

	rec = httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth/token", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET token: %d", rec.Code)
	}
}

func TestMCPTakesAnOAuthAccessToken(t *testing.T) {
	f := startOAuth(t)
	code := f.consent(true, nil).Query().Get("code")
	_, body := f.token(exchange(code, testVerifier))
	token, _ := body["access_token"].(string)

	srv := httptest.NewServer(MCP(f.d))
	t.Cleanup(srv.Close)
	m := &mcpServer{t: t, a: f.a, url: srv.URL}
	cs, err := m.connect(token)
	if err != nil {
		t.Fatal(err)
	}
	if out, isErr := call(t, cs, "list_domains", map[string]any{}); isErr || !strings.Contains(out, `"data"`) {
		t.Errorf("list_domains: %s", out)
	}
	_ = cs.Close()
	var used bool
	if err := f.a.pool.QueryRow(t.Context(), `SELECT last_used_at IS NOT NULL FROM oauth_grants`).Scan(&used); err != nil || !used {
		t.Errorf("last use: %v %v", used, err)
	}

	for name, sql := range map[string]string{
		"expired": `UPDATE oauth_tokens SET expires_at = now() - interval '1 second'`,
		"revoked": `UPDATE oauth_tokens SET expires_at = now() + interval '1 hour'; UPDATE oauth_grants SET revoked_at = now()`,
	} {
		if _, err := f.a.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
		if code, got := m.answer(token); code != http.StatusUnauthorized || !strings.Contains(got, "resource_metadata") {
			t.Errorf("%s token: %d %q", name, code, got)
		}
	}
	if code, _ := m.answer(oauth.AccessTokenPrefix + strings.Repeat("A", 43)); code != http.StatusUnauthorized {
		t.Errorf("unknown token: %d", code)
	}
}

func TestOAuthRefreshRotatesAndRevokesOnReuse(t *testing.T) {
	f := startOAuth(t)
	_, first := f.tokens()
	if !strings.HasPrefix(first, oauth.RefreshTokenPrefix) {
		t.Fatalf("refresh token %q", first)
	}
	for name, c := range map[string]struct {
		form url.Values
		want string
	}{
		"other client": {func() url.Values { v := refreshWith(first); v.Set("client_id", "cli_other"); return v }(), "invalid_grant"},
		"other scope":  {func() url.Values { v := refreshWith(first); v.Set("scope", "admin"); return v }(), "invalid_scope"},
		"no token":     {refreshWith(""), "invalid_request"},
		"unknown":      {refreshWith(oauth.RefreshTokenPrefix + strings.Repeat("A", 43)), "invalid_grant"},
	} {
		if status, body := f.token(c.form); status != http.StatusBadRequest || body["error"] != c.want {
			t.Errorf("%s: %d %v", name, status, body)
		}
	}

	status, body := f.token(refreshWith(first))
	second, _ := body["refresh_token"].(string)
	access, _ := body["access_token"].(string)
	if status != http.StatusOK || second == "" || second == first || !strings.HasPrefix(access, oauth.AccessTokenPrefix) || body["scope"] != "mcp" {
		t.Fatalf("refresh: %d %v", status, body)
	}
	if status, body := f.token(refreshWith(second)); status != http.StatusOK {
		t.Fatalf("second refresh: %d %v", status, body)
	}

	if status, body := f.token(refreshWith(first)); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("a reused refresh token: %d %v", status, body)
	}
	if n := f.count(`SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL`); n != 0 {
		t.Errorf("a reused refresh token leaves %d grants", n)
	}
	if n := f.count(`SELECT count(*) FROM oauth_tokens`); n != 0 {
		t.Errorf("a reused refresh token leaves %d tokens", n)
	}

	_, late := f.tokens()
	if _, err := f.a.pool.Exec(t.Context(), `UPDATE oauth_tokens SET expires_at = now() - interval '1 second' WHERE kind = 'refresh'`); err != nil {
		t.Fatal(err)
	}
	if status, body := f.token(refreshWith(late)); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("an expired refresh token: %d %v", status, body)
	}
}

func TestOAuthNewGrantReplacesTheClientsOld(t *testing.T) {
	f := startOAuth(t)
	_, old := f.tokens()
	f.tokens()
	if n := f.count(`SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL`); n != 1 {
		t.Errorf("%d grants in force", n)
	}
	if status, body := f.token(refreshWith(old)); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("the replaced grant's refresh token: %d %v", status, body)
	}
}

func TestOAuthRevoke(t *testing.T) {
	f := startOAuth(t)
	access, refresh := f.tokens()
	post := func(form url.Values) (int, string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/oauth/revoke", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		f.h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	for name, c := range map[string]struct {
		form   url.Values
		status int
	}{
		"no token":     {url.Values{"client_id": {testClient}}, http.StatusBadRequest},
		"no client":    {url.Values{"token": {refresh}}, http.StatusUnauthorized},
		"other client": {url.Values{"token": {refresh}, "client_id": {"cli_other"}}, http.StatusUnauthorized},
		"unknown":      {url.Values{"token": {"nope"}, "client_id": {testClient}}, http.StatusOK},
	} {
		if status, body := post(c.form); status != c.status {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	if n := f.count(`SELECT count(*) FROM oauth_tokens`); n != 2 {
		t.Fatalf("a refused revocation left %d tokens", n)
	}
	if status, body := post(url.Values{"token": {access}, "client_id": {testClient}, "token_type_hint": {"access_token"}}); status != http.StatusOK {
		t.Fatalf("revoke: %d %s", status, body)
	}
	if n := f.count(`SELECT count(*) FROM oauth_tokens`); n != 0 {
		t.Errorf("revoking the access token left %d tokens", n)
	}
	if status, body := f.token(refreshWith(refresh)); status != http.StatusBadRequest || body["error"] != "invalid_grant" {
		t.Errorf("refresh after revoke: %d %v", status, body)
	}
}

// TestOAuthRevocationDeletesOnlyTheRevokedGrantsTokens revokes grants
// through a new consent and through /oauth/revoke while another client's
// grant is in force and an older grant is revoked with its tokens still
// stored: only the tokens of the grants each request revoked go.
func TestOAuthRevocationDeletesOnlyTheRevokedGrantsTokens(t *testing.T) {
	f := startOAuth(t)
	f.tokens()
	for _, sql := range []string{
		`INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES ('cli_other', 'Other', ARRAY['http://127.0.0.1/cb'], now())`,
		`INSERT INTO oauth_grants (client_id, user_id, scope, created_at) SELECT 'cli_other', user_id, 'mcp', now() FROM oauth_grants`,
		`INSERT INTO oauth_grants (client_id, user_id, scope, created_at, revoked_at) SELECT 'cli_other', user_id, 'mcp', now(), now() FROM oauth_grants WHERE client_id = 'cli_other'`,
		`INSERT INTO oauth_tokens (token_hash, grant_id, kind, expires_at)
			SELECT sha256(convert_to(id::text || k, 'UTF8')), id, k, now() + interval '1 hour' FROM oauth_grants, unnest(ARRAY['access', 'refresh']) k WHERE client_id = 'cli_other'`,
	} {
		if _, err := f.a.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	other := func() (inForce, revoked int) {
		return f.count(`SELECT count(*) FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id WHERE g.client_id = 'cli_other' AND g.revoked_at IS NULL`),
			f.count(`SELECT count(*) FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id WHERE g.client_id = 'cli_other' AND g.revoked_at IS NOT NULL`)
	}
	access, _ := f.tokens()
	if n := f.count(`SELECT count(*) FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id WHERE g.client_id = '` + testClient + `'`); n != 2 {
		t.Errorf("a new consent leaves %d tokens of the client, want the new grant's 2", n)
	}
	if inForce, revoked := other(); inForce != 2 || revoked != 2 {
		t.Errorf("a new consent left %d tokens of the other client's grant in force and %d of its revoked grant, want 2 and 2", inForce, revoked)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/oauth/revoke", strings.NewReader(url.Values{"token": {access}, "client_id": {testClient}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	f.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	if n := f.count(`SELECT count(*) FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id WHERE g.client_id = '` + testClient + `'`); n != 0 {
		t.Errorf("the revocation left %d tokens of the revoked grant", n)
	}
	if inForce, revoked := other(); inForce != 2 || revoked != 2 {
		t.Errorf("the revocation left %d tokens of the other client's grant in force and %d of its revoked grant, want 2 and 2", inForce, revoked)
	}
}
