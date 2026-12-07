package mailgun_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/afluem/afluem/internal/compat/compattest"
)

type client struct {
	t  *testing.T
	in *compattest.Instance
}

// do sends body with contentType to the Mailgun API as Mailgun's SDKs
// do, the key as the password of the user api.
func (c client) do(method, path, key, contentType string, body io.Reader) (int, http.Header, map[string]any) {
	c.t.Helper()
	if body == nil {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.in.URL+"/compat/mailgun"+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	if key != "" {
		req.SetBasicAuth("api", key)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		c.t.Fatalf("%d %s: %v", resp.StatusCode, b, err)
	}
	return resp.StatusCode, resp.Header, out
}

// form posts fields urlencoded.
func (c client) form(path, key string, fields url.Values) (int, http.Header, map[string]any) {
	c.t.Helper()
	return c.do(http.MethodPost, path, key, "application/x-www-form-urlencoded", strings.NewReader(fields.Encode()))
}

type file struct{ field, name, kind, content string }

// multipart posts fields and files as multipart/form-data.
func (c client) multipart(path, key string, fields url.Values, files ...file) (int, http.Header, map[string]any) {
	c.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for name, vs := range fields {
		for _, v := range vs {
			if err := mw.WriteField(name, v); err != nil {
				c.t.Fatal(err)
			}
		}
	}
	for _, f := range files {
		h := make(map[string][]string)
		h["Content-Disposition"] = []string{`form-data; name="` + f.field + `"; filename="` + f.name + `"`}
		h["Content-Type"] = []string{f.kind}
		w, err := mw.CreatePart(h)
		if err != nil {
			c.t.Fatal(err)
		}
		if _, err := w.Write([]byte(f.content)); err != nil {
			c.t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		c.t.Fatal(err)
	}
	return c.do(http.MethodPost, path, key, mw.FormDataContentType(), &b)
}

// mailgunError checks the answer is Mailgun's error shape.
func mailgunError(t *testing.T, status int, body map[string]any, want int, contains string) {
	t.Helper()
	message, _ := body["message"].(string)
	if status != want || len(body) != 1 || !strings.Contains(message, contains) {
		t.Fatalf("%d %v, want %d with %q", status, body, want, contains)
	}
}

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
	rows, err := in.Pool.Query(t.Context(), `SELECT convert_from(b.raw, 'UTF8') FROM mta_queue q JOIN mta_bodies b ON b.id = q.body_id ORDER BY q.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		out = append(out, raw)
	}
	return out
}

func receipt() url.Values {
	return url.Values{"from": {"Acme <billing@example.com>"}, "to": {"ana@example.org"}, "subject": {"Receipt"}, "text": {"Paid."}}
}

func TestKeysTravelAsBasicAuthAndAreCheckedFirst(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	status, _, body := c.form("/v3/example.com/messages", "", receipt())
	mailgunError(t, status, body, http.StatusUnauthorized, "API key")
	status, _, body = c.form("/v3/example.com/messages", "key-123", receipt())
	mailgunError(t, status, body, http.StatusUnauthorized, "not an active Afluem API key")
	if queued(t, in) != 0 {
		t.Fatal("a refused key queued mail")
	}
	status, _, body = c.do(http.MethodGet, "/v3/example.com/events", in.Sending, "", nil)
	mailgunError(t, status, body, http.StatusForbidden, "full_access")
	status, _, body = c.form("/v3/example.com/unsubscribes", in.Member, url.Values{"address": {"ana@example.org"}})
	mailgunError(t, status, body, http.StatusForbidden, "admin")
	status, _, body = c.form("/v3/example.net/messages", in.Sending, receipt())
	mailgunError(t, status, body, http.StatusNotFound, "Domain not found: example.net")
}

func TestSendTakesMailgunFieldsIntoTheOneSendPath(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	fields := url.Values{
		"from": {"Acme <billing@example.com>"}, "to": {"ana@example.org, Bia <bia@example.org>"}, "bcc": {"tiago.ferraz@example.org"},
		"subject": {"Receipt"}, "text": {"Paid."}, "html": {`<p>Paid.</p><img src="cid:logo.png">`},
		"h:X-Invoice": {"42"}, "h:Reply-To": {"help@example.com"}, "v:order": {"42"},
		"o:tag": {"receipt"}, "o:tracking": {"yes"}, "o:tracking-clicks": {"htmlonly"}, "o:dkim": {"yes"},
	}
	status, _, body := c.multipart("/v3/example.com/messages", in.Sending, fields,
		file{"attachment", "receipt.txt", "text/plain", "paid"}, file{"inline", "logo.png", "image/png", "png"})
	id, _ := body["id"].(string)
	if status != http.StatusOK || body["message"] != "Queued. Thank you." || !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, "@example.com>") {
		t.Fatalf("%d %v", status, body)
	}
	if n := queued(t, in); n != 3 {
		t.Fatalf("%d queued, want one per recipient", n)
	}
	raw := raws(t, in)[0]
	for _, want := range []string{
		"Message-ID: " + id, "Reply-To: <help@example.com>", "X-Invoice: 42", `X-Mailgun-Variables: {"order":"42"}`,
		"filename=receipt.txt", "Content-Id: <logo.png>", "Content-Disposition: inline", "cGFpZA==",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("message lacks %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "tiago.ferraz") {
		t.Error("the message names a bcc recipient")
	}

	status, _, body = c.form("/v3/example.com/messages", in.Sending, receipt())
	if status != http.StatusOK || body["message"] != "Queued. Thank you." {
		t.Fatalf("urlencoded: %d %v", status, body)
	}
}

func TestRecipientVariablesSendOneMessageToEach(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	status, _, body := c.form("/v3/example.com/messages", in.Sending, url.Values{
		"from": {"billing@example.com"}, "to": {"ana@example.org", "bia@example.org"}, "subject": {"Hi %recipient.name%"},
		"text":                {"Order %recipient.order%."},
		"recipient-variables": {`{"ana@example.org":{"name":"Ana","order":1},"bia@example.org":{"name":"Bia","order":2}}`},
	})
	if status != http.StatusOK {
		t.Fatalf("%d %v", status, body)
	}
	got := strings.Join(raws(t, in), "\n")
	if n := queued(t, in); n != 2 || !strings.Contains(got, "Subject: Hi Ana") || !strings.Contains(got, "Order 2.") ||
		strings.Count(got, "To: <ana@example.org>, <bia@example.org>") != 0 {
		t.Fatalf("%d queued:\n%s", n, got)
	}
}

func TestSendRefusesWhatAfluemCannotHonor(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	with := func(name, value string) url.Values {
		v := receipt()
		v.Set(name, value)
		return v
	}
	for _, tc := range []struct {
		fields url.Values
		status int
		says   string
	}{
		{with("template", "welcome"), http.StatusBadRequest, "templates"},
		{with("t:variables", `{"a":1}`), http.StatusBadRequest, "templates"},
		{with("o:deliverytime", "Fri, 14 Oct 2026 23:10:10 -0000"), http.StatusNotImplemented, "schedule"},
		{with("o:testmode", "yes"), http.StatusNotImplemented, "o:testmode"},
		{with("o:sending-ip", "203.0.113.7"), http.StatusNotImplemented, "o:sending-ip"},
		{with("amp-html", "<p>amp</p>"), http.StatusNotImplemented, "amp-html"},
		{with("o:tracking", "maybe"), http.StatusBadRequest, "o:tracking"},
		{with("h:Precedence", "bulk"), http.StatusBadRequest, "Precedence"},
		{with("from", ""), http.StatusBadRequest, "from"},
		{with("to", "nobody"), http.StatusBadRequest, "to"},
	} {
		status, _, body := c.form("/v3/example.com/messages", in.Sending, tc.fields)
		mailgunError(t, status, body, tc.status, tc.says)
		if tc.status == http.StatusNotImplemented && !strings.Contains(body["message"].(string), "https://mail.example.com/docs/guides/compatibility/") {
			t.Errorf("no coverage link: %v", body["message"])
		}
	}
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/v3/domains"}, {http.MethodGet, "/v3/example.com/templates"}, {http.MethodPost, "/v3/example.com/bounces"},
		{http.MethodGet, "/v3/example.com/whitelists"}, {http.MethodGet, "/v1/analytics/logs"}, {http.MethodDelete, "/v3/example.com/bounces"},
	} {
		status, _, body := c.do(r.method, r.path, in.Admin, "", nil)
		mailgunError(t, status, body, http.StatusNotImplemented, "Afluem does not implement")
	}
	if queued(t, in) != 0 {
		t.Fatal("a refused send queued mail")
	}
}

func TestTheKeysHourlyLimitAnswers429WithRetryAfter(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	if status, _, body := c.form("/v3/example.com/messages", in.Limited, receipt()); status != http.StatusOK {
		t.Fatalf("%d %v", status, body)
	}
	status, header, body := c.form("/v3/example.com/messages", in.Limited, receipt())
	mailgunError(t, status, body, http.StatusTooManyRequests, "")
	if header.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
}

func TestMIMESendsTheMessageAsWritten(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	mime := "From: billing@example.com\r\nTo: ana@example.org\r\nSubject: Raw\r\nMessage-ID: <raw-1@example.com>\r\nX-Kind: raw\r\n\r\nPaid.\r\n"
	status, _, body := c.multipart("/v3/example.com/messages.mime", in.Sending, url.Values{"to": {"ana@example.org"}}, file{"message", "message.mime", "message/rfc822", mime})
	if status != http.StatusOK || body["id"] != "<raw-1@example.com>" {
		t.Fatalf("%d %v", status, body)
	}
	if got := raws(t, in); len(got) != 1 || !strings.Contains(got[0], "X-Kind: raw") {
		t.Fatalf("%v", got)
	}
	status, _, body = c.multipart("/v3/example.com/messages.mime", in.Sending, url.Values{"to": {"ana@example.org"}, "message": {"From: billing@example.net\r\n\r\nx"}})
	mailgunError(t, status, body, http.StatusBadRequest, "From domain")
	status, _, body = c.multipart("/v3/example.com/messages.mime", in.Sending, url.Values{"message": {mime}})
	mailgunError(t, status, body, http.StatusBadRequest, "to parameter is missing")
}

func TestEventsListWhatTheMessagesDid(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	_, _, sent := c.form("/v3/example.com/messages", in.Sending, receipt())
	c.form("/v3/example.com/messages", in.Sending, url.Values{"from": {"billing@example.com"}, "to": {"bia@example.org"}, "subject": {"Other"}, "text": {"x"}})
	id := strings.Trim(sent["id"].(string), "<>")
	status, _, body := c.do(http.MethodGet, "/v3/example.com/events?message-id="+url.QueryEscape(id)+"&event=accepted", in.Admin, "", nil)
	items, _ := body["items"].([]any)
	if status != http.StatusOK || len(items) != 1 {
		t.Fatalf("%d %v", status, body)
	}
	it := items[0].(map[string]any)
	headers := it["message"].(map[string]any)["headers"].(map[string]any)
	if it["event"] != "accepted" || it["recipient"] != "ana@example.org" || headers["message-id"] != id || headers["subject"] != "Receipt" {
		t.Fatalf("%v", it)
	}
	paging := body["paging"].(map[string]any)
	next, _ := paging["next"].(string)
	if !strings.Contains(next, "/compat/mailgun/v3/example.com/events/") {
		t.Fatalf("next %q", next)
	}
	_, _, all := c.do(http.MethodGet, "/v3/example.com/events?limit=1", in.Member, "", nil)
	if n := len(all["items"].([]any)); n != 1 {
		t.Fatalf("%d items on a page of one message", n)
	}
	page := next[strings.LastIndex(next, "/"):]
	status, _, body = c.do(http.MethodGet, "/v3/example.com/events"+page, in.Admin, "", nil)
	if status != http.StatusOK || len(body["items"].([]any)) != 0 {
		t.Fatalf("next page: %d %v", status, body)
	}
	status, _, body = c.do(http.MethodGet, "/v3/example.com/events?event=delivered", in.Admin, "", nil)
	if status != http.StatusOK || len(body["items"].([]any)) != 0 {
		t.Fatalf("delivered: %d %v", status, body)
	}
	status, _, body = c.do(http.MethodGet, "/v3/example.com/events?subject=Receipt", in.Admin, "", nil)
	mailgunError(t, status, body, http.StatusNotImplemented, "subject")
	status, _, body = c.do(http.MethodGet, "/v3/example.com/events/not-a-page", in.Admin, "", nil)
	mailgunError(t, status, body, http.StatusBadRequest, "page")
}

func TestUnsubscribesMapToSuppressionRecords(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	status, _, body := c.form("/v3/example.com/unsubscribes", in.Admin, url.Values{"address": {"ana@example.org"}, "tag": {"*"}})
	if status != http.StatusOK || body["address"] != "ana@example.org" {
		t.Fatalf("%d %v", status, body)
	}
	status, _, body = c.do(http.MethodPost, "/v3/example.com/unsubscribes", in.Admin, "application/json",
		strings.NewReader(`[{"address":"bia@example.org","tags":["news"]}]`))
	if status != http.StatusOK {
		t.Fatalf("%d %v", status, body)
	}
	status, _, body = c.do(http.MethodGet, "/v3/example.com/unsubscribes/ana@example.org", in.Member, "", nil)
	if status != http.StatusOK || body["address"] != "ana@example.org" || body["tags"].([]any)[0] != "*" || body["created_at"] == "" {
		t.Fatalf("%d %v", status, body)
	}
	status, _, body = c.do(http.MethodGet, "/v3/example.com/unsubscribes?limit=1", in.Member, "", nil)
	if status != http.StatusOK || len(body["items"].([]any)) != 1 || body["paging"].(map[string]any)["next"] == "" {
		t.Fatalf("%d %v", status, body)
	}
	status, _, body = c.form("/v3/example.com/messages", in.Sending, receipt())
	mailgunError(t, status, body, http.StatusBadRequest, "suppressed")
	status, _, body = c.do(http.MethodGet, "/v3/example.com/bounces/ana@example.org", in.Admin, "", nil)
	mailgunError(t, status, body, http.StatusNotFound, "Address not found in bounces table")
	status, _, body = c.do(http.MethodDelete, "/v3/example.com/unsubscribes/ana@example.org", in.Admin, "", nil)
	if status != http.StatusOK || body["message"] != "Unsubscribe event has been removed" {
		t.Fatalf("%d %v", status, body)
	}
	status, _, body = c.do(http.MethodDelete, "/v3/example.com/unsubscribes/ana@example.org", in.Admin, "", nil)
	mailgunError(t, status, body, http.StatusNotFound, "Address not found")
	if status, _, body := c.form("/v3/example.com/messages", in.Sending, receipt()); status != http.StatusOK {
		t.Fatalf("after removal: %d %v", status, body)
	}
}
