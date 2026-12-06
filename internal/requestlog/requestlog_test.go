package requestlog

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestID(t *testing.T) {
	at := time.Date(2026, 12, 5, 21, 14, 58, 123456000, time.UTC)
	id := NewID(at)
	if len(id) != len("req_")+stampWidth+8 || id == NewID(at) {
		t.Fatalf("id %q", id)
	}
	got, ok := AtOf(id)
	if !ok || !got.Equal(at) {
		t.Fatalf("AtOf(%q) = %v, %v", id, got, ok)
	}
	for _, bad := range []string{"", "req_", "msg_000000000000abcdefgh", "req_zzzzzzzzzzzz!", "req_000000000000abcdefgh"} {
		if _, ok := AtOf(bad); ok {
			t.Errorf("AtOf(%q) ok", bad)
		}
	}
}

func TestRedact(t *testing.T) {
	body := `{"email":"ana@example.com","password":"correct \"horse\"","code":"246810","subject":"Hi"}`
	if got := RequestBody(body); got != `{"email":"ana@example.com","password":"[redacted]","code":"[redacted]","subject":"Hi"}` {
		t.Errorf("request body: %s", got)
	}
	if got := RequestBody(`{"password":"cut off mid`); got != `{"password":"[redacted]"` {
		t.Errorf("cut body: %s", got)
	}
	if got := ResponseBody(`{"key":"afl_secret","code":"5.1.1"}`); got != `{"key":"[redacted]","code":"5.1.1"}` {
		t.Errorf("response body: %s", got)
	}
	if got := Query("state=s&window=24h&code=c"); got != "code=[redacted]&state=[redacted]&window=24h" {
		t.Errorf("query: %s", got)
	}
	if got := SMTPSession("EHLO a.example\nAUTH PLAIN AGFuYQBwdw==\nMAIL FROM:<a@example.com>"); got != "EHLO a.example\nAUTH PLAIN [redacted]\nMAIL FROM:<a@example.com>" {
		t.Errorf("smtp: %q", got)
	}
	h := Headers(http.Header{"Authorization": {"Bearer x"}, "Cookie": {"a=b"}, "Accept": {"a", "b"}})
	if h["Authorization"] != Redacted || h["Cookie"] != Redacted || h["Accept"] != "a, b" {
		t.Errorf("headers: %v", h)
	}
	if got := clean("a\x00b\xffc"); got != "a�b�c" {
		t.Errorf("clean: %q", got)
	}
}

func TestCapture(t *testing.T) {
	if h := http.NotFoundHandler(); Capture(nil, SourceConsole, h) == nil {
		t.Fatal("nil recorder")
	}
	rec := &Recorder{entries: make(chan Entry, 4), Now: time.Now, BodyLimit: BodyLimit}
	big := strings.Repeat("x", BodyLimit+10)
	h := Capture(rec, SourceConsole, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		note := NoteOf(r.Context())
		note.SetActor(Actor{Type: ActorUser, ID: "u1", Name: "ana@example.com"})
		note.SetOperation("listMessages")
		note.AddMessages("msg_1")
		if r.URL.Path == "/skip" {
			note.Skip()
		}
		w.Header().Set("Set-Cookie", "afluem=s")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(b)
	}))
	for _, path := range []string{"/v1/messages", "/skip"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(big))
		req.RemoteAddr = "203.0.113.41:5555"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Body.Len() != len(big) {
			t.Fatalf("the handler read %d bytes", w.Body.Len())
		}
	}
	if len(rec.entries) != 1 {
		t.Fatalf("%d entries, want 1", len(rec.entries))
	}
	e := <-rec.entries
	if e.Status != http.StatusCreated || e.IP != "203.0.113.41" || e.Operation != "listMessages" || e.Actor.Name != "ana@example.com" ||
		!slices.Equal(e.MessageIDs, []string{"msg_1"}) || !e.RequestCut || !e.ResponseCut || len(e.RequestBody) != BodyLimit ||
		e.ResponseHeaders["Set-Cookie"] != Redacted || !strings.HasPrefix(e.ID, "req_") {
		t.Fatalf("entry: %+v", e)
	}
	for range 5 {
		rec.Record(e)
	}
	if rec.dropped.Load() != 1 {
		t.Fatalf("dropped %d, want 1", rec.dropped.Load())
	}
}

func TestPartitions(t *testing.T) {
	pool := connectiontest.Database(t)
	now := time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC)
	p := &Partitions{Pool: pool, Log: slog.New(slog.DiscardHandler), Retention: 21 * 24 * time.Hour, Now: func() time.Time { return now }}
	names := func() []string {
		rows, err := pool.Query(t.Context(), `SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
JOIN pg_class parent ON parent.oid = i.inhparent WHERE parent.relname = 'request_logs' ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			_ = rows.Scan(&n)
			out = append(out, n)
		}
		return out
	}
	if err := p.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{"request_logs_20261204", "request_logs_20261205", "request_logs_20261206", "request_logs_20261207"}
	if got := names(); !slices.Equal(got, want) {
		t.Fatalf("partitions %v, want %v", got, want)
	}
	rec := NewRecorder(pool, slog.New(slog.DiscardHandler), 4)
	rec.Record(Entry{ID: NewID(now), At: now, Source: SourceSMTP, Method: "SMTP", Path: "submission", Status: 250, RequestBody: "EHLO a"})
	rec.Flush(t.Context())
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM request_logs_20261205").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows %d, %v", n, err)
	}
	now = now.Add(23 * 24 * time.Hour)
	if err := p.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := names()
	if slices.Contains(got, "request_logs_20261205") || slices.Contains(got, "request_logs_20261206") || !slices.Contains(got, "request_logs_20261207") || !slices.Contains(got, "request_logs_20261229") {
		t.Fatalf("after 23 days: %v", got)
	}
}

func TestCaptureKeepsBodiesUpToTheLimit(t *testing.T) {
	for _, tc := range []struct {
		limit, want int
		cut         bool
	}{
		{limit: 0, want: 0, cut: true},
		{limit: 5, want: 5, cut: true},
		{limit: 64, want: 11, cut: false},
		{limit: MaxBodyLimit + 1, want: 11, cut: false},
		{limit: -1, want: 0, cut: true},
	} {
		rec := &Recorder{entries: make(chan Entry, 1), Now: time.Now, BodyLimit: tc.limit}
		h := Capture(rec, SourceAPIKey, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			_, _ = w.Write(b)
		}))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/emails", strings.NewReader(`{"to":"ab"}`)))
		e := <-rec.entries
		if w.Body.String() != `{"to":"ab"}` || len(e.RequestBody) != tc.want || len(e.ResponseBody) != tc.want ||
			e.RequestCut != tc.cut || e.ResponseCut != tc.cut {
			t.Errorf("limit %d: request %q cut %v, response %q cut %v", tc.limit, e.RequestBody, e.RequestCut, e.ResponseBody, e.ResponseCut)
		}
	}
}
