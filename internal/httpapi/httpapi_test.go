package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	rec := httptest.NewRecorder()
	New(Deps{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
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
		New(Deps{}).ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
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
		"/v1/messages?provider=gmail&sending_domain=example.com&ip_pool=bulk",
		"/v1/stats/metrics?metrics=sent,delivered_rate&group_by=provider&compare=previous_period&trend_points=12&provider=gmail",
		"/v1/stats/metrics?metrics=sent&" + recentRange(),
		"/v1/stats/queue?provider=microsoft_365",
		"/v1/messages/msg_01?window=24h&status=returned&provider=gmail",
		"/v1/domains",
		"/v1/domains/dom_01",
		"/v1/ip-pools",
		"/v1/ips/203.0.113.25",
		"/v1/suppressions/joao@example.org",
		"/v1/webhooks",
		"/v1/settings/instance",
		"/v1/settings/sending-limits",
		"/v1/webhooks/wh_01",
		"/v1/webhooks/wh_01/deliveries?status=retrying&limit=25",
		"/v1/webhooks/wh_01/deliveries/whd_01",
		"/v1/suppressions?q=lena&reason=hard_bounce&limit=25",
		"/v1/stats/replies?class=returned&samples=2&source=key_01",
		"/v1/newsletters",
		"/v1/newsletters?status=in_review",
		"/v1/newsletters/nl_01",
		"/v1/newsletters/nl_01/checks",
		"/v1/newsletters/nl_04/report",
		"/v1/newsletters/nl_04/recipients",
		"/v1/newsletters/nl_04/recipients?outcome=opened&q=rafael&limit=25&cursor=abc",
		"/v1/messages?newsletter=nl_04&status=returned",
		"/v1/messages/msg_NL04X0002?newsletter=nl_04",
		"/v1/newsletter-templates",
		"/v1/topics",
		"/v1/contacts",
		"/v1/contacts?q=lena&topic=Product+updates&status=suppressed&reason=hard_bounce&reason=complaint&limit=25&cursor=abc",
		"/v1/contacts/con_000001",
		"/v1/contact-imports/imp_01",
		"/v1/journeys",
		"/v1/journeys?status=live&q=trial",
		"/v1/journeys/jrn_01",
		"/v1/journeys/jrn_02/checks",
		"/v1/journeys/jrn_01/report",
		"/v1/journeys/jrn_01/enrollments",
		"/v1/journeys/jrn_01/enrollments?state=in_progress&step=stp_03&q=lena&limit=25&cursor=abc",
		"/v1/messages?journey=jrn_01&status=delivered",
		"/v1/messages/msg_JN01X6?journey=jrn_01",
		"/v1/settings/brand",
	} {
		rec := httptest.NewRecorder()
		New(Deps{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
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
		"/v1/newsletters?status=archived",
		"/v1/newsletters/nl_04/recipients?outcome=bounced",
		"/v1/newsletters/nl_04/recipients?limit=0",
		"/v1/newsletters/nl_04/recipients?q=" + strings.Repeat("a", 201),
		"/v1/messages?newsletter=",
		"/v1/messages?newsletter=" + strings.Repeat("n", 101),
		"/v1/contacts?status=bounced",
		"/v1/contacts?reason=spam",
		"/v1/contacts?limit=0",
		"/v1/contacts?limit=101",
		"/v1/journeys?status=ended",
		"/v1/journeys?q=" + strings.Repeat("a", 201),
		"/v1/journeys/jrn_01/enrollments?state=waiting",
		"/v1/journeys/jrn_01/enrollments?limit=0",
		"/v1/messages?journey=",
		"/v1/messages/msg_JN01X6?journey=" + strings.Repeat("j", 101),
		"/v1/providers?limit=0",
		"/v1/providers?limit=101",
	} {
		rec := httptest.NewRecorder()
		New(Deps{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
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
		{http.MethodPost, "/v1/domains/dom_01/check", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/test-sends", `{"to":"ops@example.org","from":"postmaster@mail.example.com","ip_pool":"transactional"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/test-sends", `{"to":"ops@example.org","from":"postmaster@mail.example.com","ip_pool":""}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/queues/microsoft_365/retry", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/queues/microsoft_365/pause", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/queues/microsoft_365/resume", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/webhooks/wh_01/disable", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/webhooks/wh_01/enable", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/webhooks/wh_01/deliveries/whd_01/redeliver", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/suppressions", `{"recipient":"old@example.net","topic":"*"}`, http.StatusNotImplemented},
		{http.MethodDelete, "/v1/suppressions/old@example.net?topic=*", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/domains", `{"name":"mail.example.com"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/ip-pools/pool_02/ips", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/newsletters", `{"template":"product-update","topic":"Product updates"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/newsletters", `{"template":"","topic":"Product updates"}`, http.StatusBadRequest},
		{http.MethodPatch, "/v1/newsletters/nl_01", `{"status":"in_review"}`, http.StatusNotImplemented},
		{http.MethodPatch, "/v1/newsletters/nl_01", `{"status":"sent"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/newsletters/nl_01/approve", `{"version":1,"html":"<p>Hi</p>","text":"Hi"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/newsletters/nl_01/approve", `{"send_at":"2026-12-02T09:00:00Z","version":1,"html":"<p>Hi</p>","text":"Hi"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/newsletters/nl_01/approve", `{"send_at":"2026-12-02T09:00:00Z","local_time":true,"version":1,"html":"<p>Hi</p>","text":"Hi"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/newsletters/nl_01/approve", `{"local_time":true,"version":1,"html":"<p>Hi</p>","text":"Hi"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/newsletters/nl_01/test-sends", `{"to":["ana@example.com"]}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/newsletters/nl_01/test-sends", `{"to":[]}`, http.StatusBadRequest},
		{http.MethodPut, "/v1/settings/brand", `{"name":"Acme","logo":"acme-logo.png","primary_color":"#2451b3","font":"georgia","postal_address":"Acme, 100 Example Street"}`, http.StatusNotImplemented},
		{http.MethodPut, "/v1/settings/brand", `{"name":"Acme","logo":"acme-logo.png","primary_color":"#2451b3","font":"comic","postal_address":"Acme, 100 Example Street"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/contacts", `{"email":"lena@example.org","name":"Lena Hartmann","topics":["Tips"]}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/contacts", `{"email":"lena@example.org","time_zone":"Europe/Berlin","topics":["Tips"]}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/contacts", `{"email":"lena","topics":[]}`, http.StatusBadRequest},
		{http.MethodPatch, "/v1/contacts/con_000001", `{"topics":["Product updates"]}`, http.StatusNotImplemented},
		{http.MethodPatch, "/v1/contacts/con_000001", `{"time_zone":"Asia/Tokyo"}`, http.StatusNotImplemented},
		{http.MethodPatch, "/v1/contacts/con_000001", `{}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/contact-imports", `{"file_name":"trial-signups-nov.csv","csv":"email\nlena@example.org\n"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/contact-imports", `{"file_name":"trial-signups-nov.csv","csv":""}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/contact-imports/imp_01/confirm", `{"columns":[{"name":"email","field":"email"},{"name":"plan","field":"custom"}],"topics":["Tips"]}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/contact-imports/imp_01/confirm", `{"columns":[{"name":"plan","field":"custom"}],"topics":[]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/contact-imports/imp_01/confirm", `{"columns":[{"name":"email","field":"phone"}],"topics":[]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/journeys", `{"template":"win_back"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/journeys", `{"prompt":"Win back the trials that canceled"}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/journeys", `{"name":"Win back"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/journeys", `{"template":"loop"}`, http.StatusBadRequest},
		{http.MethodPatch, "/v1/journeys/jrn_02", `{"version":3,"status":"in_review"}`, http.StatusNotImplemented},
		{http.MethodPatch, "/v1/journeys/jrn_02", `{"version":3,"steps":[{"id":"stp_02","kind":"wait","by":"Ana Souza","updated_at":"2026-11-30T14:37:12Z","wait_hours":48}]}`, http.StatusNotImplemented},
		{http.MethodPatch, "/v1/journeys/jrn_02", `{"name":"Win back"}`, http.StatusBadRequest},
		{http.MethodPatch, "/v1/journeys/jrn_02", `{"version":3,"status":"live"}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/journeys/jrn_02/activate", `{"version":3,"emails":[{"step_id":"stp_01","html":"<p>Hi</p>","text":"Hi"}]}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/journeys/jrn_02/activate", `{"version":3,"include_existing":true,"emails":[{"step_id":"stp_01","html":"<p>Hi</p>","text":"Hi"}]}`, http.StatusNotImplemented},
		{http.MethodPost, "/v1/journeys/jrn_02/activate", `{"version":3,"emails":[]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/journeys/jrn_02/activate", `{"version":3,"emails":[{"step_id":"stp_01","html":"","text":"Hi"}]}`, http.StatusBadRequest},
		{http.MethodPost, "/v1/journeys/jrn_01/pause", ``, http.StatusNotImplemented},
		{http.MethodPost, "/v1/journeys/jrn_04/resume", ``, http.StatusNotImplemented},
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
		New(Deps{}).ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s %s: %d %s", tc.method, tc.path, tc.body, rec.Code, rec.Body)
		}
	}
}
