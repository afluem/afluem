package requestlog

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/afluem/afluem/internal/metrics"
)

func TestID(t *testing.T) {
	at := time.Date(2026, 12, 5, 21, 14, 58, 123456000, time.UTC)
	id := NewID(at)
	if u, err := uuid.Parse(id); err != nil || u.Version() != 7 || id == NewID(at) {
		t.Fatalf("id %q", id)
	}
	got, ok := AtOf(id)
	if !ok || !got.Equal(at.Truncate(time.Millisecond)) {
		t.Fatalf("AtOf(%q) = %v, %v", id, got, ok)
	}
	for _, bad := range []string{"", "req_", "msg_000000000000abcdefgh", uuid.New().String(), "0193a5c2-7d4e-7b1a-9f0e-2c6d8e4b1a3"} {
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

func recorder(t *testing.T, size, limit int, sendBodies bool) (*Recorder, func() []Entry) {
	t.Helper()
	rec := NewRecorder(nil, slog.New(slog.DiscardHandler), size)
	rec.BodyLimit, rec.SendBodies = limit, sendBodies
	var got []Entry
	rec.w.Write = func(_ context.Context, batch []Entry) error {
		got = append(got, batch...)
		return nil
	}
	return rec, func() []Entry {
		got = nil
		rec.Flush(t.Context())
		return got
	}
}

func TestCapture(t *testing.T) {
	if h := http.NotFoundHandler(); Capture(nil, SourceConsole, h) == nil {
		t.Fatal("nil recorder")
	}
	rec, written := recorder(t, 4, BodyLimit, false)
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
	got := written()
	if len(got) != 1 {
		t.Fatalf("%d entries, want 1", len(got))
	}
	e := got[0]
	if e.Status != http.StatusCreated || e.IP != "203.0.113.41" || e.Operation != "listMessages" || e.Actor.Name != "ana@example.com" ||
		!slices.Equal(e.MessageIDs, []string{"msg_1"}) || !e.RequestCut || !e.ResponseCut || len(e.RequestBody) != BodyLimit ||
		e.ResponseHeaders["Set-Cookie"] != Redacted || !uuidV7(e.ID) {
		t.Fatalf("entry: %+v", e)
	}
	for range 5 {
		rec.Record(e)
	}
	if n := len(written()); n != 4 {
		t.Fatalf("written %d of 5 into a buffer of 4, want 4", n)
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
		rec, written := recorder(t, 1, tc.limit, false)
		h := Capture(rec, SourceAPIKey, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			_, _ = w.Write(b)
		}))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/emails", strings.NewReader(`{"to":"ab"}`)))
		e := written()[0]
		if w.Body.String() != `{"to":"ab"}` || len(e.RequestBody) != tc.want || len(e.ResponseBody) != tc.want ||
			e.RequestCut != tc.cut || e.ResponseCut != tc.cut {
			t.Errorf("limit %d: request %q cut %v, response %q cut %v", tc.limit, e.RequestBody, e.RequestCut, e.ResponseBody, e.ResponseCut)
		}
	}
}

func TestCaptureLeavesOutTheBodyOfASend(t *testing.T) {
	for _, keep := range []bool{false, true} {
		rec, written := recorder(t, 1, BodyLimit, keep)
		h := Capture(rec, SourceAPIKey, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			NoteOf(r.Context()).MarkSend()
			_, _ = io.ReadAll(r.Body)
			_, _ = w.Write([]byte(`{"id":"m1"}`))
		}))
		req := httptest.NewRequest(http.MethodPost, "/v1/emails", strings.NewReader(`{"to":"ab"}`))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(httptest.NewRecorder(), req)
		e := written()[0]
		if kept := e.RequestBody == `{"to":"ab"}`; kept != keep || e.RequestCut == keep || e.ResponseBody != `{"id":"m1"}` ||
			e.RequestHeaders["Content-Type"] != "application/json" {
			t.Errorf("SendBodies %v: %+v", keep, e)
		}
	}
}

func TestRecordCountsDroppedEntries(t *testing.T) {
	rec := NewRecorder(nil, slog.New(slog.DiscardHandler), 1)
	dropped := metrics.RequestLogDropped.WithLabelValues("buffer_full")
	before := testutil.ToFloat64(dropped)
	rec.Record(Entry{})
	rec.Record(Entry{})
	if n := testutil.ToFloat64(dropped) - before; n != 1 {
		t.Fatalf("afluem_request_log_dropped_total{reason=buffer_full} rose by %v, want 1", n)
	}
}

func uuidV7(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.Version() == 7
}
