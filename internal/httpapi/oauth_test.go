package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/oauth"
)

type fakeAccount struct {
	id, email, name string
	verified        bool
}

type fakeProvider struct {
	mu        sync.Mutex
	challenge map[string]string
	account   map[string]fakeAccount
	next      fakeAccount
	failToken bool
}

func newFakeProvider(t *testing.T) (*fakeProvider, *httptest.Server) {
	f := &fakeProvider{challenge: map[string]string{}, account: map[string]fakeAccount{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = r.ParseForm()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		code := r.PostForm.Get("code")
		if f.failToken || r.PostForm.Get("client_secret") != "shh" || f.challenge[code] != base64.RawURLEncoding.EncodeToString(sum[:]) {
			http.Error(w, `{"error":"bad_verification_code"}`, http.StatusBadRequest)
			return
		}
		f.account["tok-"+code] = f.next
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok-" + code})
	})
	who := func(r *http.Request) (fakeAccount, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		a, ok := f.account[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		return a, ok
	}
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		a, ok := who(r)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sub": a.id, "email": a.email, "email_verified": a.verified, "name": a.name})
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		a, ok := who(r)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": json.Number(a.id), "login": "octo", "name": a.name})
	})
	mux.HandleFunc("GET /user/emails", func(w http.ResponseWriter, r *http.Request) {
		a, _ := who(r)
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"email": "old@users.noreply.github.com", "primary": false, "verified": true},
			{"email": a.email, "primary": true, "verified": a.verified},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv
}

type oauthInstance struct {
	t    *testing.T
	pool *pgxpool.Pool
	h    http.Handler
	fake *fakeProvider
}

func newOAuthInstance(t *testing.T) *oauthInstance {
	pool := connectiontest.Database(t)
	fake, srv := newFakeProvider(t)
	gh := oauth.NewGitHub("gh-id", "shh")
	gh.AuthURL, gh.TokenURL, gh.APIURL = "https://github.test/authorize", srv.URL+"/token", srv.URL
	gg := oauth.NewGoogle("gg-id", "shh")
	gg.AuthURL, gg.TokenURL, gg.APIURL = "https://google.test/auth", srv.URL+"/token", srv.URL+"/userinfo"
	h := New(Deps{Pool: pool, PublicURL: "https://mail.example.com", OAuth: map[string]oauth.Provider{oauth.GitHub: gh, oauth.Google: gg}})
	return &oauthInstance{t: t, pool: pool, h: h, fake: fake}
}

func serve(h http.Handler, method, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func cookieOf(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// signIn runs the flow as account a and returns the callback's answer.
func (o *oauthInstance) signIn(provider string, a fakeAccount) *httptest.ResponseRecorder {
	o.t.Helper()
	start := serve(o.h, http.MethodGet, "/v1/auth/"+provider+"/start")
	if start.Code != http.StatusFound {
		o.t.Fatalf("start: %d %s", start.Code, start.Body)
	}
	loc, _ := url.Parse(start.Header().Get("Location"))
	code := "code-" + a.id + "-" + loc.Query().Get("state")[:8]
	o.fake.mu.Lock()
	o.fake.challenge[code] = loc.Query().Get("code_challenge")
	o.fake.next = a
	o.fake.mu.Unlock()
	return serve(o.h, http.MethodGet, "/v1/auth/"+provider+"/callback?"+url.Values{"code": {code}, "state": {loc.Query().Get("state")}}.Encode(), cookieOf(start, oauthCookie))
}

func (o *oauthInstance) me(rec *httptest.ResponseRecorder) User {
	o.t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		o.t.Fatalf("callback: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	session := cookieOf(rec, auth.CookieName)
	if session == nil {
		o.t.Fatal("no session cookie")
	}
	got := serve(o.h, http.MethodGet, "/v1/me", session)
	var u User
	if err := json.Unmarshal(got.Body.Bytes(), &u); err != nil || got.Code != http.StatusOK {
		o.t.Fatalf("me: %d %s", got.Code, got.Body)
	}
	return u
}

func wantLogin(t *testing.T, rec *httptest.ResponseRecorder, code string) {
	t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?error="+code || cookieOf(rec, auth.CookieName) != nil {
		t.Fatalf("callback: %d to %q, want /login?error=%s", rec.Code, rec.Header().Get("Location"), code)
	}
}

func TestOAuthStartSendsToTheProvider(t *testing.T) {
	o := newOAuthInstance(t)
	var state AuthState
	rec := serve(o.h, http.MethodGet, "/v1/auth/state")
	_ = json.Unmarshal(rec.Body.Bytes(), &state)
	if len(state.Providers) != 2 || state.Providers[0] != AuthStateProvidersGithub || state.Providers[1] != AuthStateProvidersGoogle {
		t.Fatalf("providers %v", state.Providers)
	}
	start := serve(o.h, http.MethodGet, "/v1/auth/github/start")
	loc, _ := url.Parse(start.Header().Get("Location"))
	q := loc.Query()
	if start.Code != http.StatusFound || loc.Host != "github.test" || q.Get("client_id") != "gh-id" || q.Get("redirect_uri") != "https://mail.example.com/v1/auth/github/callback" ||
		q.Get("code_challenge_method") != "S256" || len(q.Get("state")) < 43 || q.Get("scope") != "read:user user:email" {
		t.Fatalf("start: %d to %s", start.Code, loc)
	}
	c := cookieOf(start, oauthCookie)
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/v1/auth/" || c.MaxAge != 600 || strings.Contains(c.Value, q.Get("code_challenge")) {
		t.Fatalf("oauth cookie %+v", c)
	}

	none := New(Deps{Pool: o.pool})
	if rec := serve(none, http.MethodGet, "/v1/auth/github/start"); rec.Code != http.StatusNotFound {
		t.Fatalf("unconfigured start: %d", rec.Code)
	}
	if rec := serve(none, http.MethodGet, "/v1/auth/gitlab/start"); rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
		t.Fatalf("unknown provider: %d", rec.Code)
	}
}

func TestOAuthRefusesAForgedCallback(t *testing.T) {
	o := newOAuthInstance(t)
	start := serve(o.h, http.MethodGet, "/v1/auth/github/start")
	loc, _ := url.Parse(start.Header().Get("Location"))
	state := loc.Query().Get("state")
	o.fake.challenge["c1"] = loc.Query().Get("code_challenge")
	o.fake.next = fakeAccount{id: "1", email: "ana@example.com", verified: true}
	wantLogin(t, serve(o.h, http.MethodGet, "/v1/auth/github/callback?code=c1&state="+state), oauthFailed)
	wantLogin(t, serve(o.h, http.MethodGet, "/v1/auth/github/callback?code=c1&state=other", cookieOf(start, oauthCookie)), oauthFailed)
	wantLogin(t, serve(o.h, http.MethodGet, "/v1/auth/google/callback?code=c1&state="+state, cookieOf(start, oauthCookie)), oauthFailed)
	wantLogin(t, serve(o.h, http.MethodGet, "/v1/auth/github/callback?error=access_denied&state="+state, cookieOf(start, oauthCookie)), oauthFailed)
	o.fake.failToken = true
	wantLogin(t, serve(o.h, http.MethodGet, "/v1/auth/github/callback?code=c1&state="+state, cookieOf(start, oauthCookie)), oauthFailed)
	if cleared := cookieOf(serve(o.h, http.MethodGet, "/v1/auth/github/callback?code=c1&state="+state, cookieOf(start, oauthCookie)), oauthCookie); cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("the oauth cookie stays: %+v", cleared)
	}
	var n int
	_ = o.pool.QueryRow(t.Context(), `SELECT count(*) FROM users`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d users after forged callbacks", n)
	}
}

func TestOAuthCreatesLinksAndSignsIn(t *testing.T) {
	o := newOAuthInstance(t)
	admin := o.me(o.signIn("github", fakeAccount{id: "583231", email: "Ana@Example.com", name: "Ana Souza", verified: true}))
	if admin.Role != UserRoleAdmin || admin.Email != "ana@example.com" || admin.Name != "Ana Souza" {
		t.Fatalf("admin %+v", admin)
	}
	again := o.me(o.signIn("github", fakeAccount{id: "583231", email: "ana@elsewhere.org", verified: true}))
	if again.Id != admin.Id {
		t.Fatalf("the same GitHub account signed in as %+v", again)
	}
	linked := o.me(o.signIn("google", fakeAccount{id: "g-1", email: "ana@example.com", verified: true}))
	if linked.Id != admin.Id {
		t.Fatalf("Google with the admin's email signed in as %+v", linked)
	}
	var identities int
	_ = o.pool.QueryRow(t.Context(), `SELECT count(*) FROM identities WHERE user_id = $1`, admin.Id).Scan(&identities)
	if identities != 2 {
		t.Fatalf("%d identities", identities)
	}

	wantLogin(t, o.signIn("google", fakeAccount{id: "g-2", email: "bob@example.com", verified: false}), noVerifiedEmail)
	wantLogin(t, o.signIn("github", fakeAccount{id: "77", email: "bob@example.com", verified: false}), noVerifiedEmail)
	wantLogin(t, o.signIn("google", fakeAccount{id: "g-2", email: "bob@example.com", verified: true}), signupClosed)
	if _, err := o.pool.Exec(t.Context(), `INSERT INTO signup_domains (name, created_at) VALUES ('example.com', now())`); err != nil {
		t.Fatal(err)
	}
	wantLogin(t, o.signIn("google", fakeAccount{id: "g-3", email: "eve@sub.example.com", verified: true}), signupClosed)
	bob := o.me(o.signIn("google", fakeAccount{id: "g-2", email: "bob@example.com", name: "", verified: true}))
	if bob.Role != UserRoleMember || bob.Name != "bob" {
		t.Fatalf("bob %+v", bob)
	}

	b := &browser{t: t, h: o.h}
	b.call(http.MethodPost, "/v1/auth/login", `{"email":"bob@example.com","password":"correct horse battery"}`, http.StatusUnauthorized, nil)
}
