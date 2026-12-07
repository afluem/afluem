package docsite

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func serve(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestDocs(t *testing.T) {
	h := handler(fstest.MapFS{
		"index.html":            {Data: []byte("home")},
		"404.html":              {Data: []byte("not found")},
		"quickstart/index.html": {Data: []byte("quickstart")},
		"_astro/page.abc.js":    {Data: []byte("js")},
		"empty/.keep":           {Data: []byte("")},
	})
	for _, tc := range []struct {
		target, body, cache string
		code                int
	}{
		{"/docs/", "home", "no-cache", 200},
		{"/docs/quickstart/", "quickstart", "no-cache", 200},
		{"/docs/_astro/page.abc.js", "js", "public, max-age=31536000, immutable", 200},
		{"/docs/missing/", "not found", "no-cache", 404},
		{"/docs/empty/", "not found", "no-cache", 404},
		{"/docs/../go.mod", "not found", "no-cache", 404},
	} {
		rec := serve(h, http.MethodGet, tc.target)
		if rec.Code != tc.code || rec.Body.String() != tc.body || rec.Header().Get("Cache-Control") != tc.cache {
			t.Errorf("%s: %d %q %q", tc.target, rec.Code, rec.Body, rec.Header().Get("Cache-Control"))
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: CSP %q", tc.target, rec.Header().Get("Content-Security-Policy"))
		}
	}
	if rec := serve(h, http.MethodGet, "/docs"); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/docs/" {
		t.Errorf("/docs: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := serve(h, http.MethodGet, "/docs/quickstart"); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "quickstart/" {
		t.Errorf("/docs/quickstart: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := serve(h, http.MethodPost, "/docs/"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rec.Code)
	}
}

func TestDocsNotBuilt(t *testing.T) {
	rec := serve(handler(fstest.MapFS{}), http.MethodGet, "/docs/quickstart/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "just build") {
		t.Errorf("not built: %d %s", rec.Code, rec.Body)
	}
	rec = serve(handler(fstest.MapFS{}), http.MethodGet, "/docs")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/docs/" {
		t.Errorf("not built, /docs: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
