package httpapi

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/auth"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
)

var codeLine = regexp.MustCompile(`\r\n([0-9]{6})\r\n`)

func codeSentTo(t *testing.T, pool *pgxpool.Pool, email string) (string, int) {
	t.Helper()
	var raws [][]byte
	rows, err := pool.Query(t.Context(), `SELECT b.raw FROM mta_queue q JOIN mta_bodies b ON b.id = q.body_id WHERE q.recipient = $1 ORDER BY q.created_at`, email)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		raws = append(raws, raw)
	}
	if len(raws) == 0 {
		return "", 0
	}
	m := codeLine.FindSubmatch(raws[len(raws)-1])
	if m == nil {
		t.Fatalf("no code in %s", raws[len(raws)-1])
	}
	return string(m[1]), len(raws)
}

func newSignupInstance(t *testing.T) (*pgxpool.Pool, http.Handler, *browser) {
	t.Helper()
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state)
		SELECT id, 'eni-1', '203.0.113.10', '127.0.0.1', 'eipalloc-1', 'eipassoc-1', now(), now(), 'o1.mail.example.com', 'active' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	h := New(Deps{Pool: pool, Secrets: box, Hostname: "mail.example.com", PublicURL: "https://mail.example.com",
		Enqueuer: &queue.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}})
	admin := &browser{t: t, h: h, origin: "https://mail.example.com"}
	admin.call(http.MethodPost, "/v1/auth/signup", anaSignUp, http.StatusCreated, nil)
	return pool, h, admin
}

const openSignup = `{"allowed_domains":["Example.COM.","example.com"],"sender":"accounts@Example.com"}`

func TestSignUpByAllowedDomainWithACode(t *testing.T) {
	pool, h, admin := newSignupInstance(t)

	var state AuthState
	admin.call(http.MethodGet, "/v1/auth/state", "", http.StatusOK, &state)
	if state.SignupOpen {
		t.Fatal("sign up open with no allowed domain")
	}
	var set SignUpSettings
	admin.call(http.MethodGet, "/v1/settings/sign-up", "", http.StatusOK, &set)
	if set.CanSend || set.Blocker == nil || *set.Blocker != "choose the address the codes come from" || len(set.AllowedDomains) != 0 {
		t.Fatalf("settings %+v", set)
	}
	admin.call(http.MethodPut, "/v1/settings/sign-up", `{"allowed_domains":["example.com"],"sender":"accounts@other.org"}`, http.StatusUnprocessableEntity, nil)
	admin.call(http.MethodPut, "/v1/settings/sign-up", `{"allowed_domains":["not a domain"],"sender":""}`, http.StatusBadRequest, nil)
	admin.call(http.MethodPut, "/v1/settings/sign-up", `{"allowed_domains":["example.com"],"sender":"Accounts <accounts@example.com>"}`, http.StatusBadRequest, nil)
	set = SignUpSettings{}
	admin.call(http.MethodPut, "/v1/settings/sign-up", openSignup, http.StatusOK, &set)
	if !set.CanSend || set.Blocker != nil || set.Sender == nil || *set.Sender != "accounts@example.com" || strings.Join(set.AllowedDomains, ",") != "example.com" {
		t.Fatalf("settings %+v", set)
	}
	admin.call(http.MethodGet, "/v1/auth/state", "", http.StatusOK, &state)
	if !state.SignupOpen || state.SetupRequired {
		t.Fatalf("state %+v", state)
	}

	guest := &browser{t: t, h: h, origin: "https://mail.example.com"}
	guest.call(http.MethodPost, "/v1/auth/signup", `{"email":"eve@other.org","password":"correct horse battery"}`, http.StatusForbidden, nil)
	guest.call(http.MethodPost, "/v1/auth/signup", `{"email":"eve@sub.example.com","password":"correct horse battery"}`, http.StatusForbidden, nil)
	guest.call(http.MethodPost, "/v1/auth/signup", `{"email":"bob@example.com","password":"short"}`, http.StatusBadRequest, nil)
	var pending SignUpPending
	guest.call(http.MethodPost, "/v1/auth/signup", `{"email":"Bob@Example.com","password":"correct horse battery","name":"Bob"}`, http.StatusAccepted, &pending)
	if pending.Email != "bob@example.com" || guest.cookie != nil {
		t.Fatalf("pending %+v, cookie %v", pending, guest.cookie)
	}
	code, n := codeSentTo(t, pool, "bob@example.com")
	if n != 1 {
		t.Fatalf("%d codes", n)
	}
	var raw string
	_ = pool.QueryRow(t.Context(), `SELECT convert_from(b.raw, 'UTF8') FROM mta_queue q JOIN mta_bodies b ON b.id = q.body_id WHERE q.recipient = 'bob@example.com'`).Scan(&raw)
	if !strings.Contains(raw, "From: \"afluem\" <accounts@example.com>") || !strings.Contains(raw, "Subject: Your afluem sign-up code") || !strings.Contains(raw, "https://mail.example.com") {
		t.Fatalf("the code email:\n%s", raw)
	}
	var stored []byte
	_ = pool.QueryRow(t.Context(), `SELECT code_hash FROM signup_codes`).Scan(&stored)
	if bytes.Contains(stored, []byte(code)) {
		t.Fatal("the database keeps the code")
	}
	guest.call(http.MethodPost, "/v1/auth/signup", `{"email":"bob@example.com","password":"correct horse battery"}`, http.StatusAccepted, nil)
	if _, n := codeSentTo(t, pool, "bob@example.com"); n != 1 {
		t.Fatalf("a second code within a minute: %d", n)
	}

	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	guest.call(http.MethodPost, "/v1/auth/signup/verify", `{"email":"bob@example.com","code":"12345"}`, http.StatusBadRequest, nil)
	guest.call(http.MethodPost, "/v1/auth/signup/verify", `{"email":"bob@example.com","code":"`+wrong+`"}`, http.StatusBadRequest, nil)
	var bob User
	guest.call(http.MethodPost, "/v1/auth/signup/verify", `{"email":"bob@example.com","code":"`+code+`"}`, http.StatusCreated, &bob)
	if bob.Role != UserRoleMember || bob.Name != "Bob" || bob.Email != "bob@example.com" || guest.cookie == nil {
		t.Fatalf("bob %+v", bob)
	}
	guest.call(http.MethodGet, "/v1/me", "", http.StatusOK, nil)
	guest.call(http.MethodGet, "/v1/settings/sign-up", "", http.StatusOK, nil)
	guest.call(http.MethodPut, "/v1/settings/sign-up", `{"allowed_domains":["other.org"],"sender":""}`, http.StatusForbidden, nil)
	guest.call(http.MethodPost, "/v1/auth/signup/verify", `{"email":"bob@example.com","code":"`+code+`"}`, http.StatusBadRequest, nil)
	guest.cookie = nil
	guest.call(http.MethodPost, "/v1/auth/login", `{"email":"bob@example.com","password":"correct horse battery"}`, http.StatusOK, nil)

	guest.call(http.MethodPost, "/v1/auth/signup", `{"email":"ana@example.com","password":"correct horse battery"}`, http.StatusAccepted, nil)
	if _, n := codeSentTo(t, pool, "ana@example.com"); n != 0 {
		t.Fatal("a code went to an email that has an account")
	}

	var m MessageList
	admin.call(http.MethodGet, "/v1/messages?source=signup", "", http.StatusOK, &m)
	if len(m.Data) != 1 || m.Data[0].Source == nil || m.Data[0].Source.Name != "Sign-up code" {
		t.Fatalf("the code email in Messages %+v", m.Data)
	}
}

func TestSignUpCodeLimits(t *testing.T) {
	pool, h, admin := newSignupInstance(t)
	admin.call(http.MethodPut, "/v1/settings/sign-up", openSignup, http.StatusOK, nil)
	guest := &browser{t: t, h: h}
	start := func(email string) string {
		guest.call(http.MethodPost, "/v1/auth/signup", `{"email":"`+email+`","password":"correct horse battery"}`, http.StatusAccepted, nil)
		code, _ := codeSentTo(t, pool, email)
		return code
	}
	verify := func(email, code string, want int) {
		guest.call(http.MethodPost, "/v1/auth/signup/verify", `{"email":"`+email+`","code":"`+code+`"}`, want, nil)
	}
	other := func(code string) string {
		if code == "000000" {
			return "111111"
		}
		return "000000"
	}

	code := start("carol@example.com")
	for range auth.CodeAttempts {
		verify("carol@example.com", other(code), http.StatusBadRequest)
	}
	verify("carol@example.com", code, http.StatusBadRequest)

	code = start("dave@example.com")
	if _, err := pool.Exec(t.Context(), `UPDATE signup_codes SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	verify("dave@example.com", code, http.StatusBadRequest)

	code = start("erin@example.com")
	if _, err := pool.Exec(t.Context(), `UPDATE signup_codes SET sent_at = now() - interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	again := start("erin@example.com")
	if _, n := codeSentTo(t, pool, "erin@example.com"); n != 2 {
		t.Fatalf("%d codes after a minute", n)
	}
	if again != code {
		verify("erin@example.com", code, http.StatusBadRequest)
	}
	admin.call(http.MethodPut, "/v1/settings/sign-up", `{"allowed_domains":[],"sender":"accounts@example.com"}`, http.StatusOK, nil)
	verify("erin@example.com", again, http.StatusForbidden)
	guest.call(http.MethodPost, "/v1/auth/signup", `{"email":"fay@example.com","password":"correct horse battery"}`, http.StatusForbidden, nil)
	var n int
	_ = pool.QueryRow(t.Context(), `SELECT count(*) FROM users`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d users", n)
	}
}

func TestSignUpStaysClosedWithoutDKIMKey(t *testing.T) {
	pool := connectiontest.Database(t)
	b := &browser{t: t, h: New(Deps{Pool: pool})}
	b.call(http.MethodPost, "/v1/auth/signup", anaSignUp, http.StatusCreated, nil)
	var set SignUpSettings
	b.call(http.MethodGet, "/v1/settings/sign-up", "", http.StatusOK, &set)
	if set.CanSend || set.Blocker == nil || !strings.Contains(*set.Blocker, "AFLUEM_SECRET_KEY") {
		t.Fatalf("settings %+v", set)
	}
}
