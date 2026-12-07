package track_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/track"
	"github.com/afluem/afluem/internal/track/links"
)

func keys(t *testing.T, b byte) *links.Keys {
	t.Helper()
	k, err := links.NewKeys(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

type events struct {
	mu  sync.Mutex
	got []track.Event
}

func (e *events) Record(ev track.Event) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.got = append(e.got, ev)
	return true
}

func (e *events) all() []track.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]track.Event(nil), e.got...)
}

var queueID = uuid.MustParse("0b9e7f5e-3c1d-4f60-9a43-6a4a2d1e8c11")

func TestOpenAnswersThePixelAndRecordsSignedOpens(t *testing.T) {
	k := keys(t, 1)
	got := &events{}
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	s := &track.Server{Keys: k, Record: got.Record, Now: func() time.Time { return at }}
	h := s.Handler()

	r := httptest.NewRequest(http.MethodGet, "/o/"+k.OpenToken(queueID), nil)
	r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Thunderbird/128.0")
	r.RemoteAddr = "198.51.100.7:4242"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/gif" || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") || rec.Body.Len() != 43 {
		t.Fatalf("pixel: %d %v %d bytes", rec.Code, rec.Header(), rec.Body.Len())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/o/forged", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 43 {
		t.Fatalf("a forged open still answers the pixel: %d", rec.Code)
	}
	evs := got.all()
	if len(evs) != 1 {
		t.Fatalf("events %+v", evs)
	}
	if e := evs[0]; e.Type != track.Opened || e.QueueID != queueID || e.Link != -1 || e.IP != "198.51.100.7" || e.Machine != "" || !e.At.Equal(at) {
		t.Errorf("open %+v", e)
	}
}

func TestClickRedirectsOnlyToSignedTargets(t *testing.T) {
	k := keys(t, 1)
	got := &events{}
	s := &track.Server{Keys: k, Record: got.Record}
	h := s.Handler()
	target := "https://example.com/pricing?plan=pro"
	tok := k.ClickToken(links.Click{QueueID: queueID, Link: 2, URL: target})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/c/"+tok, nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != target {
		t.Fatalf("click: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, path := range []string{"/c/" + keys(t, 9).ClickToken(links.Click{URL: "https://evil.example.net"}), "/c/" + k.OpenToken(queueID), "/c/x", "/elsewhere"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
			t.Errorf("%s: %d %q", path, rec.Code, rec.Header().Get("Location"))
		}
	}
	head := httptest.NewRequest(http.MethodHead, "/c/"+tok, nil)
	head.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) Safari/605.1.15")
	h.ServeHTTP(httptest.NewRecorder(), head)
	evs := got.all()
	if len(evs) != 2 || evs[0].Type != track.Clicked || evs[0].Link != 2 || evs[0].URL != target || evs[1].Machine != track.MachineScanner {
		t.Fatalf("clicks %+v", evs)
	}
}

func TestHTTPListener(t *testing.T) {
	k := keys(t, 1)
	got := &events{}
	s := &track.Server{
		Keys: k, Record: got.Record, Proxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		Hosts: hosts{"click.example.com": true},
	}
	h := s.HTTPHandler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://click.example.com/c/abc?x=1", nil))
	if rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "https://click.example.com/c/abc?x=1" {
		t.Fatalf("http: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://evil.example.net/c/abc", nil))
	if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
		t.Fatalf("a host that is not a tracking host: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	unread := &track.Server{Hosts: hosts(nil)}
	rec = httptest.NewRecorder()
	unread.HTTPHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://click.example.com/c/abc", nil))
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("before the first read of the hosts the http listener did not redirect: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	unread.HTTPHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, track.AskPath+"?domain=click.example.com", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ask before the first read of the hosts: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://click.example.com/c/abc", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("post over http: %d", rec.Code)
	}
	for host, want := range map[string]int{"click.example.com": http.StatusOK, "CLICK.example.com.": http.StatusOK, "other.example.com": http.StatusNotFound, "": http.StatusNotFound} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, track.AskPath+"?domain="+host, nil))
		if rec.Code != want {
			t.Errorf("ask %q: %d, want %d", host, rec.Code, want)
		}
	}

	proxied := httptest.NewRequest(http.MethodGet, "http://click.example.com/c/"+k.ClickToken(links.Click{QueueID: queueID, URL: "https://example.com"}), nil)
	proxied.RemoteAddr = "10.1.2.3:5555"
	proxied.Header.Set("X-Forwarded-Proto", "https")
	proxied.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, proxied)
	if rec.Code != http.StatusFound {
		t.Fatalf("a click a trusted proxy took over TLS: %d", rec.Code)
	}
	if evs := got.all(); len(evs) != 1 || evs[0].IP != "203.0.113.9" {
		t.Fatalf("the client behind the proxy %+v", evs)
	}
	spoofed := httptest.NewRequest(http.MethodGet, "http://click.example.com/c/abc", nil)
	spoofed.RemoteAddr = "203.0.113.9:5555"
	spoofed.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, spoofed)
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("X-Forwarded-Proto from a client: %d", rec.Code)
	}
}

func TestWithoutCertificates(t *testing.T) {
	var s track.Server
	if _, err := s.TLSConfig().GetCertificate(&tls.ClientHelloInfo{ServerName: "click.example.com"}); !errors.Is(err, certs.ErrNoCertificate) {
		t.Fatalf("certificate: %v", err)
	}
}

type hosts map[string]bool

func (h hosts) Allowed(host string) (bool, bool) { return h[host], h != nil }

func TestHostsAnswerFromMemory(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(secretKey)
	d, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	q := store.New(pool)
	if _, err := q.SetDomainTracking(t.Context(), store.SetDomainTrackingParams{ID: d.ID, OpenTracking: true, TrackingSubdomain: "click"}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertDomainRecord(t.Context(), store.UpsertDomainRecordParams{DomainID: d.ID, Kind: domains.KindTracking, State: "verified"}); err != nil {
		t.Fatal(err)
	}
	other, err := pgxpool.NewWithConfig(t.Context(), pool.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	h := &track.Hosts{Pool: other}
	if _, known := h.Allowed("click.example.com"); known {
		t.Fatal("the hosts were known before the first read")
	}
	if err := h.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	other.Close()
	for host, want := range map[string]bool{"click.example.com": true, "CLICK.example.com": true, "click.other.com": false} {
		if ok, known := h.Allowed(host); ok != want || !known {
			t.Errorf("%s with the database closed: %v %v, want %v", host, ok, known, want)
		}
	}
	if err := h.Refresh(t.Context()); err == nil {
		t.Fatal("a read with the database closed succeeded")
	}
	if ok, _ := h.Allowed("click.example.com"); !ok {
		t.Fatal("a failed read dropped the hosts")
	}
}

func TestMachines(t *testing.T) {
	apple := netip.MustParseAddr("17.58.1.1")
	person := netip.MustParseAddr("198.51.100.7")
	for _, c := range []struct {
		kind, ua string
		ip       netip.Addr
		header   string
		want     string
	}{
		{track.Opened, "Mozilla/5.0", person, "", track.MachineAppleMPP},
		{track.Opened, "Mozilla/5.0 (iPhone) AppleWebKit/605.1.15", apple, "", track.MachineAppleMPP},
		{track.Clicked, "Mozilla/5.0 (iPhone) AppleWebKit/605.1.15", apple, "", ""},
		{track.Opened, "Mozilla/5.0 (Windows NT 5.1; rv:11.0) Gecko Firefox/11.0 (via ggpht.com GoogleImageProxy)", person, "", ""},
		{track.Clicked, "Mozilla/5.0 (compatible; Barracuda Sentinel)", person, "", track.MachineScanner},
		{track.Clicked, "python-requests/2.32.3", person, "", track.MachineScanner},
		{track.Clicked, "", person, "", track.MachineScanner},
		{track.Clicked, "Mozilla/5.0 (Macintosh) Safari/605.1.15", person, "prefetch", track.MachinePrefetch},
		{track.Clicked, "Mozilla/5.0 (Macintosh) Safari/605.1.15", person, "", ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("User-Agent", c.ua)
		if c.header != "" {
			r.Header.Set("Sec-Purpose", c.header)
		}
		if got := track.MachineOf(r, c.kind, c.ip); got != c.want {
			t.Errorf("%s %q from %s: %q, want %q", c.kind, c.ua, c.ip, got, c.want)
		}
	}
}

type sink struct {
	mu     sync.Mutex
	fail   int
	writes [][]track.Event
}

func (s *sink) Write(_ context.Context, evs []track.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail > 0 {
		s.fail--
		return errors.New("database down")
	}
	s.writes = append(s.writes, append([]track.Event(nil), evs...))
	return nil
}

func (s *sink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, w := range s.writes {
		n += len(w)
	}
	return n
}

func TestBufferWritesBatchesAndKeepsAFailedOne(t *testing.T) {
	out := &sink{fail: 1}
	b := track.NewBuffer(out.Write, discard(), 4)
	b.Batch, b.Interval, b.Backoff = 2, 10*time.Millisecond, 20*time.Millisecond
	for range 4 {
		if !b.Record(track.Event{Type: track.Opened}) {
			t.Fatal("an event dropped below the buffer's size")
		}
	}
	if b.Record(track.Event{Type: track.Opened}) {
		t.Fatal("an event past the buffer's size was kept")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- b.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for out.count() < 4 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if out.count() != 4 {
		t.Fatalf("written %d of 4 after a failed write", out.count())
	}
	b.Record(track.Event{Type: track.Clicked})
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if out.count() != 5 {
		t.Fatalf("the last event was not written at shutdown: %d", out.count())
	}
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }
