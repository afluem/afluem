package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/connection/connectiontest"
)

type browser struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	origin string
	remote string
}

func (b *browser) call(method, path, body string, want int, out any) *httptest.ResponseRecorder {
	b.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if b.origin != "" {
		req.Header.Set("Origin", b.origin)
	}
	if b.cookie != nil {
		req.AddCookie(b.cookie)
	}
	if b.remote != "" {
		req.RemoteAddr = b.remote
	}
	b.h.ServeHTTP(rec, req)
	if rec.Code != want {
		b.t.Fatalf("%s %s: %d, want %d: %s", method, path, rec.Code, want, rec.Body)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			b.cookie = c
		}
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			b.t.Fatal(err)
		}
	}
	return rec
}

const anaSignUp = `{"email":" Ana@Example.com ","password":"correct horse battery"}`

func TestFirstAdminLogInAndLogOut(t *testing.T) {
	pool := connectiontest.Database(t)
	b := &browser{t: t, h: New(Deps{Pool: pool, PublicURL: "http://localhost:8080"}), origin: "http://example.com"}

	var state AuthState
	b.call(http.MethodGet, "/v1/auth/state", "", http.StatusOK, &state)
	if !state.SetupRequired || len(state.Providers) != 0 {
		t.Fatalf("state %+v", state)
	}
	b.call(http.MethodGet, "/v1/me", "", http.StatusUnauthorized, nil)
	b.call(http.MethodGet, "/v1/messages", "", http.StatusUnauthorized, nil)
	b.call(http.MethodPost, "/v1/domains", `{"name":"example.com"}`, http.StatusUnauthorized, nil)
	b.call(http.MethodPost, "/v1/auth/signup", `{"email":"ana@example.com","password":"short"}`, http.StatusBadRequest, nil)
	b.call(http.MethodPost, "/v1/auth/signup", `{"email":"ana","password":"correct horse battery"}`, http.StatusBadRequest, nil)

	var admin User
	rec := b.call(http.MethodPost, "/v1/auth/signup", anaSignUp, http.StatusCreated, &admin)
	if admin.Email != "ana@example.com" || admin.Name != "ana" || admin.Role != UserRoleAdmin {
		t.Fatalf("admin %+v", admin)
	}
	c := b.cookie
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure || c.Path != "/" || c.MaxAge != 30*24*3600 {
		t.Fatalf("cookie %+v", c)
	}
	if strings.Contains(rec.Body.String(), "argon2") {
		t.Fatal("the answer carries the password hash")
	}
	var stored []byte
	if err := pool.QueryRow(t.Context(), `SELECT token_hash FROM sessions`).Scan(&stored); err != nil || string(stored) != string(auth.TokenHash(c.Value)) {
		t.Fatalf("the session stores %x, %v", stored, err)
	}
	b.call(http.MethodGet, "/v1/auth/state", "", http.StatusOK, &state)
	if state.SetupRequired {
		t.Fatal("setup still required after the first admin")
	}
	var me User
	b.call(http.MethodGet, "/v1/me", "", http.StatusOK, &me)
	if me.Id != admin.Id {
		t.Fatalf("me %+v", me)
	}
	b.call(http.MethodGet, "/v1/messages", "", http.StatusOK, nil)
	b.call(http.MethodPost, "/v1/auth/signup", `{"email":"eve@example.com","password":"correct horse battery"}`, http.StatusForbidden, nil)

	b.origin = "https://evil.example"
	b.call(http.MethodPost, "/v1/api-keys", `{"name":"x"}`, http.StatusForbidden, nil)
	b.call(http.MethodGet, "/v1/api-keys", "", http.StatusOK, nil)
	b.origin = ""
	req := httptest.NewRequest(http.MethodPost, "/v1/api-keys", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(b.cookie)
	rec = httptest.NewRecorder()
	b.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site write: %d", rec.Code)
	}
	b.origin = "http://localhost:8080"
	b.call(http.MethodPost, "/v1/api-keys", `{"name":"x"}`, http.StatusCreated, nil)

	old := b.cookie
	b.call(http.MethodPost, "/v1/auth/logout", "", http.StatusNoContent, nil)
	if b.cookie.MaxAge >= 0 || b.cookie.Value != "" {
		t.Fatalf("logout cookie %+v", b.cookie)
	}
	b.cookie = old
	b.call(http.MethodGet, "/v1/me", "", http.StatusUnauthorized, nil)

	b.cookie = nil
	wrong := b.call(http.MethodPost, "/v1/auth/login", `{"email":"ana@example.com","password":"correct horse batterz"}`, http.StatusUnauthorized, nil)
	unknown := b.call(http.MethodPost, "/v1/auth/login", `{"email":"bob@example.com","password":"correct horse battery"}`, http.StatusUnauthorized, nil)
	if !strings.Contains(wrong.Body.String(), "the email or the password is wrong") || wrong.Body.String() != unknown.Body.String() {
		t.Fatalf("the answers tell a wrong password from an unknown email: %s / %s", wrong.Body, unknown.Body)
	}
	b.call(http.MethodPost, "/v1/auth/login", `{"email":"ANA@example.com","password":"correct horse battery"}`, http.StatusOK, &me)
	b.call(http.MethodGet, "/v1/me", "", http.StatusOK, nil)

	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET last_seen_at = now() - interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	b.call(http.MethodGet, "/v1/me", "", http.StatusUnauthorized, nil)
	b.call(http.MethodPost, "/v1/auth/login", `{"email":"ana@example.com","password":"correct horse battery"}`, http.StatusOK, nil)
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	b.call(http.MethodGet, "/v1/me", "", http.StatusUnauthorized, nil)

	b.cookie = nil
	var key ApiKeyCreated
	b.call(http.MethodPost, "/v1/auth/login", `{"email":"ana@example.com","password":"correct horse battery"}`, http.StatusOK, nil)
	b.call(http.MethodPost, "/v1/api-keys", `{"name":"billing"}`, http.StatusCreated, &key)
	req = httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	req.Header.Set("Authorization", "Bearer "+key.Key)
	rec = httptest.NewRecorder()
	b.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("an API key opened GET /v1/messages: %d", rec.Code)
	}
}

func TestWrongPasswordsAreLimitedPerAddress(t *testing.T) {
	pool := connectiontest.Database(t)
	frozen := time.Now()
	h := New(Deps{Pool: pool, Now: func() time.Time { return frozen }})
	b := &browser{t: t, h: h, remote: "192.0.2.1:4242"}
	b.call(http.MethodPost, "/v1/auth/signup", anaSignUp, http.StatusCreated, nil)
	b.cookie = nil
	burst := operationLimits["LogIn"].burst
	for range burst {
		b.call(http.MethodPost, "/v1/auth/login", `{"email":"ana@example.com","password":"wrong password 1"}`, http.StatusUnauthorized, nil)
	}
	for range refusedLimit.burst - burst {
		b.call(http.MethodPost, "/v1/auth/login", `{"email":"ana@example.com","password":"wrong password 1"}`, http.StatusTooManyRequests, nil)
	}
	rec := b.call(http.MethodPost, "/v1/auth/login", `{"email":"ana@example.com","password":"correct horse battery"}`, http.StatusTooManyRequests, nil)
	if !strings.Contains(rec.Body.String(), "too many refused requests") {
		t.Fatalf("the address was not refused: %s", rec.Body)
	}
	owner := &browser{t: t, h: h, remote: "198.51.100.7:4242"}
	owner.call(http.MethodPost, "/v1/auth/login", `{"email":"ana@example.com","password":"correct horse battery"}`, http.StatusOK, nil)
}

func TestSessionCookieIsSecureBehindHTTPS(t *testing.T) {
	pool := connectiontest.Database(t)
	b := &browser{t: t, h: New(Deps{Pool: pool, PublicURL: "https://mail.example.com"}), origin: "https://mail.example.com"}
	b.call(http.MethodPost, "/v1/auth/signup", anaSignUp, http.StatusCreated, nil)
	if !b.cookie.Secure {
		t.Fatal("the cookie is not Secure behind https")
	}
}

func TestOnlyOneFirstAdmin(t *testing.T) {
	pool := connectiontest.Database(t)
	h := New(Deps{Pool: pool})
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/auth/signup", strings.NewReader(`{"email":"a`+string(rune('0'+i))+`@example.com","password":"correct horse battery"}`))
			req.Header.Set("Content-Type", "application/json")
			h.ServeHTTP(rec, req)
		})
	}
	wg.Wait()
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM users`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d admins, %v", n, err)
	}
}

func TestLogInRefusesAnEmailLongerThanSMTPCarries(t *testing.T) {
	h := New(Deps{})
	long := strings.Repeat("a", 250) + "@example.com"
	rec := send(h, http.MethodPost, "/v1/auth/login", "192.0.2.1:1", strings.NewReader(`{"email":"`+long+`","password":"correct horse battery"}`), nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(detail(t, rec), "at most 254") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
