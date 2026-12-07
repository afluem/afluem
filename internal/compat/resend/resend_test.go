package resend_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/afluem/afluem/internal/compat/compattest"
)

type client struct {
	t  *testing.T
	in *compattest.Instance
}

func (c client) do(method, path, key, body string, headers map[string]string) (int, http.Header, map[string]any) {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.in.URL+"/compat/resend"+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(b) > 0 && b[0] == '{' {
		if err := json.Unmarshal(b, &out); err != nil {
			c.t.Fatalf("%s: %v", b, err)
		}
	}
	return resp.StatusCode, resp.Header, out
}

// resendError checks the answer is Resend's error shape with name.
func resendError(t *testing.T, status int, body map[string]any, wantStatus int, name string) {
	t.Helper()
	if status != wantStatus || body["name"] != name || body["statusCode"] != float64(wantStatus) || body["message"] == "" {
		t.Fatalf("%d %v, want %d %s", status, body, wantStatus, name)
	}
}

const ana = `{"from":"Acme <billing@example.com>","to":"ana@example.org","subject":"Receipt","text":"Paid."}`

func messages(t *testing.T, in *compattest.Instance) int {
	t.Helper()
	var n int
	if err := in.Pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestKeysTravelAsBearerAndAreCheckedFirst(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	status, _, body := c.do(http.MethodPost, "/emails", "", ana, nil)
	resendError(t, status, body, http.StatusUnauthorized, "missing_api_key")
	status, _, body = c.do(http.MethodPost, "/emails", "re_123", ana, nil)
	resendError(t, status, body, http.StatusForbidden, "invalid_api_key")
	if messages(t, in) != 0 {
		t.Fatal("a refused key queued mail")
	}
	status, _, body = c.do(http.MethodGet, "/domains", in.Sending, "", nil)
	resendError(t, status, body, http.StatusUnauthorized, "restricted_api_key")
	status, _, body = c.do(http.MethodPost, "/domains", in.Member, `{"name":"news.example.com"}`, nil)
	resendError(t, status, body, http.StatusForbidden, "invalid_access")
}

func TestSendTakesResendFieldsIntoTheOneSendPath(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	status, _, body := c.do(http.MethodPost, "/emails", in.Sending, `{"from":"Acme <billing@example.com>","to":["ana@example.org"],"cc":"bia@example.org","bcc":["tiago.ferraz@example.org"],
		"reply_to":["help@example.com"],"subject":"Receipt","html":"<p>Paid.</p>","headers":{"X-Invoice":"42"},"tags":[{"name":"kind","value":"receipt"}],
		"attachments":[{"filename":"receipt.txt","content":"`+base64.StdEncoding.EncodeToString([]byte("paid"))+`"}]}`, nil)
	if status != http.StatusOK || body["id"] == nil {
		t.Fatalf("%d %v", status, body)
	}
	if n := messages(t, in); n != 3 {
		t.Fatalf("%d queued, want one per recipient", n)
	}
	var raw string
	if err := in.Pool.QueryRow(t.Context(), `SELECT convert_from(b.raw, 'UTF8') FROM mta_queue q JOIN mta_bodies b ON b.id = q.body_id LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Cc: <bia@example.org>", "Reply-To: <help@example.com>", "X-Invoice: 42", "multipart/mixed", "filename=receipt.txt", "cGFpZA=="} {
		if !strings.Contains(raw, want) {
			t.Errorf("message lacks %q", want)
		}
	}
	if strings.Contains(raw, "tiago.ferraz") {
		t.Error("the message names a bcc recipient")
	}

	status, _, got := c.do(http.MethodGet, "/emails/"+body["id"].(string), in.Admin, "", nil)
	if status != http.StatusOK || got["object"] != "email" || got["subject"] != "Receipt" || got["last_event"] != "queued" || got["from"] != "Acme <billing@example.com>" {
		t.Fatalf("%d %v", status, got)
	}
}

func TestSendRefusesWhatAfluemDoesNotDoIn501(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	for _, b := range []string{
		`{"from":"billing@example.com","to":"ana@example.org","subject":"Later","text":"x","scheduled_at":"in 1 min"}`,
		`{"from":"billing@example.com","to":"ana@example.org","template":{"id":"welcome"}}`,
	} {
		status, _, body := c.do(http.MethodPost, "/emails", in.Sending, b, nil)
		resendError(t, status, body, http.StatusNotImplemented, "not_implemented")
		if !strings.Contains(body["message"].(string), "https://mail.example.com/docs/guides/compatibility/") {
			t.Errorf("no coverage link: %v", body["message"])
		}
	}
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/audiences"}, {http.MethodPost, "/broadcasts"}, {http.MethodPost, "/emails/x/cancel"},
		{http.MethodPatch, "/emails/x"}, {http.MethodDelete, "/domains/x"}, {http.MethodGet, "/emails"},
	} {
		status, _, body := c.do(r.method, r.path, in.Admin, "{}", nil)
		resendError(t, status, body, http.StatusNotImplemented, "not_implemented")
	}
	if messages(t, in) != 0 {
		t.Fatal("a refused send queued mail")
	}
}

func TestSendAnswersValidationAndIdempotencyAsResend(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	status, _, body := c.do(http.MethodPost, "/emails", in.Sending, `{"from":"billing@example.com","to":"ana@example.org","text":"x"}`, nil)
	resendError(t, status, body, http.StatusUnprocessableEntity, "validation_error")
	status, _, body = c.do(http.MethodPost, "/emails", in.Sending, `{"from":"billing@example.net","to":"ana@example.org","subject":"x","text":"x"}`, nil)
	resendError(t, status, body, http.StatusForbidden, "validation_error")

	idem := map[string]string{"Idempotency-Key": "order-1"}
	status, _, first := c.do(http.MethodPost, "/emails", in.Sending, ana, idem)
	status2, _, again := c.do(http.MethodPost, "/emails", in.Sending, ana, idem)
	if status != http.StatusOK || status2 != http.StatusOK || first["id"] != again["id"] || messages(t, in) != 1 {
		t.Fatalf("%v %v", first, again)
	}
	status, _, body = c.do(http.MethodPost, "/emails", in.Sending, strings.Replace(ana, "Paid.", "Due.", 1), idem)
	resendError(t, status, body, http.StatusConflict, "invalid_idempotent_request")
	status, _, body = c.do(http.MethodPost, "/emails", in.Sending, ana, map[string]string{"Idempotency-Key": strings.Repeat("k", 257)})
	resendError(t, status, body, http.StatusBadRequest, "invalid_idempotency_key")

	c.do(http.MethodPost, "/emails", in.Limited, ana, nil)
	status, header, body := c.do(http.MethodPost, "/emails", in.Limited, ana, nil)
	resendError(t, status, body, http.StatusTooManyRequests, "rate_limit_exceeded")
	if header.Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
}

func TestBatchIsStrictOrPermissive(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	bad := `{"from":"billing@example.com","to":"nobody","subject":"x","text":"x"}`
	status, _, body := c.do(http.MethodPost, "/emails/batch", in.Sending, "["+ana+","+bad+"]", nil)
	resendError(t, status, body, http.StatusUnprocessableEntity, "validation_error")
	if !strings.HasPrefix(body["message"].(string), "emails[1]: ") || messages(t, in) != 0 {
		t.Fatalf("strict: %v", body)
	}
	status, _, body = c.do(http.MethodPost, "/emails/batch", in.Sending, "["+ana+","+bad+"]", map[string]string{"x-batch-validation": "permissive"})
	data, _ := body["data"].([]any)
	errs, _ := body["errors"].([]any)
	if status != http.StatusOK || len(data) != 1 || len(errs) != 1 || errs[0].(map[string]any)["index"] != float64(1) || messages(t, in) != 1 {
		t.Fatalf("permissive: %d %v", status, body)
	}
}

func TestAttachmentsByURLRefusePrivateAddresses(t *testing.T) {
	file := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.7"))
	}))
	defer file.Close()
	send := `{"from":"billing@example.com","to":"ana@example.org","subject":"Invoice","text":"Attached.","attachments":[{"path":"` + file.URL + `/invoices/42"}]}`

	in := compattest.Start(t, compattest.Options{})
	status, _, body := client{t, in}.do(http.MethodPost, "/emails", in.Sending, send, nil)
	resendError(t, status, body, http.StatusUnprocessableEntity, "invalid_attachment")

	open := compattest.Start(t, compattest.Options{Fetch: file.Client()})
	status, _, body = client{t, open}.do(http.MethodPost, "/emails", open.Sending, send, nil)
	if status != http.StatusOK {
		t.Fatalf("%d %v", status, body)
	}
	var raw string
	if err := open.Pool.QueryRow(t.Context(), `SELECT convert_from(raw, 'UTF8') FROM mta_bodies`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, "Content-Type: application/pdf") || !strings.Contains(raw, "filename=42") {
		t.Fatalf("attachment:\n%s", raw)
	}
}

func TestDomainsAndKeysActAsTheKeysOwner(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	status, _, d := c.do(http.MethodPost, "/domains", in.Admin, `{"name":"news.example.com","region":"us-east-1"}`, nil)
	if status != http.StatusOK || d["status"] != "not_started" || len(d["records"].([]any)) == 0 {
		t.Fatalf("%d %v", status, d)
	}
	id := d["id"].(string)
	status, _, body := c.do(http.MethodPatch, "/domains/"+id, in.Member, `{"click_tracking":true}`, nil)
	resendError(t, status, body, http.StatusForbidden, "invalid_access")
	if status, _, body = c.do(http.MethodPatch, "/domains/"+id, in.Admin, `{"click_tracking":true}`, nil); status != http.StatusOK || body["id"] != id {
		t.Fatalf("%d %v", status, body)
	}
	status, _, v := c.do(http.MethodPost, "/domains/"+id+"/verify", in.Member, "", nil)
	if status != http.StatusOK || v["id"] != id {
		t.Fatalf("%d %v", status, v)
	}
	_, _, got := c.do(http.MethodGet, "/domains/"+id, in.Member, "", nil)
	if got["status"] != "failed" || got["click_tracking"] != true {
		t.Fatalf("after a check with no records: %v", got)
	}
	status, _, list := c.do(http.MethodGet, "/domains?limit=1", in.Member, "", nil)
	if status != http.StatusOK || list["object"] != "list" || list["has_more"] != true || len(list["data"].([]any)) != 1 {
		t.Fatalf("%d %v", status, list)
	}
	status, _, body = c.do(http.MethodPost, "/domains", in.Admin, `{"name":"in.example.com","capabilities":{"receiving":"enabled"}}`, nil)
	resendError(t, status, body, http.StatusNotImplemented, "not_implemented")

	status, _, k := c.do(http.MethodPost, "/api-keys", in.Member, `{"name":"ci"}`, nil)
	if status != http.StatusOK || !strings.HasPrefix(k["token"].(string), "afl_") {
		t.Fatalf("%d %v", status, k)
	}
	var owner, permission string
	if err := in.Pool.QueryRow(t.Context(), `SELECT created_by::text, permission FROM api_keys WHERE id = $1`, k["id"]).Scan(&owner, &permission); err != nil {
		t.Fatal(err)
	}
	if owner != in.MemberUser.ID.String() || permission != "sending_access" {
		t.Fatalf("owner %s permission %s", owner, permission)
	}
	_, _, keys := c.do(http.MethodGet, "/api-keys", in.Admin, "", nil)
	if n := len(keys["data"].([]any)); n != 5 {
		t.Fatalf("%d keys", n)
	}
	var adminKey string
	if err := in.Pool.QueryRow(t.Context(), `SELECT id::text FROM api_keys WHERE name = 'sending'`).Scan(&adminKey); err != nil {
		t.Fatal(err)
	}
	status, _, body = c.do(http.MethodDelete, "/api-keys/"+adminKey, in.Member, "", nil)
	resendError(t, status, body, http.StatusForbidden, "invalid_access")
	status, _, body = c.do(http.MethodDelete, "/api-keys/"+k["id"].(string), in.Member, "", nil)
	if status != http.StatusOK || body["deleted"] != true {
		t.Fatalf("%d %v", status, body)
	}
	status, _, body = c.do(http.MethodPost, "/emails", k["token"].(string), ana, nil)
	resendError(t, status, body, http.StatusForbidden, "invalid_api_key")
}

func TestTheRequestLogNamesTheProvider(t *testing.T) {
	in := compattest.Start(t, compattest.Options{Log: true})
	c := client{t, in}
	_, _, sent := c.do(http.MethodPost, "/emails", in.Sending, ana, nil)
	c.do(http.MethodPost, "/emails", "afl_wrong", ana, nil)
	in.Requests.Flush(t.Context())
	var source, operation, actor, auth string
	var ids []string
	if err := in.Pool.QueryRow(t.Context(), `SELECT source, operation, actor_name, message_ids::text[], request_headers->>'Authorization' FROM request_logs WHERE status = 200`).
		Scan(&source, &operation, &actor, &ids, &auth); err != nil {
		t.Fatal(err)
	}
	if source != "api_key" || operation != "resend.sendEmail" || actor != "sending" || len(ids) != 1 || ids[0] != sent["id"] || auth != "[redacted]" {
		t.Fatalf("%s %s %s %v %s", source, operation, actor, ids, auth)
	}
	var refused int
	if err := in.Pool.QueryRow(t.Context(), `SELECT count(*) FROM request_logs WHERE status = 403 AND operation = 'resend' AND actor_type = ''`).Scan(&refused); err != nil || refused != 1 {
		t.Fatalf("refused %d %v", refused, err)
	}
}
