package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEndpoints(t *testing.T) {
	failing := false
	h := Handler(map[string]Check{"database": func(context.Context) error {
		if failing {
			return errors.New("connection refused")
		}
		return nil
	}})
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if rec := get("/livez"); rec.Code != 200 {
		t.Errorf("livez %d", rec.Code)
	}
	if rec := get("/readyz"); rec.Code != 200 {
		t.Errorf("readyz %d %s", rec.Code, rec.Body)
	}
	failing = true
	if rec := get("/readyz"); rec.Code != 503 || !strings.Contains(rec.Body.String(), "connection refused") {
		t.Errorf("readyz failing %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/healthz", "/livez"} {
		if rec := get(path); rec.Code != 200 {
			t.Errorf("%s must not depend on checks: %d", path, rec.Code)
		}
	}
	if rec := get("/metrics"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "go_goroutines") {
		t.Errorf("metrics %d", rec.Code)
	}
}
