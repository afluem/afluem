package mtasts_test

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/mtasts/ststest"
)

func TestRecordID(t *testing.T) {
	for _, c := range []struct {
		records []string
		id      string
		ok      bool
	}{
		{[]string{"v=STSv1; id=20261202T1;"}, "20261202T1", true},
		{[]string{"v=STSv1;id=abc"}, "abc", true},
		{[]string{"v=spf1 -all", "v=STSv1; id=abc; ext=1"}, "abc", true},
		{nil, "", false},
		{[]string{"v=STSv1; id=a", "v=STSv1; id=b"}, "", false},
		{[]string{"v=STSv1; id=not-alnum"}, "not-alnum", false},
		{[]string{"v=STSv1; id=" + strings.Repeat("a", 33)}, strings.Repeat("a", 33), false},
		{[]string{"v=STSv1;"}, "", false},
		{[]string{"v=STSv2; id=abc"}, "", false},
	} {
		if id, ok := mtasts.RecordID(c.records); id != c.id || ok != c.ok {
			t.Errorf("%q: %q %v, want %q %v", c.records, id, ok, c.id, c.ok)
		}
	}
}

func TestParsePolicy(t *testing.T) {
	p, err := mtasts.ParsePolicy("x", "version: STSv1\r\nmode: enforce\r\nmx: mx1.example.org\r\nmx: *.mail.example.org\r\nmax_age: 604800\r\n")
	if err != nil || p.ID != "x" || p.Mode != mtasts.ModeEnforce || len(p.MX) != 2 || p.MaxAge != 7*24*time.Hour || !p.Enforced() {
		t.Fatalf("%+v %v", p, err)
	}
	if p, err := mtasts.ParsePolicy("x", "version: STSv1\nmode: none\nmax_age: 0\n"); err != nil || p.Enforced() {
		t.Errorf("mode none: %+v %v", p, err)
	}
	if p, err := mtasts.ParsePolicy("x", "version: STSv1\nmode: testing\nmx: a.example.org\nmax_age: 31557600\n"); err != nil || p.Enforced() {
		t.Errorf("testing at the longest max_age: %+v %v", p, err)
	}
	for name, body := range map[string]string{
		"no version":      "mode: enforce\nmx: a\nmax_age: 1\n",
		"other version":   "version: STSv2\nmode: enforce\nmx: a\nmax_age: 1\n",
		"no mode":         "version: STSv1\nmx: a\nmax_age: 1\n",
		"unknown mode":    "version: STSv1\nmode: strict\nmx: a\nmax_age: 1\n",
		"enforce, no mx":  "version: STSv1\nmode: enforce\nmax_age: 1\n",
		"testing, no mx":  "version: STSv1\nmode: testing\nmax_age: 1\n",
		"no max_age":      "version: STSv1\nmode: enforce\nmx: a\n",
		"max_age too big": "version: STSv1\nmode: enforce\nmx: a\nmax_age: 31557601\n",
		"negative age":    "version: STSv1\nmode: enforce\nmx: a\nmax_age: -1\n",
	} {
		if _, err := mtasts.ParsePolicy("x", body); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestMatches(t *testing.T) {
	p := &mtasts.Policy{MX: []string{"mx1.example.org", "*.Mail.example.org"}}
	for host, want := range map[string]bool{
		"mx1.example.org": true, "MX1.example.org.": true, "a.mail.example.org": true,
		"mail.example.org": false, "a.b.mail.example.org": false, "mx2.example.org": false, "mx1.example.org.evil": false,
	} {
		if got := p.Matches(host); got != want {
			t.Errorf("%s: %v, want %v", host, got, want)
		}
	}
	k := &mtasts.Policy{MX: []string{"key.example.org"}}
	if k.Matches("\u212Aey.example.org") {
		t.Error("a Kelvin sign matches the K of a policy name")
	}
	if (&mtasts.Policy{MX: []string{"\u212Aey.example.org"}}).Matches("key.example.org") {
		t.Error("an ASCII host matches a pattern that only folds to it under Unicode")
	}
	var none *mtasts.Policy
	if none.Enforced() {
		t.Error("a nil policy is enforced")
	}
}

type txt struct {
	mu      sync.Mutex
	records map[string][]string
	err     error
}

func (r *txt) LookupTXT(_ context.Context, name string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	if v, ok := r.records[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (r *txt) set(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = map[string][]string{}
	if id != "" {
		r.records["_mta-sts.example.org"] = []string{"v=STSv1; id=" + id + ";"}
	}
}

type site struct {
	mu      sync.Mutex
	status  int
	kind    string
	body    string
	fetches int
	hosts   []string
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fetches++
	s.hosts = append(s.hosts, r.Host+r.URL.Path)
	if s.status == http.StatusMovedPermanently {
		http.Redirect(w, r, "https://mta-sts.example.org/elsewhere", s.status)
		return
	}
	w.Header().Set("Content-Type", s.kind)
	w.WriteHeader(s.status)
	_, _ = w.Write([]byte(s.body))
}

func (s *site) serve(status int, kind, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.kind, s.body = status, kind, body
}

func (s *site) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetches
}

const enforce = "version: STSv1\nmode: enforce\nmx: mx.example.org\nmax_age: 86400\n"

func TestLookup(t *testing.T) {
	roots, cert := ststest.Certificate(t, "mta-sts.example.org")
	s := &site{}
	srv := httptest.NewUnstartedServer(s)
	srv.TLS = cert
	srv.StartTLS()
	t.Cleanup(srv.Close)
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	now := time.Now()
	r := &txt{}
	p := &mtasts.Policies{Pool: connectiontest.Database(t), Resolver: r, Client: client, Now: func() time.Time { return now }}
	lookup := func() *mtasts.Policy {
		t.Helper()
		got, err := p.Lookup(t.Context(), "Example.org.")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := lookup(); got != nil || s.count() != 0 {
		t.Fatalf("no record: %+v, %d fetches", got, s.count())
	}

	r.set("one")
	s.serve(http.StatusOK, "text/plain; charset=utf-8", enforce)
	if got := lookup(); !got.Enforced() || got.ID != "one" || !got.Matches("mx.example.org") || s.count() != 1 {
		t.Fatalf("first fetch: %+v, %d fetches", got, s.count())
	}
	if s.hosts[0] != "mta-sts.example.org:443/.well-known/mta-sts.txt" {
		t.Errorf("fetched %s", s.hosts[0])
	}
	if got := lookup(); got.ID != "one" || s.count() != 1 {
		t.Fatalf("same id: %+v, %d fetches", got, s.count())
	}

	r.set("two")
	s.serve(http.StatusOK, "text/plain", strings.Replace(enforce, "enforce", "testing", 1))
	if got := lookup(); got.ID != "two" || got.Enforced() || s.count() != 2 {
		t.Fatalf("a new id: %+v, %d fetches", got, s.count())
	}

	for name, serve := range map[string]func(){
		"not found":    func() { s.serve(http.StatusNotFound, "text/plain", enforce) },
		"accepted":     func() { s.serve(http.StatusAccepted, "text/plain", enforce) },
		"redirect":     func() { s.serve(http.StatusMovedPermanently, "", "") },
		"html":         func() { s.serve(http.StatusOK, "text/html", enforce) },
		"too large":    func() { s.serve(http.StatusOK, "text/plain", enforce+strings.Repeat("#\n", mtasts.MaxPolicyBytes)) },
		"not a policy": func() { s.serve(http.StatusOK, "text/plain", "hello") },
	} {
		r.set("three")
		serve()
		before := s.count()
		if got := lookup(); got == nil || got.ID != "two" || s.count() != before+1 {
			t.Errorf("%s keeps the cached policy: %+v", name, got)
		}
	}

	r.set("")
	if got := lookup(); got == nil || got.ID != "two" {
		t.Errorf("a removed record keeps the cached policy: %+v", got)
	}
	r.err = errors.New("timeout")
	if got := lookup(); got == nil || got.ID != "two" {
		t.Errorf("a failed lookup keeps the cached policy: %+v", got)
	}
	r.err = nil

	now = now.Add(24*time.Hour + time.Second)
	if got := lookup(); got != nil {
		t.Errorf("an expired policy without a record: %+v", got)
	}
}
