package tlsrpt_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/mtasts/ststest"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/retention"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/tlsrpt"
)

func TestRUA(t *testing.T) {
	for _, c := range []struct {
		records       []string
		mailto, https []string
		ok            bool
	}{
		{[]string{"v=TLSRPTv1; rua=mailto:tlsrpt@example.org"}, []string{"tlsrpt@example.org"}, nil, true},
		{[]string{"v=spf1 -all", "v=TLSRPTv1;rua=mailto:a@example.org,https://reports.example.org/v1/tlsrpt"}, []string{"a@example.org"}, []string{"https://reports.example.org/v1/tlsrpt"}, true},
		{[]string{"v=TLSRPTv1; rua=http://reports.example.org/, ftp://x"}, nil, nil, false},
		{[]string{"v=TLSRPTv1; rua=mailto:a@example.org", "v=TLSRPTv1; rua=mailto:b@example.org"}, nil, nil, false},
		{[]string{"v=TLSRPTv1;"}, nil, nil, false},
		{[]string{"v=TLSRPTv2; rua=mailto:a@example.org"}, nil, nil, false},
		{nil, nil, nil, false},
	} {
		mailto, https, ok := tlsrpt.RUA(c.records)
		if !slices.Equal(mailto, c.mailto) || !slices.Equal(https, c.https) || ok != c.ok {
			t.Errorf("%q: %v %v %v", c.records, mailto, https, ok)
		}
	}
}

var day = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

var cached = store.MtaStsPolicy{Domain: "example.org", PolicyID: "p1", Mode: "enforce", Mx: []string{"*.example.org"}, MaxAgeSeconds: 86400}

func TestBuild(t *testing.T) {
	rows := []store.ListTLSResultsRow{
		{PolicyType: "no-policy-found", Result: "", Sessions: 3},
		{PolicyType: "no-policy-found", Result: "starttls-not-supported", SendingIp: "203.0.113.10", MxHost: "mxa.example.org", Sessions: 2},
		{PolicyType: "sts", PolicyID: "gone", Result: "", Sessions: 1},
		{PolicyType: "sts", PolicyID: "p1", Result: "", Sessions: 40},
		{PolicyType: "sts", PolicyID: "p1", Result: "certificate-expired", SendingIp: "203.0.113.10", MxHost: "mxa.example.org", Sessions: 4},
		{PolicyType: "sts", PolicyID: "p1", Result: "certificate-expired", SendingIp: "203.0.113.11", MxHost: "mxa.example.org", Sessions: 1},
	}
	r := tlsrpt.Build(day, "example.org", "mail.example.com", "tlsrpt@example.com", rows, func(id string) (store.MtaStsPolicy, bool) { return cached, id == "p1" })
	got, _ := json.Marshal(r)
	want := `{"organization-name":"mail.example.com","date-range":{"start-datetime":"2026-12-01T00:00:00Z","end-datetime":"2026-12-01T23:59:59Z"},` +
		`"contact-info":"tlsrpt@example.com","report-id":"2026-12-01_example.org@mail.example.com","policies":[` +
		`{"policy":{"policy-type":"no-policy-found","policy-domain":"example.org"},"summary":{"total-successful-session-count":3,"total-failure-session-count":2},` +
		`"failure-details":[{"result-type":"starttls-not-supported","sending-mta-ip":"203.0.113.10","receiving-mx-hostname":"mxa.example.org","failed-session-count":2}]},` +
		`{"policy":{"policy-type":"sts","policy-domain":"example.org"},"summary":{"total-successful-session-count":1,"total-failure-session-count":0}},` +
		`{"policy":{"policy-type":"sts","policy-string":["version: STSv1","mode: enforce","mx: *.example.org","max_age: 86400"],"policy-domain":"example.org","mx-host":["*.example.org"]},` +
		`"summary":{"total-successful-session-count":40,"total-failure-session-count":5},"failure-details":[` +
		`{"result-type":"certificate-expired","sending-mta-ip":"203.0.113.10","receiving-mx-hostname":"mxa.example.org","failed-session-count":4},` +
		`{"result-type":"certificate-expired","sending-mta-ip":"203.0.113.11","receiving-mx-hostname":"mxa.example.org","failed-session-count":1}]}]}`
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func readReport(t *testing.T, gz []byte) tlsrpt.Report {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	var r tlsrpt.Report
	if err := json.NewDecoder(z).Decode(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

func attachment(t *testing.T, raw []byte) (*mail.Message, []byte, string) {
	t.Helper()
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	media, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || media != "multipart/report" || params["report-type"] != "tlsrpt" {
		t.Fatalf("content type %q %v", m.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(m.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			t.Fatal("no application/tlsrpt+gzip part")
		}
		if err != nil {
			t.Fatal(err)
		}
		if media, params, _ := mime.ParseMediaType(p.Header.Get("Content-Type")); media == "application/tlsrpt+gzip" {
			enc, _ := io.ReadAll(p)
			gz, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(enc), "\r\n", ""))
			if err != nil {
				t.Fatal(err)
			}
			return m, gz, params["name"]
		}
	}
}

func TestMessage(t *testing.T) {
	r := tlsrpt.Build(day, "example.org", "mail.example.com", "tlsrpt@example.com", []store.ListTLSResultsRow{{PolicyType: "no-policy-found", Sessions: 1}}, nil)
	body, err := tlsrpt.Gzip(r)
	if err != nil {
		t.Fatal(err)
	}
	raw := tlsrpt.Message(r, "example.org", "tlsrpt@example.com", []string{"a@example.org", "b@example.org"}, bytes.Repeat(body, 1), day.Add(26*time.Hour))
	m, gz, name := attachment(t, raw)
	h := m.Header
	if h.Get("From") != "tlsrpt@example.com" || h.Get("To") != "a@example.org, b@example.org" || h.Get("TLS-Report-Domain") != "example.org" ||
		h.Get("TLS-Report-Submitter") != "mail.example.com" ||
		h.Get("Subject") != "Report Domain: example.org Submitter: mail.example.com Report-ID: <2026-12-01_example.org@mail.example.com>" {
		t.Errorf("header %v", h)
	}
	if name != "mail.example.com!example.org!1796083200!1796169599.json.gz" {
		t.Errorf("file name %s", name)
	}
	if got := readReport(t, gz); got.ReportID != r.ReportID || got.Policies[0].Summary.Successful != 1 {
		t.Errorf("attached report %+v", got)
	}
}

type txt map[string][]string

func (d txt) LookupTXT(_ context.Context, name string) ([]string, error) {
	if name == "_smtp._tls.broken.example" {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
	}
	if v, ok := d[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

type fakeQueue struct {
	mu   sync.Mutex
	got  []queue.Message
	fail error
}

func (q *fakeQueue) Enqueue(_ context.Context, m queue.Message) ([]queue.Queued, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.fail != nil {
		return nil, q.fail
	}
	q.got = append(q.got, m)
	return nil, nil
}

func TestReporter(t *testing.T) {
	pool := connectiontest.Database(t)
	roots, cert := ststest.Certificate(t, "reports.example.net")
	var mu sync.Mutex
	var posted [][]byte
	var kinds []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/down" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		posted, kinds = append(posted, body), append(kinds, r.Method+" "+r.Header.Get("Content-Type"))
	}))
	srv.TLS = cert
	srv.StartTLS()
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}}

	yesterday, today := day, day.Add(24*time.Hour)
	add := func(d time.Time, domain, typ, id, result string, n int) {
		t.Helper()
		for range n {
			if err := store.New(pool).AddTLSResult(t.Context(), store.AddTLSResultParams{
				Day: pgDate(d), Domain: domain, PolicyType: typ, PolicyID: id, Result: result,
				SendingIp: map[bool]string{true: "203.0.113.10"}[result != ""], MxHost: map[bool]string{true: "mx." + domain}[result != ""], Sessions: 1,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	add(yesterday, "example.org", "sts", "p1", "", 3)
	add(yesterday, "example.org", "sts", "p1", "certificate-expired", 2)
	add(yesterday, "example.net", "no-policy-found", "", "", 1)
	add(yesterday, "both.example", "no-policy-found", "", "starttls-not-supported", 1)
	add(yesterday, "silent.example", "no-policy-found", "", "", 1)
	add(yesterday, "broken.example", "no-policy-found", "", "", 1)
	add(yesterday, "down.example", "no-policy-found", "", "", 1)
	add(yesterday, "partial.example", "no-policy-found", "", "", 1)
	add(today, "example.org", "sts", "p1", "", 1)
	if err := store.New(pool).PutMTASTSPolicy(t.Context(), store.PutMTASTSPolicyParams{
		Domain: "example.org", PolicyID: "p1", Mode: "enforce", Mx: []string{"*.example.org"}, MaxAgeSeconds: 86400,
		FetchedAt: pgTime(yesterday), ExpiresAt: pgTime(yesterday.Add(24 * time.Hour)),
	}); err != nil {
		t.Fatal(err)
	}

	q := &fakeQueue{}
	now := today.Add(time.Hour)
	r := &tlsrpt.Reporter{
		Pool: pool, Enqueuer: q, Client: client, Hostname: "mail.example.com", From: "tlsrpt@example.com", Batch: 100,
		Now: func() time.Time { return now }, Log: slog.New(slog.DiscardHandler),
		Resolver: txt{
			"_smtp._tls.example.org":     {"v=TLSRPTv1; rua=mailto:tlsrpt@example.org"},
			"_smtp._tls.example.net":     {"v=TLSRPTv1; rua=https://reports.example.net/v1"},
			"_smtp._tls.both.example":    {"v=TLSRPTv1; rua=mailto:a@both.example,https://reports.example.net/v1"},
			"_smtp._tls.down.example":    {"v=TLSRPTv1; rua=https://reports.example.net/down"},
			"_smtp._tls.partial.example": {"v=TLSRPTv1; rua=https://reports.example.net/down,https://reports.example.net/v1"},
		},
	}
	n, err := r.Once(t.Context())
	if err != nil || n != 7 {
		t.Fatalf("claimed %d %v, want the 7 domains of the day that ended", n, err)
	}

	statuses := map[string]string{}
	rows, _ := pool.Query(t.Context(), `SELECT domain, status, detail FROM tlsrpt_reports WHERE day = $1`, yesterday)
	for rows.Next() {
		var d, s, detail string
		_ = rows.Scan(&d, &s, &detail)
		statuses[d] = s
		if (d == "down.example" || d == "partial.example") && !strings.Contains(detail, "https://reports.example.net/down: answered 503") {
			t.Errorf("down.example detail %q", detail)
		}
	}
	rows.Close()
	want := map[string]string{"example.org": "sent", "example.net": "sent", "both.example": "sent", "silent.example": "no_rua", "broken.example": "retry", "down.example": "retry", "partial.example": "sent"}
	for d, s := range want {
		if statuses[d] != s {
			t.Errorf("%s: %q, want %q", d, statuses[d], s)
		}
	}

	if len(q.got) != 2 {
		t.Fatalf("%d emails, want example.org and both.example", len(q.got))
	}
	m := q.got[1]
	if !slices.Equal(q.got[0].To, []string{"a@both.example"}) || !slices.Equal(m.To, []string{"tlsrpt@example.org"}) || m.Origin.Type != "account" || m.Origin.ID != "tlsrpt" {
		t.Errorf("email %v %+v", m.To, m.Origin)
	}
	_, gz, _ := attachment(t, m.Raw)
	rep := readReport(t, gz)
	if rep.ContactInfo != "tlsrpt@example.com" || len(rep.Policies) != 1 || rep.Policies[0].Summary != (tlsrpt.Summary{Successful: 3, Failed: 2}) ||
		len(rep.Policies[0].Policy.String) != 4 {
		t.Errorf("example.org report %+v", rep)
	}
	mu.Lock()
	if len(posted) != 3 || kinds[0] != "POST application/tlsrpt+gzip" {
		t.Errorf("posted %d %v", len(posted), kinds)
	} else if got := readReport(t, posted[0]); len(got.Policies) != 1 || got.Policies[0].Policy.Type != "no-policy-found" {
		t.Errorf("posted report %+v", got)
	}
	mu.Unlock()

	var left []string
	rows, _ = pool.Query(t.Context(), `SELECT DISTINCT domain || ' ' || day::text FROM tlsrpt_results ORDER BY 1`)
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		left = append(left, s)
	}
	rows.Close()
	if !slices.Equal(left, []string{"broken.example 2026-12-01", "down.example 2026-12-01", "example.org 2026-12-02"}) {
		t.Errorf("counts left %v, want today's and those of the reports to try again", left)
	}
	if n, err := r.Once(t.Context()); err != nil || n != 0 {
		t.Errorf("a second pass claimed %d %v", n, err)
	}

	if _, err := pool.Exec(t.Context(), `DELETE FROM tlsrpt_results`); err != nil {
		t.Fatal(err)
	}
	add(yesterday, "late.example", "no-policy-found", "", "", 1)
	if _, err := pool.Exec(t.Context(), `UPDATE tlsrpt_reports SET day = day - 40, status = 'failed', next_attempt_at = NULL`); err != nil {
		t.Fatal(err)
	}
	q.fail = errors.New("not a sending domain")
	r.Resolver = txt{"_smtp._tls.late.example": {"v=TLSRPTv1; rua=mailto:a@late.example"}}
	if n, err := r.Once(t.Context()); err != nil || n != 1 {
		t.Fatalf("late: %d %v", n, err)
	}
	keep := &retention.Retention{Pool: pool, Now: time.Now}
	if _, err := keep.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	var kept int
	_ = pool.QueryRow(t.Context(), `SELECT count(*) FROM tlsrpt_reports`).Scan(&kept)
	var detail string
	_ = pool.QueryRow(t.Context(), `SELECT status || ': ' || detail FROM tlsrpt_reports WHERE domain = 'late.example'`).Scan(&detail)
	if kept != 1 || detail != "retry: queue the email: not a sending domain" {
		t.Errorf("%d reports kept, late.example %q", kept, detail)
	}
}

func pgDate(t time.Time) pgtype.Date        { return pgtype.Date{Time: t, Valid: true} }
func pgTime(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func TestReporterTriesAgain(t *testing.T) {
	pool := connectiontest.Database(t)
	var mu sync.Mutex
	up := false
	posts := 0
	roots, cert := ststest.Certificate(t, "flaky.example", "dead.example")
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		posts++
		if !up {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	srv.TLS = cert
	srv.StartTLS()
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}}
	for _, d := range []string{"flaky.example", "dead.example"} {
		if err := store.New(pool).AddTLSResult(t.Context(), store.AddTLSResultParams{Day: pgDate(day), Domain: d, PolicyType: "no-policy-found", Sessions: 1}); err != nil {
			t.Fatal(err)
		}
	}
	now := day.Add(25 * time.Hour)
	r := &tlsrpt.Reporter{
		Pool: pool, Client: client, Hostname: "mail.example.com", From: "tlsrpt@example.com", Batch: 100,
		Now: func() time.Time { return now }, Log: slog.New(slog.DiscardHandler),
		Resolver: txt{
			"_smtp._tls.flaky.example": {"v=TLSRPTv1; rua=https://flaky.example/r"},
			"_smtp._tls.dead.example":  {"v=TLSRPTv1; rua=https://dead.example/r"},
		},
	}
	state := func(domain string) string {
		t.Helper()
		var s string
		var attempts int
		var next *time.Time
		var counts int
		if err := pool.QueryRow(t.Context(), `SELECT status, attempts, next_attempt_at, (SELECT count(*) FROM tlsrpt_results WHERE domain = $1) FROM tlsrpt_reports WHERE domain = $1`, domain).Scan(&s, &attempts, &next, &counts); err != nil {
			t.Fatal(err)
		}
		out := fmt.Sprintf("%s %d %d", s, attempts, counts)
		if next != nil {
			out += " +" + next.Sub(now).String()
		}
		return out
	}
	once := func(want int) {
		t.Helper()
		if n, err := r.Once(t.Context()); err != nil || n != want {
			t.Fatalf("claimed %d %v, want %d", n, err, want)
		}
	}

	once(2)
	if got := state("flaky.example"); got != "retry 1 1 +1h0m0s" {
		t.Fatalf("after the first try: %s", got)
	}
	now = now.Add(59 * time.Minute)
	once(0)
	now = now.Add(time.Minute)
	once(2)
	if got := state("dead.example"); got != "retry 2 1 +2h0m0s" {
		t.Fatalf("after the second try: %s", got)
	}

	mu.Lock()
	up = true
	mu.Unlock()
	now = now.Add(2 * time.Hour)
	once(2)
	if got := state("flaky.example"); got != "sent 3 0" {
		t.Errorf("once the endpoint answers: %s", got)
	}
	if got := state("dead.example"); got != "sent 3 0" {
		t.Errorf("dead.example: %s", got)
	}

	mu.Lock()
	up = false
	mu.Unlock()
	if _, err := pool.Exec(t.Context(), `UPDATE tlsrpt_reports SET status = 'retry', attempts = 4, next_attempt_at = $1 WHERE domain = 'dead.example'`, now); err != nil {
		t.Fatal(err)
	}
	if err := store.New(pool).AddTLSResult(t.Context(), store.AddTLSResultParams{Day: pgDate(day), Domain: "dead.example", PolicyType: "no-policy-found", Sessions: 1}); err != nil {
		t.Fatal(err)
	}
	once(1)
	if got := state("dead.example"); got != "failed 5 0" {
		t.Errorf("after the last try: %s", got)
	}

	if _, err := pool.Exec(t.Context(), `UPDATE tlsrpt_reports SET status = 'sending', claimed_at = now() - interval '14 minutes' WHERE domain = 'flaky.example'`); err != nil {
		t.Fatal(err)
	}
	once(0)
	now = now.Add(2 * time.Minute)
	if _, err := pool.Exec(t.Context(), `UPDATE tlsrpt_reports SET claimed_at = claimed_at - interval '2 minutes' WHERE domain = 'flaky.example'`); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	up = true
	mu.Unlock()
	once(1)
	if got := state("flaky.example"); got != "sent 4 0" {
		t.Errorf("a report left in sending: %s", got)
	}
}
