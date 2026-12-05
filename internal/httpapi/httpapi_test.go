package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/store"
)

var signedIn = Deps{Session: func(*http.Request) (store.User, error) {
	return store.User{Email: "ana@example.com", Name: "ana", Role: "admin"}, nil
}}

func TestHealth(t *testing.T) {
	rec := httptest.NewRecorder()
	New(signedIn).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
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
		New(signedIn).ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		var p Problem
		if rec.Code != tc.status || rec.Header().Get("Content-Type") != "application/problem+json" ||
			json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Status != tc.status || p.Instance == nil || *p.Instance != tc.path {
			t.Errorf("%s %s: %d %q %s", tc.method, tc.path, rec.Code, rec.Header().Get("Content-Type"), rec.Body)
		}
	}
}

func TestMessagingIsNotServed(t *testing.T) {
	for _, path := range []string{"/v1/newsletters", "/v1/journeys", "/v1/contacts", "/v1/topics", "/v1/settings/brand"} {
		rec := httptest.NewRecorder()
		New(signedIn).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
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
		"/v1/stats/metrics",
		"/v1/stats/metrics?metrics=sent,bogus",
		"/v1/stats/metrics?metrics=sent&group_by=country",
		"/v1/stats/metrics?metrics=sent&trend_points=25",
		"/v1/stats/metrics?metrics=sent&window=24h&" + recentRange(),
		"/v1/stats/metrics?metrics=sent&start=" + stamp(time.Now().Add(-time.Hour)),
		"/v1/stats/metrics?metrics=sent&start=" + stamp(time.Now()) + "&end=" + stamp(time.Now().Add(-time.Hour)),
		"/v1/stats/metrics?metrics=sent&start=" + stamp(time.Now().Add(-9*24*time.Hour)) + "&end=" + stamp(time.Now().Add(-8*24*time.Hour)),
		"/v1/stats/replies?class=all",
		"/v1/stats/replies?samples=6",
		"/v1/messages/msg_01?status=bogus",
		"/v1/suppressions?reason=spam",
		"/v1/suppressions?limit=0",
		"/v1/webhooks/wh_01/deliveries?status=lost",
		"/v1/webhooks/wh_01/deliveries?limit=101",
		"/v1/providers?limit=0",
		"/v1/providers?limit=101",
	} {
		rec := httptest.NewRecorder()
		New(signedIn).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}

func stamp(t time.Time) string { return url.QueryEscape(t.UTC().Format(time.RFC3339)) }

func recentRange() string {
	now := time.Now()
	return "start=" + stamp(now.Add(-2*time.Hour)) + "&end=" + stamp(now)
}

func TestWritesCheckTheirBody(t *testing.T) {
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "/v1/test-sends", `{"to":"ops@example.org","from":"postmaster@mail.example.com","ip_pool":"transactional"}`, http.StatusServiceUnavailable},
		{http.MethodPost, "/v1/test-sends", `{"to":"ops@example.org","from":"postmaster@mail.example.com","ip_pool":""}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers", `{"provider":"amazon_ses","mode":"send"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers", `{"provider":"smtp","mode":"observe"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers", `{"provider":"mailgun","mode":"observe"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers/prv_01/verify", `{"credentials":"role","regions":["us-east-1"]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers/prv_01/verify", `{"credentials":"role","role_arn":"afluem-observe","regions":["us-east-1"]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers/prv_01/verify", `{"credentials":"instance","regions":[]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers/prv_01/verify", `{"credentials":"instance","regions":["mars-1"]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers/prv_01/verify", `{"credentials":"keys","regions":["us-east-1"]}`, http.StatusBadRequest},
		{http.MethodPut, "/v1/providers/prv_01/event-stream", `{"route":"kinesis","queue_url":"https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events","configuration_sets":["prod-transactional"]}`, http.StatusBadRequest},
		{http.MethodPut, "/v1/providers/prv_01/event-stream", `{"route":"sns","queue_url":"https://example.net/queue","configuration_sets":["prod-transactional"]}`, http.StatusBadRequest},
		{http.MethodPut, "/v1/providers/prv_01/event-stream", `{"route":"eventbridge","queue_url":"https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events","configuration_sets":[]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers/prv_01/disconnect", `{"account_id":"1234"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/providers/prv_01/disconnect", `{}`, http.StatusBadRequest},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		New(signedIn).ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, rec.Code, rec.Body)
		}
	}
}
