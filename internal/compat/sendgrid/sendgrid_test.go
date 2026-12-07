package sendgrid_test

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/afluem/suppression"

	"github.com/afluem/afluem/internal/compat/compattest"
	"github.com/afluem/afluem/internal/suppressions"
)

type client struct {
	t  *testing.T
	in *compattest.Instance
}

type answer struct {
	status int
	header http.Header
	raw    []byte
}

func (c client) do(method, path, key string, body []byte, headers map[string]string) answer {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.in.URL+"/compat/sendgrid"+path, bytes.NewReader(body))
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
	return answer{resp.StatusCode, resp.Header, b}
}

func (c client) send(key, body string) answer {
	c.t.Helper()
	return c.do(http.MethodPost, "/v3/mail/send", key, []byte(body), nil)
}

// sgError checks the answer is SendGrid's error shape and returns its
// one error.
func sgError(t *testing.T, a answer, status int) map[string]any {
	t.Helper()
	var body struct {
		Errors []map[string]any `json:"errors"`
	}
	if a.status != status || json.Unmarshal(a.raw, &body) != nil || len(body.Errors) != 1 || body.Errors[0]["message"] == "" {
		t.Fatalf("%d %s, want %d and SendGrid's errors", a.status, a.raw, status)
	}
	if _, ok := body.Errors[0]["field"]; !ok {
		t.Fatalf("%s: the error lacks field", a.raw)
	}
	return body.Errors[0]
}

const ana = `{"personalizations":[{"to":[{"email":"ana@example.org"}]}],"from":{"email":"billing@example.com","name":"Acme"},"subject":"Receipt","content":[{"type":"text/plain","value":"Paid."}]}`

func queued(t *testing.T, in *compattest.Instance) int {
	t.Helper()
	var n int
	if err := in.Pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func raws(t *testing.T, in *compattest.Instance) []string {
	t.Helper()
	rows, err := in.Pool.Query(t.Context(), `SELECT convert_from(b.raw, 'UTF8') FROM mta_queue q JOIN mta_bodies b ON b.id = q.body_id ORDER BY q.created_at, q.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestKeysTravelAsBearerAndAnswerSendGridStatuses(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	sgError(t, c.send("", ana), http.StatusUnauthorized)
	sgError(t, c.send("SG.wrong", ana), http.StatusUnauthorized)
	if queued(t, in) != 0 {
		t.Fatal("a refused key queued mail")
	}
	sgError(t, c.do(http.MethodGet, "/v3/messages/x", in.Sending, nil, nil), http.StatusForbidden)
	sgError(t, c.do(http.MethodDelete, "/v3/suppression/bounces/ana@example.org", in.Member, nil, nil), http.StatusForbidden)
}

func TestEachPersonalizationIsOneMessage(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	a := c.send(in.Sending, `{"personalizations":[
		{"to":[{"email":"ana@example.org","name":"Ana"}],"cc":[{"email":"bia@example.org"}],"substitutions":{"-name-":"Ana"}},
		{"to":[{"email":"tiago.ferraz@example.org"}],"subject":"Your receipt, Tiago","headers":{"X-Invoice":"43"},"substitutions":{"-name-":"Tiago"}}],
		"from":{"email":"billing@example.com","name":"Acme"},"reply_to":{"email":"help@example.com"},"subject":"Receipt for -name-",
		"content":[{"type":"text/plain","value":"Paid, -name-."},{"type":"text/html","value":"<p>Paid, -name-.</p>"}],
		"headers":{"X-Invoice":"42"},"categories":["receipt"],"custom_args":{"order":"42"},
		"attachments":[{"content":"`+base64.StdEncoding.EncodeToString([]byte("paid"))+`","filename":"receipt.txt","type":"text/plain"}],
		"mail_settings":{"bypass_list_management":{"enable":true}},"tracking_settings":{"click_tracking":{"enable":false}}}`)
	if a.status != http.StatusAccepted || len(a.raw) != 0 || a.header.Get("X-Message-Id") == "" {
		t.Fatalf("%d %q %v", a.status, a.raw, a.header)
	}
	got := raws(t, in)
	if len(got) != 3 {
		t.Fatalf("%d queued, want one per recipient of two personalizations", len(got))
	}
	for _, want := range []string{"Subject: Receipt for Ana", "Cc: <bia@example.org>", "Reply-To: <help@example.com>", "X-Invoice: 42", "Paid, Ana.", "filename=receipt.txt"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("the first message lacks %q", want)
		}
	}
	for _, want := range []string{"Subject: Your receipt, Tiago", "X-Invoice: 43", "Paid, Tiago."} {
		if !strings.Contains(got[2], want) {
			t.Errorf("the second personalization lacks %q", want)
		}
	}
	if strings.Contains(got[2], "bia@example.org") {
		t.Error("the second personalization carries the first one's cc")
	}
	var id string
	if err := in.Pool.QueryRow(t.Context(), `SELECT id::text FROM messages ORDER BY created_at, id LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	m := c.do(http.MethodGet, "/v3/messages/"+a.header.Get("X-Message-Id"), in.Admin, nil, nil)
	var msg map[string]any
	if m.status != http.StatusOK || json.Unmarshal(m.raw, &msg) != nil || msg["status"] != "processed" || msg["subject"] == "" || msg["to_email"] == "" {
		t.Fatalf("%d %s", m.status, m.raw)
	}
	sgError(t, c.do(http.MethodGet, "/v3/messages/00000000-0000-0000-0000-000000000000", in.Admin, nil, nil), http.StatusNotFound)
}

func TestAGzippedBodyIsRead(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write([]byte(ana))
	_ = z.Close()
	a := client{t, in}.do(http.MethodPost, "/v3/mail/send", in.Sending, b.Bytes(), map[string]string{"Content-Encoding": "gzip"})
	if a.status != http.StatusAccepted || queued(t, in) != 1 {
		t.Fatalf("%d %s", a.status, a.raw)
	}
}

func TestSandboxModeChecksWithoutSending(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	sandbox := strings.Replace(ana, `"subject"`, `"mail_settings":{"sandbox_mode":{"enable":true}},"subject"`, 1)
	if a := c.send(in.Sending, sandbox); a.status != http.StatusOK {
		t.Fatalf("%d %s", a.status, a.raw)
	}
	e := sgError(t, c.send(in.Sending, strings.Replace(sandbox, `"email":"ana@example.org"`, `"email":"nobody"`, 1)), http.StatusBadRequest)
	if e["field"] != "personalizations.0.to.0.email" {
		t.Fatalf("%v", e)
	}
	if queued(t, in) != 0 {
		t.Fatal("sandbox mode queued mail")
	}
}

func TestSendRefusesWhatAfluemDoesNotDo(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	for field, body := range map[string]string{
		"template_id":                  strings.Replace(ana, `"subject"`, `"template_id":"d-123","subject"`, 1),
		"send_at":                      strings.Replace(ana, `"subject"`, `"send_at":`+itoa(time.Now().Add(time.Hour).Unix())+`,"subject"`, 1),
		"personalizations.0.send_at":   strings.Replace(ana, `}]}]`, `}],"send_at":`+itoa(time.Now().Add(time.Hour).Unix())+`}]`, 1),
		"batch_id":                     strings.Replace(ana, `"subject"`, `"batch_id":"b1","subject"`, 1),
		"mail_settings.footer":         strings.Replace(ana, `"subject"`, `"mail_settings":{"footer":{"enable":true}},"subject"`, 1),
		"tracking_settings.ganalytics": strings.Replace(ana, `"subject"`, `"tracking_settings":{"ganalytics":{"enable":true}},"subject"`, 1),
		"content.0.type":               strings.Replace(ana, `text/plain`, `text/x-amp-html`, 1),
		"content":                      strings.Replace(ana, `,"content":[{"type":"text/plain","value":"Paid."}]`, ``, 1),
		"personalizations.0.to":        strings.Replace(ana, `"to":[{"email":"ana@example.org"}]`, `"to":[]`, 1),
		"from.email":                   strings.Replace(ana, `"from":{"email":"billing@example.com","name":"Acme"},`, ``, 1),
		"subject":                      strings.Replace(ana, `"subject":"Receipt",`, ``, 1),
		"reply_to":                     strings.Replace(ana, `"subject"`, `"reply_to":{"email":"a@example.com"},"reply_to_list":[{"email":"b@example.com"}],"subject"`, 1),
		"categories":                   strings.Replace(ana, `"subject"`, `"categories":["1","2","3","4","5","6","7","8","9","10","11"],"subject"`, 1),
		"attachments.0.content_id":     strings.Replace(ana, `"subject"`, `"attachments":[{"content":"cGFpZA==","filename":"logo.png","disposition":"inline"}],"subject"`, 1),
		"attachments.0.content":        strings.Replace(ana, `"subject"`, `"attachments":[{"content":"%%%","filename":"logo.png"}],"subject"`, 1),
		"personalizations.0":           strings.Replace(ana, `"subject"`, `"headers":{"Received":"forged"},"subject"`, 1),
	} {
		e := sgError(t, c.send(in.Sending, body), http.StatusBadRequest)
		if e["field"] != field {
			t.Errorf("%s: field %v: %v", field, e["field"], e["message"])
		}
	}
	past := strings.Replace(ana, `"subject"`, `"send_at":`+itoa(time.Now().Add(-time.Minute).Unix())+`,"subject"`, 1)
	if a := c.send(in.Sending, past); a.status != http.StatusAccepted {
		t.Fatalf("a past send_at: %d %s", a.status, a.raw)
	}
	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/v3/marketing/contacts"}, {http.MethodGet, "/v3/templates"}, {http.MethodGet, "/v3/suppression/invalid_emails"},
		{http.MethodDelete, "/v3/suppression/bounces"}, {http.MethodPost, "/v3/mail/batch"},
	} {
		e := sgError(t, c.do(r.method, r.path, in.Admin, []byte("{}"), nil), http.StatusNotImplemented)
		if e["help"] != "https://mail.example.com/docs/guides/compatibility/" {
			t.Errorf("%s %s: help %v", r.method, r.path, e["help"])
		}
	}
	if queued(t, in) != 1 {
		t.Fatalf("%d queued, want only the past send_at", queued(t, in))
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestRateLimitAnswers429WithRetryAfter(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	if a := c.send(in.Limited, ana); a.status != http.StatusAccepted {
		t.Fatalf("%d %s", a.status, a.raw)
	}
	a := c.send(in.Limited, ana)
	sgError(t, a, http.StatusTooManyRequests)
	if a.header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
}

func TestSuppressedRecipientsAreDroppedAndAsmGroupsAreTopics(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	if _, err := suppressions.New(in.Pool).Suppress(t.Context(), suppression.Record{
		Tenant: suppressions.Tenant, Recipient: "ana@example.org", Topic: "asm-42", Reason: suppression.ReasonUnsubscribe,
	}); err != nil {
		t.Fatal(err)
	}
	grouped := strings.Replace(ana, `"subject"`, `"asm":{"group_id":42},"subject"`, 1)
	a := c.send(in.Sending, grouped)
	if a.status != http.StatusAccepted || a.header.Get("X-Message-Id") != "" || queued(t, in) != 0 {
		t.Fatalf("%d %v, %d queued", a.status, a.header, queued(t, in))
	}
	if a := c.send(in.Sending, strings.Replace(grouped, "42", "7", 1)); a.status != http.StatusAccepted || queued(t, in) != 1 {
		t.Fatalf("another group: %d, %d queued", a.status, queued(t, in))
	}
}

func list(t *testing.T, a answer) []map[string]any {
	t.Helper()
	var out []map[string]any
	if a.status != http.StatusOK || json.Unmarshal(a.raw, &out) != nil {
		t.Fatalf("%d %s", a.status, a.raw)
	}
	return out
}

func TestSuppressionListsReadAfluemRecords(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	l := suppressions.New(in.Pool)
	for _, r := range []suppression.Record{
		{Recipient: "ana@example.org", Topic: suppression.AllMail, Reason: suppression.ReasonHardBounce, Source: "dsn:5.1.1"},
		{Recipient: "bia@example.org", Topic: suppression.AllMail, Reason: suppression.ReasonComplaint},
	} {
		r.Tenant = suppressions.Tenant
		if _, err := l.Suppress(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	bounces := list(t, c.do(http.MethodGet, "/v3/suppression/bounces", in.Member, nil, nil))
	if len(bounces) != 1 || bounces[0]["email"] != "ana@example.org" || bounces[0]["reason"] != "dsn:5.1.1" || bounces[0]["created"] == nil {
		t.Fatalf("%v", bounces)
	}
	if got := list(t, c.do(http.MethodGet, "/v3/suppression/spam_reports/bia@example.org", in.Member, nil, nil)); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if got := list(t, c.do(http.MethodGet, "/v3/suppression/bounces?email=bia@example.org", in.Member, nil, nil)); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	sgError(t, c.do(http.MethodGet, "/v3/suppression/bounces?limit=501", in.Member, nil, nil), http.StatusBadRequest)
	sgError(t, c.do(http.MethodGet, "/v3/suppression/bounces?start_time=1", in.Member, nil, nil), http.StatusBadRequest)
	if a := c.do(http.MethodDelete, "/v3/suppression/bounces/ana@example.org", in.Admin, nil, nil); a.status != http.StatusNoContent {
		t.Fatalf("%d %s", a.status, a.raw)
	}
	sgError(t, c.do(http.MethodDelete, "/v3/suppression/bounces/ana@example.org", in.Admin, nil, nil), http.StatusNotFound)
	if got := list(t, c.do(http.MethodGet, "/v3/suppression/bounces", in.Member, nil, nil)); len(got) != 0 {
		t.Fatalf("a removed bounce is listed: %v", got)
	}

	if a := c.do(http.MethodPost, "/v3/asm/suppressions/global", in.Admin, []byte(`{"recipient_emails":["tiago.ferraz@example.org"]}`), nil); a.status != http.StatusCreated {
		t.Fatalf("%d %s", a.status, a.raw)
	}
	if a := c.send(in.Sending, strings.Replace(ana, "ana@example.org", "tiago.ferraz@example.org", 1)); a.status != http.StatusAccepted || queued(t, in) != 0 {
		t.Fatalf("a global unsubscribe did not stop mail: %d, %d queued", a.status, queued(t, in))
	}
	bypass := strings.Replace(ana, `"subject"`, `"mail_settings":{"bypass_list_management":{"enable":true}},"subject"`, 1)
	if a := c.send(in.Sending, strings.Replace(bypass, "ana@example.org", "tiago.ferraz@example.org", 1)); a.status != http.StatusAccepted || queued(t, in) != 1 {
		t.Fatalf("bypass_list_management did not send: %d, %d queued", a.status, queued(t, in))
	}
	got := c.do(http.MethodGet, "/v3/asm/suppressions/global/tiago.ferraz@example.org", in.Member, nil, nil)
	if got.status != http.StatusOK || !strings.Contains(string(got.raw), `"recipient_email":"tiago.ferraz@example.org"`) {
		t.Fatalf("%d %s", got.status, got.raw)
	}
	if unsubscribes := list(t, c.do(http.MethodGet, "/v3/suppression/unsubscribes", in.Member, nil, nil)); len(unsubscribes) != 1 {
		t.Fatalf("%v", unsubscribes)
	}
	if a := c.do(http.MethodDelete, "/v3/asm/suppressions/global/tiago.ferraz@example.org", in.Admin, nil, nil); a.status != http.StatusNoContent {
		t.Fatalf("%d %s", a.status, a.raw)
	}
	if got := c.do(http.MethodGet, "/v3/asm/suppressions/global/tiago.ferraz@example.org", in.Member, nil, nil); strings.TrimSpace(string(got.raw)) != "{}" {
		t.Fatalf("%s", got.raw)
	}
}
