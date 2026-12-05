package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOAuthMetadata(t *testing.T) {
	h := OAuthMetadata("https://mail.example.com/")
	get := func(method, path string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec, body
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		rec, m := get(http.MethodGet, path)
		if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "*" || rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%s: %d %v", path, rec.Code, rec.Header())
		}
		if m["resource"] != "https://mail.example.com/mcp" || !same(m["authorization_servers"], "https://mail.example.com") ||
			!same(m["scopes_supported"], "mcp") || !same(m["bearer_methods_supported"], "header") {
			t.Errorf("%s: %v", path, m)
		}
	}
	rec, m := get(http.MethodGet, "/.well-known/oauth-authorization-server")
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("server metadata: %d", rec.Code)
	}
	for field, want := range map[string]string{
		"issuer":                 "https://mail.example.com",
		"authorization_endpoint": "https://mail.example.com/oauth/authorize",
		"token_endpoint":         "https://mail.example.com/oauth/token",
		"registration_endpoint":  "https://mail.example.com/oauth/register",
		"revocation_endpoint":    "https://mail.example.com/oauth/revoke",
	} {
		if m[field] != want {
			t.Errorf("%s = %v, want %s", field, m[field], want)
		}
	}
	if !same(m["code_challenge_methods_supported"], "S256") || !same(m["token_endpoint_auth_methods_supported"], "none") ||
		!same(m["grant_types_supported"], "authorization_code", "refresh_token") || !same(m["response_types_supported"], "code") {
		t.Errorf("server metadata %v", m)
	}
	if _, ok := m["jwks_uri"]; ok {
		t.Error("jwks_uri without keys")
	}
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{http.MethodOptions, "/.well-known/oauth-authorization-server", http.StatusNoContent},
		{http.MethodPost, "/.well-known/oauth-authorization-server", http.StatusMethodNotAllowed},
		{http.MethodPost, "/.well-known/oauth-protected-resource", http.StatusMethodNotAllowed},
		{http.MethodGet, "/.well-known/openid-configuration", http.StatusNotFound},
	} {
		if rec, _ := get(c.method, c.path); rec.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, rec.Code, c.want)
		}
	}
}

func same(v any, want ...string) bool {
	list, ok := v.([]any)
	if !ok || len(list) != len(want) {
		return false
	}
	for i, w := range want {
		if list[i] != w {
			return false
		}
	}
	return true
}
