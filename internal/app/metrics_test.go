package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/afluem/afluem/internal/pgtest"

	"github.com/afluem/afluem/internal/config"
	"github.com/afluem/afluem/internal/httpapi"
)

func TestEdgeHandlerObservesRoutesAndTrustsTheProxy(t *testing.T) {
	cfg := config.Config{PublicURL: "http://localhost:8080", TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	h := edgeHandler(cfg, nil, httpapi.Deps{})
	before := observed(t, "getHealth", "200")
	for range 3 {
		req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
		req.RemoteAddr = "10.0.0.2:5000"
		req.Header.Set("X-Forwarded-For", "192.0.2.1")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	req.RemoteAddr = "10.0.0.2:5000"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health: %d", rec.Code)
	}
	if n := observed(t, "getHealth", "200") - before; n != 1 {
		t.Fatalf("%d requests observed as getHealth 200, want 1", n)
	}
	if observed(t, "listMessages", "401") < 3 {
		t.Fatal("the 401 answers of the client behind the proxy were not observed")
	}
	for range 30 {
		req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
		req.RemoteAddr = "10.0.0.2:5000"
		req.Header.Set("X-Forwarded-For", "192.0.2.1")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	req.RemoteAddr = "10.0.0.2:5000"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("another client behind the same proxy shares the limit: %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/health", nil)
	req.RemoteAddr = "10.0.0.2:5000"
	req.Header.Set("X-Forwarded-For", "192.0.2.1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("the client past its limit behind the proxy: %d", rec.Code)
	}
	if observed(t, "/v1/", "429") == 0 {
		t.Fatal("the 429 of the limit was not observed")
	}
}

// observed is the count of afluem_http_request_duration_seconds for the
// GET requests of route answered with code.
func observed(t *testing.T, route, code string) uint64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != "afluem_http_request_duration_seconds" {
			continue
		}
		for _, m := range f.GetMetric() {
			labels := map[string]string{}
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["route"] == route && labels["code"] == code && labels["method"] == http.MethodGet {
				return m.GetHistogram().GetSampleCount()
			}
		}
	}
	return 0
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func TestRunServesMetrics(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	url := pgtest.URL(t)
	admin, public := freeAddr(t), freeAddr(t)
	cfg, err := config.Load(func(k string) (string, bool) {
		v, ok := map[string]string{"AFLUEM_DATABASE_URL": url, "AFLUEM_ADMIN_ADDR": admin, "AFLUEM_HTTP_ADDR": public}[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	listening := &listening{addrs: make(chan string, 16)}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- Run(runCtx, cfg, slog.New(listening)) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	waiting := map[string]bool{admin: true, public: true}
	for len(waiting) > 0 {
		select {
		case addr := <-listening.addrs:
			delete(waiting, addr)
		case err := <-done:
			t.Fatalf("the process stopped before it listened: %v", err)
		case <-ctx.Done():
			t.Fatal("the process did not start")
		}
	}
	resp, err := http.Get(fmt.Sprintf("http://%s/v1/health", public))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	r, err := http.Get(fmt.Sprintf("http://%s/metrics", admin))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	body := string(b)
	for _, want := range []string{
		"afluem_database_max_connections 32",
		`afluem_database_connections{state="idle"}`,
		`afluem_queue_messages{state="queued"} 0`,
		`afluem_queue_oldest_age_seconds{state="sending"} 0`,
		"afluem_webhook_backlog_deliveries 0",
		"afluem_state_scrape_success 1",
		`afluem_http_request_duration_seconds_count{code="200",method="GET",route="getHealth"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics lacks %s", want)
		}
	}
	names, err := MetricNames()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(body) {
		if f := strings.Fields(line); len(f) == 4 && f[1] == "TYPE" && strings.HasPrefix(f[2], "afluem_") && !slices.Contains(names, f[2]) {
			t.Errorf("/metrics serves %s, which MetricNames lacks", f[2])
		}
	}
}

func TestMetricNames(t *testing.T) {
	names, err := MetricNames()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSorted(names) || len(slices.Compact(slices.Clone(names))) != len(names) {
		t.Errorf("names %q, want sorted and unique", names)
	}
	for _, want := range []string{"afluem_database_max_connections", "afluem_queue_messages", "afluem_http_request_duration_seconds", "afluem_delivery_events_ingested_total"} {
		if !slices.Contains(names, want) {
			t.Errorf("MetricNames lacks %s", want)
		}
	}
	for _, n := range names {
		if !strings.HasPrefix(n, "afluem_") {
			t.Errorf("%s is not named afluem_*", n)
		}
	}
}

// listening is a log handler that sends the address of each "listening"
// record.
type listening struct{ addrs chan string }

func (l *listening) Enabled(context.Context, slog.Level) bool { return true }

func (l *listening) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "listening" {
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "addr" {
				select {
				case l.addrs <- a.Value.String():
				default:
				}
			}
			return true
		})
	}
	return nil
}

func (l *listening) WithAttrs([]slog.Attr) slog.Handler { return l }

func (l *listening) WithGroup(string) slog.Handler { return l }
