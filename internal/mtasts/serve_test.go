package mtasts_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/mtasts/ststest"
)

func policyServer() *mtasts.Server {
	return &mtasts.Server{
		Hostname: "mx.afluem.example",
		Mode:     func(context.Context) (mtasts.Mode, error) { return mtasts.ModeTesting, nil },
		Known: func(_ context.Context, domain string) (bool, error) {
			switch domain {
			case "example.com":
				return true, nil
			case "down.example":
				return false, errors.New("database unavailable")
			}
			return false, nil
		},
	}
}

func TestServedPolicyParses(t *testing.T) {
	text := mtasts.PolicyText(mtasts.ModeTesting, "MX.Afluem.example")
	p, err := mtasts.ParsePolicy("x", text)
	if err != nil {
		t.Fatalf("ParsePolicy(%q): %v", text, err)
	}
	if p.Mode != mtasts.ModeTesting || len(p.MX) != 1 || p.MX[0] != "mx.afluem.example" || p.MaxAge != mtasts.ServedMaxAge || !p.Matches("mx.afluem.example") {
		t.Errorf("served policy %+v, want testing with mx.afluem.example for a week", p)
	}
	if mtasts.PolicyID(text) == mtasts.PolicyID(mtasts.PolicyText(mtasts.ModeEnforce, "mx.afluem.example")) {
		t.Error("the id does not change with the mode")
	}
	if id := mtasts.PolicyID(text); len(id) != 20 {
		t.Errorf("id %q, want 20 characters, within the 32 of RFC 8461", id)
	}
	if _, ok := mtasts.RecordID([]string{"v=STSv1; id=" + mtasts.PolicyID(text)}); !ok {
		t.Error("the id is not valid in a v=STSv1 record")
	}
}

func TestServerAnswersItsOwnNames(t *testing.T) {
	s := policyServer()
	for _, tc := range []struct {
		method, host, path string
		want               int
	}{
		{http.MethodGet, "mta-sts.mx.afluem.example", mtasts.PolicyPath, http.StatusOK},
		{http.MethodGet, "MTA-STS.mx.afluem.example.:443", mtasts.PolicyPath, http.StatusOK},
		{http.MethodHead, "mta-sts.bounce.example.com", mtasts.PolicyPath, http.StatusOK},
		{http.MethodGet, "mta-sts.bounce.example.org", mtasts.PolicyPath, http.StatusNotFound},
		{http.MethodGet, "mta-sts.example.com", mtasts.PolicyPath, http.StatusNotFound},
		{http.MethodGet, "mx.afluem.example", mtasts.PolicyPath, http.StatusNotFound},
		{http.MethodGet, "mta-sts.bounce.", mtasts.PolicyPath, http.StatusNotFound},
		{http.MethodGet, "mta-sts.mx.afluem.example", "/", http.StatusNotFound},
		{http.MethodPost, "mta-sts.mx.afluem.example", mtasts.PolicyPath, http.StatusNotFound},
		{http.MethodGet, "mta-sts.bounce.down.example", mtasts.PolicyPath, http.StatusServiceUnavailable},
	} {
		r := httptest.NewRequest(tc.method, "https://"+tc.host+tc.path, nil)
		r.Host = tc.host
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s%s = %d, want %d", tc.method, tc.host, tc.path, w.Code, tc.want)
		}
		if tc.want == http.StatusOK && w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("%s %s: Content-Type %q, want text/plain as RFC 8461 section 3.2 requires", tc.method, tc.host, w.Header().Get("Content-Type"))
		}
		if tc.method == http.MethodGet && tc.want == http.StatusOK && w.Body.String() != mtasts.PolicyText(mtasts.ModeTesting, "mx.afluem.example") {
			t.Errorf("GET %s body %q", tc.host, w.Body.String())
		}
	}
}

func TestAllowedNamesForCertificates(t *testing.T) {
	s := policyServer()
	for host, want := range map[string]bool{
		"mta-sts.mx.afluem.example":      true,
		"mta-sts.bounce.example.com":     true,
		"mta-sts.bounce.example.org":     false,
		"mx.afluem.example":              false,
		"bounce.example.com":             false,
		"mta-sts.sub.bounce.example.com": false,
	} {
		got, err := s.Allowed(t.Context(), host)
		if err != nil || got != want {
			t.Errorf("Allowed(%q) = %v, %v; want %v", host, got, err, want)
		}
	}
	s.Known = nil
	if ok, err := s.Allowed(t.Context(), "mta-sts.bounce.example.com"); ok || err != nil {
		t.Errorf("Allowed without Known = %v, %v; want no bounce name", ok, err)
	}
}

func TestServeOverTLS(t *testing.T) {
	roots, tc := ststest.Certificate(t, "mta-sts.mx.afluem.example")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- policyServer().Serve(ctx, l, tc) }()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, l.Addr().String())
		},
	}}
	resp, err := client.Get("https://mta-sts.mx.afluem.example" + mtasts.PolicyPath)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != mtasts.PolicyText(mtasts.ModeTesting, "mx.afluem.example") {
		t.Errorf("GET over TLS = %d %q", resp.StatusCode, body)
	}
	old := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}, //nolint:gosec // G402: checks that the server refuses TLS 1.1
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, l.Addr().String())
		},
	}}
	if resp, err := old.Get("https://mta-sts.mx.afluem.example" + mtasts.PolicyPath); err == nil {
		_ = resp.Body.Close()
		t.Error("a TLS 1.1 client fetched the policy")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve after ctx ended: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after ctx ended")
	}
}

func TestRecordsLeadSendersToThePolicy(t *testing.T) {
	recs := mtasts.Records(mtasts.ModeTesting, "MX.Afluem.example.")
	if len(recs) != 4 {
		t.Fatalf("records %+v", recs)
	}
	if recs[0] != (mtasts.Record{Type: "MX", Host: "mx.afluem.example", Value: "10 mx.afluem.example"}) ||
		recs[1] != (mtasts.Record{Type: "CNAME", Host: "mta-sts.mx.afluem.example", Value: "mx.afluem.example"}) {
		t.Errorf("records %+v", recs[:2])
	}
	id, ok := mtasts.RecordID([]string{recs[2].Value})
	if recs[2].Type != "TXT" || recs[2].Host != "_mta-sts.mx.afluem.example" || !ok ||
		id != mtasts.PolicyID(mtasts.PolicyText(mtasts.ModeTesting, "mx.afluem.example")) {
		t.Errorf("the _mta-sts record %+v does not carry the served policy's id", recs[2])
	}
	if enforce := mtasts.Records(mtasts.ModeEnforce, "mx.afluem.example"); enforce[2].Value == recs[2].Value {
		t.Error("the id stays the same when the mode changes")
	}
}

func TestServerWithoutItsModeAnswers503(t *testing.T) {
	s := policyServer()
	s.Mode = func(context.Context) (mtasts.Mode, error) { return "", errors.New("database unavailable") }
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "https://mta-sts.mx.afluem.example"+mtasts.PolicyPath, nil)
	s.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET without the mode = %d, want 503 so senders keep their cached policy", w.Code)
	}
}
