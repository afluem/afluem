package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func send(h http.Handler, method, path, remote string, body io.Reader, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func detail(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Detail == nil {
		t.Fatalf("not a problem: %s", rec.Body)
	}
	return *p.Detail
}

type unsized struct{ io.Reader }

func TestBodiesOverTheLimitAnswer413(t *testing.T) {
	h := New(Deps{})
	big := strings.Repeat("x", BodyLimit+1)
	rec := send(h, http.MethodPost, "/v1/auth/login", "192.0.2.1:1", strings.NewReader(`{"email":"`+big+`"}`), nil)
	if rec.Code != http.StatusRequestEntityTooLarge || detail(t, rec) != "the request body is larger than the 1 MiB this operation takes" {
		t.Fatalf("declared length: %d %s", rec.Code, rec.Body)
	}
	rec = send(h, http.MethodPost, "/v1/auth/login", "192.0.2.1:1", unsized{strings.NewReader(`{"email":"` + big + `"}`)}, nil)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(detail(t, rec), "1 MiB") {
		t.Fatalf("streamed body: %d %s", rec.Code, rec.Body)
	}
	payload := bytes.Repeat([]byte("x"), 2*BodyLimit)
	rec = send(h, http.MethodPost, "/v1/emails", "192.0.2.1:1", bytes.NewReader(payload), map[string]string{"Authorization": "Bearer afl_wrong"})
	if rec.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("SendEmail refused a body under its own limit: %s", rec.Body)
	}
	rec = send(h, http.MethodPost, "/v1/emails", "192.0.2.1:1", bytes.NewReader(bytes.Repeat([]byte("x"), SendBodyLimit+1)), map[string]string{"Authorization": "Bearer afl_wrong"})
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(detail(t, rec), sizeOf(SendBodyLimit)) {
		t.Fatalf("SendEmail over its limit: %d %s", rec.Code, rec.Body)
	}
}

func TestSendEmailWithoutAKeyIsRefusedBeforeTheBody(t *testing.T) {
	h := New(Deps{})
	rec := send(h, http.MethodPost, "/v1/emails", "192.0.2.1:1", unsized{strings.NewReader("{")}, nil)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestRefusedRequestsAreLimitedPerAddress(t *testing.T) {
	h := New(Deps{})
	bad := map[string]string{"Authorization": "Bearer afl_wrong"}
	for i := range refusedLimit.burst {
		header := bad
		if i%2 == 0 {
			header = nil
		}
		if rec := send(h, http.MethodGet, "/v1/messages", "192.0.2.1:1", nil, header); rec.Code != http.StatusUnauthorized {
			t.Fatalf("request %d: %d", i+1, rec.Code)
		}
	}
	rec := send(h, http.MethodGet, "/v1/health", "192.0.2.1:1", nil, nil)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "3" || !strings.Contains(detail(t, rec), "too many refused requests") {
		t.Fatalf("after %d refusals: %d %s", refusedLimit.burst, rec.Code, rec.Body)
	}
	if rec := send(h, http.MethodGet, "/v1/messages", "198.51.100.7:1", nil, bad); rec.Code != http.StatusUnauthorized {
		t.Fatalf("another address: %d", rec.Code)
	}
}

func TestOperationLimits(t *testing.T) {
	h := New(Deps{})
	burst := operationLimits["LogIn"].burst
	for i := range burst {
		if rec := send(h, http.MethodPost, "/v1/auth/login", "192.0.2.1:1", strings.NewReader(`{}`), nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("log in %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	for i := range refusedLimit.burst {
		rec := send(h, http.MethodPost, "/v1/auth/login", "192.0.2.1:1", strings.NewReader(`{}`), nil)
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "6" || strings.Contains(detail(t, rec), "refused requests") {
			t.Fatalf("past the log in limit %d: %d, Retry-After %q %s", i+1, rec.Code, rec.Header().Get("Retry-After"), rec.Body)
		}
	}
	rec := send(h, http.MethodGet, "/v1/health", "192.0.2.1:1", nil, nil)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(detail(t, rec), "too many refused requests") {
		t.Fatalf("429 answers are not counted as refusals: %d %s", rec.Code, rec.Body)
	}
}

func TestOAuthEndpointsAreLimitedPerAddress(t *testing.T) {
	h := OAuth(Deps{})
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	for i := range oauthLimits["oauth_token"].burst {
		rec := send(h, http.MethodPost, "/oauth/token", "192.0.2.1:1", strings.NewReader("grant_type=password"), form)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("token %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	rec := send(h, http.MethodPost, "/oauth/token", "192.0.2.1:1", strings.NewReader("grant_type=password"), form)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), `"too_many_requests"`) || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("past the token limit: %d %s", rec.Code, rec.Body)
	}
	for range oauthLimits["oauth_register"].burst {
		send(h, http.MethodPost, "/oauth/register", "192.0.2.1:1", strings.NewReader("{"), nil)
	}
	if rec := send(h, http.MethodPost, "/oauth/register", "192.0.2.1:1", strings.NewReader("{"), nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("past the register limit: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, http.MethodPost, "/oauth/register", "198.51.100.7:1", strings.NewReader("{"), nil); rec.Code == http.StatusTooManyRequests {
		t.Fatal("another address shares the register limit")
	}
}

func TestMCPBodyLimit(t *testing.T) {
	h := MCP(Deps{PublicURL: "http://localhost:8080"})
	rec := send(h, http.MethodPost, "/mcp", "192.0.2.1:1", strings.NewReader(strings.Repeat("x", BodyLimit+1)), nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the guard read the body of a request it refuses")
	return 0, io.EOF
}

func TestSendEmailWithAWrongKeyIsRefusedBeforeTheBody(t *testing.T) {
	h := New(Deps{})
	bad := map[string]string{"Authorization": "Bearer afl_wrong"}
	for i := range refusedLimit.burst {
		rec := send(h, http.MethodPost, "/v1/emails", "192.0.2.1:1", unread{t}, bad)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
			t.Fatalf("request %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	rec := send(h, http.MethodGet, "/v1/health", "192.0.2.1:1", nil, nil)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(detail(t, rec), "too many refused requests") {
		t.Fatalf("refused keys are not counted as refusals: %d %s", rec.Code, rec.Body)
	}
}

func TestMCPWithoutATokenIsRefusedBeforeTheBody(t *testing.T) {
	h := MCP(Deps{PublicURL: "http://localhost:8080"})
	rec := send(h, http.MethodPost, "/mcp", "192.0.2.1:1", unread{t}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
