package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConsole(t *testing.T) {
	h := Handler(RuntimeConfig{Version: "v0.1.0", PublicURL: "https://mail.example.com", API: "server"})
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if rec := get("/config.js"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `window.__AFLUEM__ = {"version":"v0.1.0","publicUrl":"https://mail.example.com","api":"server"}`) {
		t.Errorf("/config.js: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/", "/settings/domains"} {
		if rec := get(path); rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") || rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: %d %v", path, rec.Code, rec.Header())
		}
	}
	if rec := get("/assets/missing.js"); rec.Code != http.StatusNotFound {
		t.Errorf("missing asset: %d", rec.Code)
	}
}
