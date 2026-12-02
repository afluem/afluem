package httpapi

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/webhooks"
)

func TestWebhookDeliveries(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	codes := []int{}
	got := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got++
		code := http.StatusNoContent
		if len(codes) > 0 {
			code, codes = codes[0], codes[1:]
		}
		w.WriteHeader(code)
	}))
	defer srv.Close()
	a := &api{t: t, pool: pool, h: New(Deps{Pool: pool, Secrets: box, WebhookClient: srv.Client()})}

	hook := func(url string) string {
		id := uuid.New()
		sealed, err := box.Seal([]byte("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"), webhooks.SecretLabel(id.String()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO webhooks (id, url, events, secret, secret_hint, created_at) VALUES ($1, $2, '{message.*}', $3, 'whsec_...SaSw', now())`, id, url, sealed); err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	delivery := func(hook string, event int, state string, age time.Duration) string {
		var id string
		if err := pool.QueryRow(t.Context(), `INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, payload, state, attempts, response_code, next_attempt_at, expires_at, created_at)
			VALUES ($1, $2, 'message.delivered', '{"type":"message.delivered"}', $3, CASE WHEN $3 = 'queued' THEN 0 ELSE 1 END, CASE WHEN $3 = 'delivered' THEN 200 END,
				now() + interval '1 hour', now() - $4::interval + interval '24 hours 15 minutes', now() - $4::interval) RETURNING id::text`,
			hook, event, state, age.String()).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	h := hook(srv.URL + "/afluem?team=ops")
	other := hook("https://hooks.example.net/b")
	ok := delivery(h, 1, "delivered", time.Hour)
	failed := delivery(h, 2, "failed", 2*time.Hour)
	queued := delivery(h, 3, "queued", 10*time.Minute)
	delivery(h, 4, "delivered", 25*time.Hour)
	sending := delivery(h, 6, "sending", 30*time.Minute)
	foreign := delivery(other, 5, "queued", time.Minute)
	if _, err := pool.Exec(t.Context(), `INSERT INTO webhook_attempts (delivery_id, number, started_at, duration_ms, response_code, request_headers, response_status, response_headers, response_body)
		VALUES ($1, 1, now() - interval '1 hour', 42, 200, '[{"name":"webhook-id","value":"x"}]', 'HTTP/1.1 200 OK', '[{"name":"content-type","value":"text/plain"}]', 'thanks')`, ok); err != nil {
		t.Fatal(err)
	}

	var list WebhookDeliveryList
	a.do(http.MethodGet, "/v1/webhooks/"+h+"/deliveries", "", http.StatusOK, &list)
	if list.Total != 4 || len(list.Data) != 4 || list.Data[0].Id != queued || list.Data[1].Id != sending || list.Data[2].Id != ok || list.Data[3].Id != failed ||
		list.Data[0].Status != WebhookDeliveryStatusRetrying || list.Data[2].ResponseCode == nil || *list.Data[2].ResponseCode != 200 {
		t.Fatalf("list %+v", list)
	}
	list = WebhookDeliveryList{}
	a.do(http.MethodGet, "/v1/webhooks/"+h+"/deliveries?status=retrying", "", http.StatusOK, &list)
	if list.Total != 2 || list.Data[0].Id != queued || list.Data[1].Id != sending {
		t.Fatalf("retrying %+v", list)
	}
	list = WebhookDeliveryList{}
	a.do(http.MethodGet, "/v1/webhooks/"+h+"/deliveries?status=delivered&status=failed&limit=1", "", http.StatusOK, &list)
	if list.Total != 2 || len(list.Data) != 1 || list.Data[0].Id != ok || !list.HasMore || list.NextCursor == nil {
		t.Fatalf("first page %+v", list)
	}
	cursor := *list.NextCursor
	list = WebhookDeliveryList{}
	a.do(http.MethodGet, "/v1/webhooks/"+h+"/deliveries?status=delivered&status=failed&limit=1&cursor="+cursor, "", http.StatusOK, &list)
	if len(list.Data) != 1 || list.Data[0].Id != failed || list.HasMore {
		t.Fatalf("second page %+v", list)
	}
	a.do(http.MethodGet, "/v1/webhooks/"+uuid.NewString()+"/deliveries", "", http.StatusNotFound, nil)

	var w Webhook
	a.do(http.MethodGet, "/v1/webhooks/"+h, "", http.StatusOK, &w)
	if w.Deliveries24h != 4 || w.SuccessRate24h == nil || *w.SuccessRate24h != 0.25 || w.LastDeliveryAt == nil || time.Since(*w.LastDeliveryAt) > 11*time.Minute {
		t.Fatalf("stats %+v", w)
	}
	var hooks WebhookList
	a.do(http.MethodGet, "/v1/webhooks", "", http.StatusOK, &hooks)
	for _, x := range hooks.Data {
		if x.Id == other && (x.Deliveries24h != 1 || x.SuccessRate24h == nil || *x.SuccessRate24h != 0) {
			t.Fatalf("other stats %+v", x)
		}
	}

	var d WebhookDeliveryDetail
	a.do(http.MethodGet, "/v1/webhooks/"+h+"/deliveries/"+ok, "", http.StatusOK, &d)
	if d.WebhookId != h || d.Endpoint != srv.URL+"/afluem?team=ops" || d.MaxAttempts != 5 || len(d.AttemptLog) != 1 || d.AttemptLog[0].DurationMs != 42 ||
		d.NextAttemptAt != nil || d.Request.StartLine != "POST /afluem?team=ops HTTP/1.1" || len(d.Request.Headers) != 1 || d.Request.Headers[0].Name != "webhook-id" ||
		d.Request.Body == nil || *d.Request.Body != `{"type": "message.delivered"}` || d.Response == nil || d.Response.StartLine != "HTTP/1.1 200 OK" || *d.Response.Body != "thanks" {
		t.Fatalf("detail %+v", d)
	}
	d = WebhookDeliveryDetail{}
	a.do(http.MethodGet, "/v1/webhooks/"+h+"/deliveries/"+queued, "", http.StatusOK, &d)
	if d.NextAttemptAt == nil || d.Response != nil || len(d.AttemptLog) != 0 {
		t.Fatalf("queued detail %+v", d)
	}
	a.do(http.MethodGet, "/v1/webhooks/"+h+"/deliveries/"+foreign, "", http.StatusNotFound, nil)
	a.do(http.MethodGet, "/v1/webhooks/"+h+"/deliveries/whd_01", "", http.StatusNotFound, nil)

	d = WebhookDeliveryDetail{}
	a.do(http.MethodPost, "/v1/webhooks/"+h+"/deliveries/"+queued+"/redeliver", "", http.StatusOK, &d)
	if got != 1 || d.Status != WebhookDeliveryStatusDelivered || d.Attempts != 1 || len(d.AttemptLog) != 1 || d.AttemptLog[0].Redelivered == nil || !*d.AttemptLog[0].Redelivered ||
		d.Response == nil || d.Response.StartLine != "HTTP/1.1 204 No Content" {
		t.Fatalf("redelivered %+v", d)
	}
	codes = []int{http.StatusBadGateway}
	d = WebhookDeliveryDetail{}
	a.do(http.MethodPost, "/v1/webhooks/"+h+"/deliveries/"+failed+"/redeliver", "", http.StatusOK, &d)
	if got != 2 || d.Status != WebhookDeliveryStatusFailed || d.Attempts != 2 || d.ResponseCode == nil || *d.ResponseCode != http.StatusBadGateway {
		t.Fatalf("failed redelivery %+v", d)
	}
	d = WebhookDeliveryDetail{}
	a.do(http.MethodPost, "/v1/webhooks/"+h+"/deliveries/"+failed+"/redeliver", "", http.StatusOK, &d)
	if got != 3 || d.Status != WebhookDeliveryStatusDelivered || len(d.AttemptLog) != 2 || d.AttemptLog[1].Number != 3 ||
		d.Response == nil || d.Response.StartLine != "HTTP/1.1 204 No Content" {
		t.Fatalf("a failed delivery redelivered: %+v", d)
	}
	a.do(http.MethodPost, "/v1/webhooks/"+h+"/disable", "", http.StatusOK, nil)
	a.do(http.MethodPost, "/v1/webhooks/"+h+"/deliveries/"+ok+"/redeliver", "", http.StatusConflict, nil)
	if got != 3 {
		t.Fatal("a disabled endpoint got a request")
	}
}
