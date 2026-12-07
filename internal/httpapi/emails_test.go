package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
)

type sender struct {
	*api
	key ApiKeyCreated
}

func newSender(t *testing.T, enqueue bool) *sender {
	t.Helper()
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	d := Deps{Pool: pool, Secrets: box, Hostname: "mail.example.com"}
	if enqueue {
		d.Enqueuer = &queue.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}
	}
	s := &sender{api: &api{t: t, pool: pool, h: New(d)}}
	s.do(http.MethodPost, "/v1/api-keys", `{"name":"billing"}`, http.StatusCreated, &s.key)
	return s
}

func (s *sender) send(auth, idem, body string, want int) (*httptest.ResponseRecorder, EmailQueued) {
	s.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/emails", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	s.h.ServeHTTP(rec, req)
	if rec.Code != want {
		s.t.Fatalf("POST /v1/emails: %d, want %d: %s", rec.Code, want, rec.Body)
	}
	var out EmailQueued
	if want == http.StatusAccepted {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			s.t.Fatal(err)
		}
	} else if rec.Header().Get("Content-Type") != "application/problem+json" {
		s.t.Fatalf("%d without problem details", rec.Code)
	}
	return rec, out
}

func (s *sender) bearer() string { return "Bearer " + s.key.Key }

func queued(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const simple = `{"from":"Acme <billing@example.com>","to":["ana@example.org"],"subject":"Receipt","text":"Paid."}`

func TestSendEmailNeedsAnActiveKey(t *testing.T) {
	s := newSender(t, true)
	other := s.key.Prefix + "_" + strings.Repeat("A", 43)
	for _, auth := range []string{"", "Basic " + s.key.Key, "Bearer", "Bearer afl_nope", "Bearer " + other, "Bearer afl_aaaaaaaa_" + strings.Repeat("A", 43)} {
		rec, _ := s.send(auth, "", simple, http.StatusUnauthorized)
		if rec.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%q: no WWW-Authenticate", auth)
		}
	}
	if queued(t, s.pool) != 0 {
		t.Fatal("an unauthenticated request queued mail")
	}

	s.send("bearer  "+s.key.Key, "", simple, http.StatusAccepted)
	var used time.Time
	if err := s.pool.QueryRow(t.Context(), `SELECT last_used_at FROM api_keys WHERE id = $1`, s.key.Id).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if !used.Equal(used.Truncate(time.Minute)) || time.Since(used) > 2*time.Minute {
		t.Errorf("last_used_at %v", used)
	}

	s.do(http.MethodDelete, "/v1/api-keys/"+s.key.Id, "", http.StatusNoContent, nil)
	s.send(s.bearer(), "", simple, http.StatusUnauthorized)
	s.do(http.MethodGet, "/v1/api-keys", "", http.StatusOK, nil)
}

func TestSendEmailQueuesEachRecipientAndLeavesOutTheSuppressed(t *testing.T) {
	s := newSender(t, true)
	s.do(http.MethodPost, "/v1/suppressions", `{"recipient":"gone@example.org","topic":"*"}`, http.StatusCreated, nil)
	s.do(http.MethodPost, "/v1/suppressions", `{"recipient":"news@example.org","topic":"*marketing"}`, http.StatusCreated, nil)

	_, out := s.send(s.bearer(), "", `{"from":"Acme <billing@example.com>","to":["Ana <Ana@Example.org>","gone@example.org","news@example.org","ana@example.org"],
		"subject":"Recibo de março","text":"Paid.","html":"<p>Paid.</p>","reply_to":"help@example.com","headers":{"X-Invoice":"42","List-Unsubscribe":"<https://example.com/u>"}}`, http.StatusAccepted)
	if len(out.Data) != 2 || out.Data[0].To != "ana@example.org" || out.Data[1].To != "news@example.org" {
		t.Fatalf("data %+v", out.Data)
	}
	if len(out.Suppressed) != 1 || out.Suppressed[0].To != "gone@example.org" || out.Suppressed[0].Reason != SuppressionReasonManual {
		t.Fatalf("suppressed %+v", out.Suppressed)
	}
	var raw string
	if err := s.pool.QueryRow(t.Context(), `SELECT convert_from(b.raw, 'UTF8') FROM mta_queue q JOIN mta_bodies b ON b.id = q.body_id WHERE q.id::text = (SELECT provider_message_id FROM messages WHERE id = $1)`, out.Data[0].Id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"From: \"Acme\" <billing@example.com>", "Reply-To: <help@example.com>", "X-Invoice: 42",
		"List-Unsubscribe: <https://example.com/u>", "Subject: =?utf-8?q?Recibo_de_mar=C3=A7o?=", "multipart/alternative", "text/plain; charset=utf-8", "<p>Paid.</p>"} {
		if !strings.Contains(raw, want) {
			t.Errorf("message lacks %q:\n%s", want, raw)
		}
	}
	rows, err := s.pool.Query(t.Context(), `SELECT source_type, source_id FROM messages WHERE id::text = ANY($1)`, []string{out.Data[0].Id, out.Data[1].Id})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var typ, id string
		if err := rows.Scan(&typ, &id); err != nil {
			t.Fatal(err)
		}
		if typ != "api_key" || id != s.key.Id {
			t.Errorf("source %s %s", typ, id)
		}
		n++
	}
	if n != 2 {
		t.Fatalf("%d messages carry a source", n)
	}

	_, out = s.send(s.bearer(), "", `{"from":"billing@example.com","to":["news@example.org","ana@example.org"],"subject":"News","text":"Hi.","category":"marketing"}`, http.StatusAccepted)
	if len(out.Data) != 1 || out.Data[0].To != "ana@example.org" || len(out.Suppressed) != 1 || out.Suppressed[0].To != "news@example.org" {
		t.Fatalf("marketing %+v", out)
	}

	before := queued(t, s.pool)
	s.send(s.bearer(), "", `{"from":"billing@example.com","to":["gone@example.org"],"subject":"x","text":"x"}`, http.StatusUnprocessableEntity)
	if queued(t, s.pool) != before {
		t.Fatal("a send to only suppressed recipients queued mail")
	}
}

func TestSendEmailRefusesWhatItCannotSend(t *testing.T) {
	s := newSender(t, true)
	many := `"a@example.org"` + strings.Repeat(`,"a@example.org"`, 50)
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"from":"billing@example.com","to":["ana@example.org"],"subject":"x"}`, http.StatusBadRequest},
		{`{"from":"billing@example.com","to":["ana@example.org"],"subject":"x\r\nBcc: e@example.net","text":"x"}`, http.StatusBadRequest},
		{`{"from":"billing@example.com","to":["ana@example.org"],"subject":"x","text":"x","headers":{"Bcc":"e@example.net"}}`, http.StatusBadRequest},
		{`{"from":"billing@example.com","to":["ana@example.org"],"subject":"x","text":"x","headers":{"X-A":"1\r\nBcc: e@example.net"}}`, http.StatusBadRequest},
		{`{"from":"billing@example.com","to":[` + many + `],"subject":"x","text":"x"}`, http.StatusBadRequest},
		{`{"from":"billing@example.com","to":["not an address"],"subject":"x","text":"x"}`, http.StatusBadRequest},
		{`{"from":"billing@example.net","to":["ana@example.org"],"subject":"x","text":"x"}`, http.StatusUnprocessableEntity},
		{`{"from":"billing@example.com","to":["ana@example.org"],"subject":"x","text":"x","ip_pool":"nope"}`, http.StatusUnprocessableEntity},
	} {
		s.send(s.bearer(), "", c.body, c.want)
	}
	if queued(t, s.pool) != 0 {
		t.Fatal("a refused send queued mail")
	}
	s.send(s.bearer(), "", `{"from":"news@mail.example.com","to":["ana@example.org"],"subject":"x","text":"x","ip_pool":"default"}`, http.StatusAccepted)

	off := newSender(t, false)
	off.send(off.bearer(), "", simple, http.StatusServiceUnavailable)
}

func TestSendEmailIdempotencyKey(t *testing.T) {
	s := newSender(t, true)
	first, out := s.send(s.bearer(), "order-42", simple, http.StatusAccepted)
	if first.Header().Get("Idempotent-Replayed") != "" {
		t.Fatal("the first answer says it is replayed")
	}
	again, replayed := s.send(s.bearer(), "order-42", simple, http.StatusAccepted)
	if again.Header().Get("Idempotent-Replayed") != "true" || replayed.Data[0].Id != out.Data[0].Id || queued(t, s.pool) != 1 {
		t.Fatalf("replay %+v, %d queued", replayed, queued(t, s.pool))
	}
	s.send(s.bearer(), "order-42", strings.Replace(simple, "Paid.", "Paid twice.", 1), http.StatusUnprocessableEntity)

	var other ApiKeyCreated
	s.do(http.MethodPost, "/v1/api-keys", `{"name":"other"}`, http.StatusCreated, &other)
	s.send("Bearer "+other.Key, "order-42", simple, http.StatusAccepted)
	if queued(t, s.pool) != 2 {
		t.Fatal("a key's Idempotency-Key held back another key's send")
	}

	if _, err := s.pool.Exec(t.Context(), `UPDATE idempotency_keys SET created_at = created_at - interval '25 hours'`); err != nil {
		t.Fatal(err)
	}
	_, fresh := s.send(s.bearer(), "order-42", simple, http.StatusAccepted)
	if fresh.Data[0].Id == out.Data[0].Id || queued(t, s.pool) != 3 {
		t.Fatal("an Idempotency-Key older than 24 hours was replayed")
	}
	var left int
	_ = s.pool.QueryRow(t.Context(), `SELECT count(*) FROM idempotency_keys`).Scan(&left)
	if left != 2 {
		t.Errorf("%d idempotency keys left, want the fresh one and the other key's, which retention deletes", left)
	}
	s.send(s.bearer(), strings.Repeat("k", 257), simple, http.StatusBadRequest)
}

func TestSendEmailIdempotencyKeyQueuesOnceUnderConcurrency(t *testing.T) {
	s := newSender(t, true)
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for range 8 {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/emails", strings.NewReader(simple))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", s.bearer())
			req.Header.Set("Idempotency-Key", "same")
			s.h.ServeHTTP(rec, req)
			codes <- rec.Code
		})
	}
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != http.StatusAccepted && c != http.StatusConflict {
			t.Errorf("answer %d", c)
		}
	}
	if n := queued(t, s.pool); n != 1 {
		t.Fatalf("%d messages queued for one Idempotency-Key", n)
	}
}

func TestSentMessagesShowTheirSourceAndPool(t *testing.T) {
	s := newSender(t, true)
	s.do(http.MethodPost, "/v1/ip-pools", `{"name":"bulk"}`, http.StatusCreated, nil)
	s.send(s.bearer(), "", `{"from":"billing@example.com","to":["ana@example.org"],"subject":"Bulk","text":"x","ip_pool":"bulk"}`, http.StatusAccepted)
	s.send(s.bearer(), "", simple, http.StatusAccepted)

	var list MessageList
	s.do(http.MethodGet, "/v1/messages?window=24h", "", http.StatusOK, &list)
	if len(list.Data) != 2 {
		t.Fatalf("%d messages", len(list.Data))
	}
	want := Source{Type: SourceTypeApiKey, Id: s.key.Id, Name: "billing"}
	pools := map[string]string{}
	for _, m := range list.Data {
		if m.Source == nil || *m.Source != want || m.IpPool == nil {
			t.Fatalf("message %+v", m)
		}
		pools[m.Subject] = *m.IpPool
	}
	if pools["Bulk"] != "bulk" || pools["Receipt"] != "default" {
		t.Fatalf("pools %v", pools)
	}
	var one MessageDetail
	s.do(http.MethodGet, "/v1/messages/"+list.Data[0].Id, "", http.StatusOK, &one)
	if one.Source == nil || *one.Source != want || one.IpPool == nil {
		t.Fatalf("detail %+v", one)
	}

	for _, c := range []struct {
		query string
		want  int
	}{
		{"source=" + s.key.Id, 2},
		{"source=key_01", 0},
		{"ip_pool=bulk", 1},
		{"ip_pool=bulk&ip_pool=default", 2},
		{"ip_pool=nope", 0},
		{"source=" + s.key.Id + "&ip_pool=default", 1},
	} {
		s.do(http.MethodGet, "/v1/messages?window=24h&"+c.query, "", http.StatusOK, &list)
		if len(list.Data) != c.want || list.Total != c.want {
			t.Errorf("%s: %d messages, total %d, want %d", c.query, len(list.Data), list.Total, c.want)
		}
	}

	var pl IpPoolList
	s.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pl)
	for _, p := range pl.Data {
		if len(p.Sources) != 1 || p.Sources[0] != want {
			t.Fatalf("pool %s sources %+v", p.Name, p.Sources)
		}
	}
	var first time.Time
	_ = s.pool.QueryRow(t.Context(), `SELECT max(last_sent_at) FROM pool_sources WHERE source_id = $1`, s.key.Id).Scan(&first)
	s.send(s.bearer(), "", simple, http.StatusAccepted)
	var again time.Time
	_ = s.pool.QueryRow(t.Context(), `SELECT max(last_sent_at) FROM pool_sources WHERE source_id = $1`, s.key.Id).Scan(&again)
	if !again.Equal(first) {
		t.Error("a send within a minute moved last_sent_at")
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE pool_sources SET last_sent_at = last_sent_at - interval '25 hours'`); err != nil {
		t.Fatal(err)
	}
	s.do(http.MethodGet, "/v1/ip-pools", "", http.StatusOK, &pl)
	for _, p := range pl.Data {
		if len(p.Sources) != 0 {
			t.Fatalf("pool %s keeps a source older than 24 hours: %+v", p.Name, p.Sources)
		}
	}
}

func TestAKeyStopsAtItsHourlyLimit(t *testing.T) {
	s := newSender(t, true)
	for _, body := range []string{`{"name":"x","messages_per_hour":0}`, `{"name":"x","messages_per_hour":100000001}`} {
		s.do(http.MethodPost, "/v1/api-keys", body, http.StatusBadRequest, nil)
	}
	var limited ApiKeyCreated
	s.do(http.MethodPost, "/v1/api-keys", `{"name":"newsletter","messages_per_hour":2}`, http.StatusCreated, &limited)
	if limited.MessagesPerHour == nil || *limited.MessagesPerHour != 2 {
		t.Fatalf("created %+v", limited)
	}
	s.key = limited
	s.send(s.bearer(), "", `{"from":"billing@example.com","to":["a@example.org","b@example.org"],"subject":"Hi","text":"Hi."}`, http.StatusAccepted)
	rec, _ := s.send(s.bearer(), "", simple, http.StatusTooManyRequests)
	if ra, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || ra < 1 || ra > 3600 || !strings.Contains(rec.Body.String(), "2 messages an hour") {
		t.Fatalf("429: Retry-After %q, %s", rec.Header().Get("Retry-After"), rec.Body)
	}
	if queued(t, s.pool) != 2 {
		t.Fatal("the refused request queued mail")
	}

	var keys ApiKeyList
	s.do(http.MethodGet, "/v1/api-keys", "", http.StatusOK, &keys)
	for _, k := range keys.Data {
		if (k.Id == limited.Id) != (k.MessagesPerHour != nil) {
			t.Fatalf("list %+v", k)
		}
	}
	for _, body := range []string{`{"messages_per_hour":-1}`, `{"messages_per_hour":100000001}`} {
		s.do(http.MethodPatch, "/v1/api-keys/"+limited.Id, body, http.StatusBadRequest, nil)
	}
	s.do(http.MethodPatch, "/v1/api-keys/"+uuid.NewString(), `{"messages_per_hour":5}`, http.StatusNotFound, nil)
	s.do(http.MethodPatch, "/v1/api-keys/k1", `{"messages_per_hour":5}`, http.StatusNotFound, nil)
	var k ApiKey
	s.do(http.MethodPatch, "/v1/api-keys/"+limited.Id, `{"messages_per_hour":3}`, http.StatusOK, &k)
	if k.MessagesPerHour == nil || *k.MessagesPerHour != 3 {
		t.Fatalf("patched %+v", k)
	}
	s.send(s.bearer(), "", simple, http.StatusAccepted)
	s.send(s.bearer(), "", simple, http.StatusTooManyRequests)
	k = ApiKey{}
	s.do(http.MethodPatch, "/v1/api-keys/"+limited.Id, `{"messages_per_hour":0}`, http.StatusOK, &k)
	if k.MessagesPerHour != nil {
		t.Fatalf("0 kept a limit: %+v", k)
	}
	s.send(s.bearer(), "", simple, http.StatusAccepted)
}

func TestAnAcceptedKeyIsNotRefusedForBadRequests(t *testing.T) {
	s := newSender(t, false)
	for i := range refusedLimit.burst + 5 {
		if rec, _ := s.send(s.bearer(), "", "{", http.StatusBadRequest); rec.Code != http.StatusBadRequest {
			t.Fatalf("request %d: %d", i+1, rec.Code)
		}
	}
}
