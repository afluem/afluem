package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealth(t *testing.T) {
	rec := httptest.NewRecorder()
	New().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	var h Health
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &h) != nil || h.Status != HealthStatusOk || h.Version == "" {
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

func TestAlphaOperationsAnswerNotImplemented(t *testing.T) {
	for _, path := range []string{
		"/v1/instance",
		"/v1/stats/delivery?window=7d",
		"/v1/stats/sources?limit=5",
		"/v1/stats/replies",
		"/v1/findings",
		"/v1/messages?window=1h&q=lena&status=deferred&status=returned&source=key_01&sort=created_at&limit=25&cursor=abc",
	} {
		rec := httptest.NewRecorder()
		New().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		var p Problem
		if rec.Code != http.StatusNotImplemented || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Status != http.StatusNotImplemented {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}

func TestStatsRejectParamsOutsideTheContract(t *testing.T) {
	for _, path := range []string{
		"/v1/stats/delivery?window=30d",
		"/v1/stats/sources?limit=0",
		"/v1/stats/replies?limit=101",
		"/v1/stats/replies?limit=ten",
		"/v1/messages?window=30d",
		"/v1/messages?status=bounced",
		"/v1/messages?sort=subject",
		"/v1/messages?limit=500",
		"/v1/messages?q=" + strings.Repeat("a", 201),
	} {
		rec := httptest.NewRecorder()
		New().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}
