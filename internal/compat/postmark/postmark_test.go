package postmark_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/compat/compattest"
	"github.com/afluem/afluem/internal/suppressions"
)

type client struct {
	t  *testing.T
	in *compattest.Instance
}

func (c client) do(method, path, token, body string) (int, http.Header, []byte) {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.in.URL+"/compat/postmark"+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("X-Postmark-Server-Token", token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

func (c client) object(method, path, token, body string) (int, http.Header, map[string]any) {
	c.t.Helper()
	status, h, b := c.do(method, path, token, body)
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		c.t.Fatalf("%d %s: %v", status, b, err)
	}
	return status, h, out
}

// postmarkError checks the answer is Postmark's error shape with code.
func postmarkError(t *testing.T, status int, body map[string]any, wantStatus, code int) {
	t.Helper()
	if status != wantStatus || body["ErrorCode"] != float64(code) || body["Message"] == "" {
		t.Fatalf("%d %v, want %d ErrorCode %d", status, body, wantStatus, code)
	}
}

const ana = `{"From":"Acme <billing@example.com>","To":"ana@example.org","Subject":"Receipt","TextBody":"Paid."}`

func queued(t *testing.T, in *compattest.Instance) int {
	t.Helper()
	var n int
	if err := in.Pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTheServerTokenHeaderCarriesTheKey(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	status, _, body := c.object(http.MethodPost, "/email", "", ana)
	postmarkError(t, status, body, http.StatusUnauthorized, 10)
	status, _, body = c.object(http.MethodPost, "/email", "POSTMARK_API_TEST", ana)
	postmarkError(t, status, body, http.StatusUnauthorized, 10)
	if queued(t, in) != 0 {
		t.Fatal("a refused token queued mail")
	}
	status, _, body = c.object(http.MethodGet, "/messages/outbound/0193a5c4-1b2e-7c3d-8e4f-5a6b7c8d9e0f/details", in.Sending, "")
	postmarkError(t, status, body, http.StatusUnauthorized, 10)
	if !strings.Contains(body["Message"].(string), "full_access") {
		t.Fatalf("%v", body)
	}
}

func TestSendTakesPostmarkFieldsIntoTheOneSendPath(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	content := base64.StdEncoding.EncodeToString([]byte("paid"))
	status, _, body := c.object(http.MethodPost, "/email", in.Sending, `{"From":"Acme <billing@example.com>","To":"Ana <ana@example.org>, tiago.ferraz@example.org",
		"Cc":"bia@example.org","Bcc":"audit@example.org","ReplyTo":"help@example.com","Subject":"Receipt","HtmlBody":"<p>Paid.</p><img src=\"cid:logo.png\">",
		"TextBody":"Paid.","Tag":"receipt","Metadata":{"order":"42"},"TrackOpens":true,"TrackLinks":"HtmlOnly","MessageStream":"outbound",
		"Headers":[{"Name":"X-Invoice","Value":"42"}],
		"Attachments":[{"Name":"receipt.txt","Content":"`+content+`","ContentType":"text/plain"},
			{"Name":"logo.png","Content":"`+content+`","ContentType":"image/png","ContentID":"cid:logo.png"}]}`)
	if status != http.StatusOK || body["ErrorCode"] != float64(0) || body["Message"] != "OK" || body["To"] != "Ana <ana@example.org>, tiago.ferraz@example.org" {
		t.Fatalf("%d %v", status, body)
	}
	if _, err := time.Parse(time.RFC3339Nano, body["SubmittedAt"].(string)); err != nil {
		t.Fatalf("SubmittedAt: %v", err)
	}
	if n := queued(t, in); n != 4 {
		t.Fatalf("%d queued, want one per recipient", n)
	}
	var raw string
	if err := in.Pool.QueryRow(t.Context(), `SELECT convert_from(b.raw, 'UTF8') FROM mta_queue q JOIN mta_bodies b ON b.id = q.body_id LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Ana" <ana@example.org>`, "Cc: <bia@example.org>", "Reply-To: <help@example.com>", "X-Invoice: 42", "filename=receipt.txt", "Content-Id: <logo.png>"} {
		if !strings.Contains(raw, want) {
			t.Errorf("message lacks %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "audit@example.org") {
		t.Error("the message names a bcc recipient")
	}

	status, _, got := c.object(http.MethodGet, "/messages/outbound/"+body["MessageID"].(string)+"/details", in.Admin, "")
	to := got["To"].([]any)
	if status != http.StatusOK || got["MessageID"] != body["MessageID"] || got["Subject"] != "Receipt" || got["Status"] != "Queued" ||
		got["MessageStream"] != "outbound" || len(to) != 2 || to[0].(map[string]any)["Email"] != "ana@example.org" || to[0].(map[string]any)["Name"] != "Ana" {
		t.Fatalf("%d %v", status, got)
	}
	status, _, got = c.object(http.MethodGet, "/messages/outbound/0193a5c4-1b2e-7c3d-8e4f-5a6b7c8d9e0f/details", in.Admin, "")
	postmarkError(t, status, got, http.StatusUnprocessableEntity, 701)
}

func TestRefusedMessagesAnswerPostmarkCodes(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	for _, tc := range []struct {
		body       string
		status     int
		code       int
		messageHas string
	}{
		{`{"From":"billing@example.com","Subject":"x","TextBody":"x"}`, 422, 300, "Zero recipients"},
		{`{"From":"billing@example.com","To":"ana@example.org","Subject":"x"}`, 422, 300, "TextBody or HtmlBody"},
		{`{"From":"billing@example.com","To":"ana@","Subject":"x","TextBody":"x"}`, 422, 300, "'To'"},
		{`{"From":"billing@example.com","To":"ana@example.org","Subject":"x","TextBody":"x","TrackLinks":"Always"}`, 422, 300, "TrackLinks"},
		{`{"From":"billing@example.com","To":"ana@example.org","Subject":"x","TextBody":"x","Headers":[{"Name":"Message-ID","Value":"<a@b>"}]}`, 422, 300, ""},
		{`{"From":"billing@example.com","To":"ana@example.org","Subject":"x","TextBody":"x","MessageStream":"broadcast"}`, 422, 1235, "broadcast"},
		{`{"From":"billing@example.com","To":"ana@example.org","Subject":"x","TextBody":"x","Attachments":[{"Name":"a.txt","Content":"%%%"}]}`, 422, 300, "base64"},
		{`{"From":"billing@example.net","To":"ana@example.org","Subject":"x","TextBody":"x"}`, 422, 300, ""},
		{`{"From":`, 422, 402, "Invalid JSON"},
	} {
		status, _, body := c.object(http.MethodPost, "/email", in.Sending, tc.body)
		postmarkError(t, status, body, tc.status, tc.code)
		if !strings.Contains(body["Message"].(string), tc.messageHas) {
			t.Errorf("%s: %v lacks %q", tc.body, body, tc.messageHas)
		}
	}
	if queued(t, in) != 0 {
		t.Fatal("a refused message was queued")
	}

	if _, err := suppressions.Add(t.Context(), in.Pool, "ana@example.org", "", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	status, _, body := c.object(http.MethodPost, "/email", in.Sending, ana)
	postmarkError(t, status, body, http.StatusUnprocessableEntity, 406)
	if !strings.Contains(body["Message"].(string), "Found inactive addresses: ana@example.org. Inactive") {
		t.Fatalf("%v", body)
	}

	limited := in.Limited
	status, _, _ = c.object(http.MethodPost, "/email", limited, strings.Replace(ana, "ana@", "bia@", 1))
	if status != http.StatusOK {
		t.Fatalf("first send: %d", status)
	}
	status, h, body := c.object(http.MethodPost, "/email", limited, strings.Replace(ana, "ana@", "bia@", 1))
	postmarkError(t, status, body, http.StatusTooManyRequests, 429)
	if h.Get("Retry-After") == "" {
		t.Fatal("429 without Retry-After")
	}
}

func TestBatchAnswersOneResultPerMessage(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	bad := `{"From":"billing@example.com","To":"nobody","Subject":"x","TextBody":"x"}`
	status, _, b := c.do(http.MethodPost, "/email/batch", in.Sending, "["+ana+","+bad+","+strings.Replace(ana, "ana@", "bia@", 1)+"]")
	var got []map[string]any
	if err := json.Unmarshal(b, &got); err != nil || status != http.StatusOK || len(got) != 3 {
		t.Fatalf("%d %s %v", status, b, err)
	}
	if got[0]["ErrorCode"] != float64(0) || got[0]["MessageID"] == nil || got[1]["ErrorCode"] != float64(300) || got[1]["MessageID"] != nil || got[2]["ErrorCode"] != float64(0) {
		t.Fatalf("%v", got)
	}
	if queued(t, in) != 2 {
		t.Fatal("the batch did not queue the two valid messages")
	}
	many := "[" + strings.TrimSuffix(strings.Repeat(ana+",", 501), ",") + "]"
	status, _, body := c.object(http.MethodPost, "/email/batch", in.Sending, many)
	postmarkError(t, status, body, http.StatusUnprocessableEntity, 410)
	status, _, body = c.object(http.MethodPost, "/email/batch", in.Sending, ana)
	postmarkError(t, status, body, http.StatusUnprocessableEntity, 402)
}

func TestOtherRoutesAnswer501InPostmarkShape(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	c := client{t, in}
	for _, path := range []string{"/bounces", "/email/withTemplate", "/server"} {
		method := http.MethodGet
		if strings.HasPrefix(path, "/email") {
			method = http.MethodPost
		}
		status, _, body := c.object(method, path, in.Admin, "{}")
		postmarkError(t, status, body, http.StatusNotImplemented, 615)
		if !strings.Contains(body["Message"].(string), "/docs/guides/compatibility/") {
			t.Fatalf("%v", body)
		}
	}
}
