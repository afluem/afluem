package httpapi

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	_ "github.com/afluem/afluem/internal/compat/all"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/webhooks"
)

func TestWebhookEndpoints(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	a := &api{t: t, pool: pool, h: New(Deps{Pool: pool, Secrets: box})}

	var list WebhookList
	a.do(http.MethodGet, "/v1/webhooks", "", http.StatusOK, &list)
	if list.Data == nil || len(list.Data) != 0 {
		t.Fatalf("list %+v", list)
	}
	for _, body := range []string{
		`{"url":"http://hooks.example.com/a","events":["message.*"]}`,
		`{"url":"https://user:pw@hooks.example.com/a","events":["message.*"]}`,
		`{"url":"https://localhost/a","events":["message.*"]}`,
		`{"url":"https://127.0.0.1/a","events":["message.*"]}`,
		`{"url":"https://169.254.169.254/latest/meta-data","events":["message.*"]}`,
		`{"url":"https://[::1]/a","events":["message.*"]}`,
		`{"url":"https://10.0.0.5/a","events":["message.*"]}`,
		`{"url":"https://100.64.0.1/a","events":["message.*"]}`,
		`{"url":"https://[fd00::1]/a","events":["message.*"]}`,
		`{"url":"https://hooks.example.com/a","events":[]}`,
		`{"url":"https://hooks.example.com/a","events":["message.read"]}`,
		`{"url":"https://hooks.example.com/a","events":["message.*"],"format":"mailchimp"}`,
		`{"url":"https://hooks.example.com/a","events":["message.unsubscribed"],"format":"resend"}`,
		`{"url":"https://hooks.example.com/` + strings.Repeat("a", 2048) + `","events":["message.*"]}`,
	} {
		a.do(http.MethodPost, "/v1/webhooks", body, http.StatusBadRequest, nil)
	}

	var created WebhookCreated
	a.do(http.MethodPost, "/v1/webhooks", `{"url":"https://hooks.example.com/afluem","events":["message.returned","message.delivered","message.returned"]}`, http.StatusCreated, &created)
	if !strings.HasPrefix(created.Secret, "whsec_") || len(created.Secret) != len("whsec_")+44 ||
		created.SecretHint != "whsec_..."+created.Secret[len(created.Secret)-4:] || created.Status != WebhookCreatedStatusEnabled ||
		strings.Join(created.Events, ",") != "message.delivered,message.returned" || created.Retry.Tries != 5 || created.Retry.WindowSeconds != 86400 ||
		created.Format != WebhookFormatAfluem {
		t.Fatalf("created %+v", created)
	}
	var sealed []byte
	if err := pool.QueryRow(t.Context(), `SELECT secret FROM webhooks`).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte(created.Secret[6:])) {
		t.Fatalf("the secret is stored in the clear: %v", err)
	}
	plain, err := box.Open(sealed, webhooks.SecretLabel(created.Id))
	if err != nil || string(plain) != created.Secret {
		t.Fatalf("the sealed secret does not open to the shown one: %v", err)
	}

	var all WebhookCreated
	a.do(http.MethodPost, "/v1/webhooks", `{"url":"https://crm.example.net/hooks","events":["message.complained","message.*"],"format":"resend"}`, http.StatusCreated, &all)
	if strings.Join(all.Events, ",") != "message.*" || all.Secret == created.Secret || all.Format != WebhookFormatResend || !strings.HasPrefix(all.Secret, "whsec_") {
		t.Fatalf("all %+v", all)
	}

	var got Webhook
	a.do(http.MethodGet, "/v1/webhooks/"+created.Id, "", http.StatusOK, &got)
	if got.Id != created.Id || got.Url != "https://hooks.example.com/afluem" || got.Status != WebhookStatusEnabled {
		t.Fatalf("got %+v", got)
	}
	a.do(http.MethodGet, "/v1/webhooks", "", http.StatusOK, &list)
	for _, w := range list.Data {
		if strings.Contains(w.SecretHint, created.Secret[6:20]) {
			t.Fatal("the list carries the secret")
		}
	}
	if len(list.Data) != 2 || list.Data[0].Id != created.Id || list.Data[1].Format != WebhookFormatResend {
		t.Fatalf("list %+v", list.Data)
	}

	var off Webhook
	a.do(http.MethodPost, "/v1/webhooks/"+created.Id+"/disable", "", http.StatusOK, &off)
	if off.Status != WebhookStatusDisabled || off.DisabledAt == nil || off.DisabledReason == nil || *off.DisabledReason != WebhookDisabledReasonOperator {
		t.Fatalf("disabled %+v", off)
	}
	var again Webhook
	a.do(http.MethodPost, "/v1/webhooks/"+created.Id+"/disable", "", http.StatusOK, &again)
	if !again.DisabledAt.Equal(*off.DisabledAt) {
		t.Fatal("disabling twice moved disabled_at")
	}
	var on Webhook
	a.do(http.MethodPost, "/v1/webhooks/"+created.Id+"/enable", "", http.StatusOK, &on)
	if on.Status != WebhookStatusEnabled || on.DisabledAt != nil || on.DisabledReason != nil {
		t.Fatalf("enabled %+v", on)
	}

	a.do(http.MethodDelete, "/v1/webhooks/"+created.Id, "", http.StatusNoContent, nil)
	a.do(http.MethodDelete, "/v1/webhooks/"+created.Id, "", http.StatusNotFound, nil)
	a.do(http.MethodGet, "/v1/webhooks/"+created.Id, "", http.StatusNotFound, nil)
	a.do(http.MethodGet, "/v1/webhooks/wh_01", "", http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/webhooks/"+uuid.NewString()+"/disable", "", http.StatusNotFound, nil)

	for range webhooks.MaxEndpoints - 1 {
		a.do(http.MethodPost, "/v1/webhooks", `{"url":"https://crm.example.net/hooks","events":["message.*"]}`, http.StatusCreated, nil)
	}
	a.do(http.MethodPost, "/v1/webhooks", `{"url":"https://crm.example.net/hooks","events":["message.*"]}`, http.StatusConflict, nil)
}

func TestWebhookNeedsTheSecretKey(t *testing.T) {
	pool := connectiontest.Database(t)
	a := &api{t: t, pool: pool, h: New(Deps{Pool: pool})}
	a.do(http.MethodPost, "/v1/webhooks", `{"url":"https://hooks.example.com/a","events":["message.*"]}`, http.StatusServiceUnavailable, nil)
}

func TestWebhookPrivateAddressesNeedTheOptIn(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	closed := &api{t: t, pool: pool, h: New(Deps{Pool: pool, Secrets: box})}
	var refused struct{ Detail string }
	closed.do(http.MethodPost, "/v1/webhooks", `{"url":"https://10.0.0.5/a","events":["message.*"]}`, http.StatusBadRequest, &refused)
	if !strings.Contains(refused.Detail, "AFLUEM_WEBHOOK_ALLOW_PRIVATE") {
		t.Fatalf("private without the opt-in: %s", refused.Detail)
	}
	open := &api{t: t, pool: pool, h: New(Deps{Pool: pool, Secrets: box, WebhookAllowPrivate: true})}
	open.do(http.MethodPost, "/v1/webhooks", `{"url":"https://10.0.0.5/a","events":["message.*"]}`, http.StatusCreated, nil)
	open.do(http.MethodPost, "/v1/webhooks", `{"url":"https://127.0.0.1/a","events":["message.*"]}`, http.StatusBadRequest, nil)
}
