package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealth(t *testing.T) {
	rec := httptest.NewRecorder()
	New().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	var h Health
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &h) != nil || h.Status != Ok || h.Version == "" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestRouteErrorsAreProblems(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/v1/nope", http.StatusNotFound},
		{http.MethodPost, "/v1/health", http.StatusMethodNotAllowed},
	} {
		rec := httptest.NewRecorder()
		New().ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		var p Problem
		if rec.Code != tc.status || rec.Header().Get("Content-Type") != "application/problem+json" ||
			json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Status != tc.status || p.Instance == nil || *p.Instance != tc.path {
			t.Errorf("%s %s: %d %q %s", tc.method, tc.path, rec.Code, rec.Header().Get("Content-Type"), rec.Body)
		}
	}
}
