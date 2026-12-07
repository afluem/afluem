package tlsrpt_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/tlsrpt"
)

func received(org, id string, domains ...string) tlsrpt.Report {
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	r := tlsrpt.Report{
		OrganizationName: org, ContactInfo: "tlsrpt@" + org, ReportID: id,
		DateRange: tlsrpt.DateRange{Start: start, End: start.Add(24*time.Hour - time.Second)},
	}
	for _, d := range domains {
		r.Policies = append(r.Policies, tlsrpt.PolicyResult{
			Policy:  tlsrpt.Policy{Type: "sts", Domain: d, MXHost: []string{"mail.example.com"}},
			Summary: tlsrpt.Summary{Successful: 90, Failed: 3},
			FailureDetails: []tlsrpt.Failure{{
				ResultType: "certificate-expired", SendingMTAIP: "198.51.100.4", ReceivingMXHostname: "mail.example.com",
				FailedSessionCount: 3, FailureReasonCode: "X509_V_ERR_CERT_HAS_EXPIRED",
			}},
		})
	}
	return r
}

func TestParseReadsTheReportOfAMessage(t *testing.T) {
	r := received("google.com", "2026-12-02T00:00:00Z_mail.example.com", "mail.example.com")
	body, err := tlsrpt.Gzip(r)
	if err != nil {
		t.Fatal(err)
	}
	msg := tlsrpt.Message(r, "mail.example.com", "noreply@google.com", []string{"tlsrpt@mail.example.com"}, body, time.Now())
	got, err := tlsrpt.Parse(bytes.NewReader(msg))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ReportID != r.ReportID || got[0].Policies[0].Summary.Failed != 3 ||
		got[0].Policies[0].FailureDetails[0].FailureReasonCode != "X509_V_ERR_CERT_HAS_EXPIRED" || !got[0].DateRange.Start.Equal(r.DateRange.Start) {
		t.Fatalf("parsed %+v", got)
	}

	plain := "From: a@example.net\r\nContent-Type: application/tlsrpt+json\r\n\r\n" +
		`{"organization-name":"example.net","date-range":{"start-datetime":"2026-12-02T00:00:00Z","end-datetime":"2026-12-02T23:59:59Z"},"report-id":"r1","policies":[{"policy":{"policy-type":"no-policy-found","policy-domain":"mail.example.com"},"summary":{"total-successful-session-count":4,"total-failure-session-count":0}}]}`
	if got, err := tlsrpt.Parse(strings.NewReader(plain)); err != nil || len(got) != 1 || got[0].Policies[0].Policy.Type != "no-policy-found" {
		t.Fatalf("a JSON body: %+v %v", got, err)
	}

	for name, msg := range map[string]string{
		"no report":         "From: a@example.net\r\nSubject: hi\r\n\r\nhello\r\n",
		"no report id":      "From: a@example.net\r\nContent-Type: application/json\r\n\r\n" + `{"organization-name":"x","date-range":{"start-datetime":"2026-12-02T00:00:00Z","end-datetime":"2026-12-02T23:59:59Z"}}`,
		"bad JSON":          "From: a@example.net\r\nContent-Type: application/json\r\n\r\n{\"organization-name\":",
		"negative sessions": "From: a@example.net\r\nContent-Type: application/json\r\n\r\n" + `{"organization-name":"x","report-id":"r","date-range":{"start-datetime":"2026-12-02T00:00:00Z","end-datetime":"2026-12-02T23:59:59Z"},"policies":[{"policy":{"policy-type":"sts","policy-domain":"mail.example.com"},"summary":{"total-successful-session-count":-1,"total-failure-session-count":0}}]}`,
	} {
		if got, err := tlsrpt.Parse(strings.NewReader(msg)); err == nil {
			t.Errorf("%s: parsed %+v", name, got)
		}
	}
	if _, err := tlsrpt.Parse(strings.NewReader("From: a@example.net\r\n\r\nhello\r\n")); !errors.Is(err, tlsrpt.ErrNoReport) {
		t.Errorf("a message without a report: %v, want ErrNoReport", err)
	}
}

func TestParseRefusesAReportOverTheLimit(t *testing.T) {
	var big bytes.Buffer
	z := gzip.NewWriter(&big)
	_, _ = z.Write([]byte(`{"organization-name":"x","pad":"`))
	_, _ = z.Write(bytes.Repeat([]byte("a"), tlsrpt.MaxReportBytes))
	_, _ = z.Write([]byte(`"}`))
	_ = z.Close()
	r := received("x", "r")
	msg := tlsrpt.Message(r, "mail.example.com", "a@x", []string{"tlsrpt@mail.example.com"}, big.Bytes(), time.Now())
	if _, err := tlsrpt.Parse(bytes.NewReader(msg)); err == nil || !strings.Contains(err.Error(), "over") {
		t.Fatalf("a report that inflates past the limit: %v", err)
	}
}

func TestStoreKeepsOnlyTheInstanceInbound(t *testing.T) {
	pool := connectiontest.Database(t)
	known := func(_ context.Context, d string) (bool, error) { return d == "example.com", nil }
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	reports := []tlsrpt.Report{
		received("google.com", "g-1", "MAIL.example.com.", "bounce.example.com", "example.com"),
		received("google.com", "g-1", "mail.example.com"),
		received("yahoo.com", "y-1", "bounce.example.org", "other.example"),
	}
	n, err := tlsrpt.Store(t.Context(), pool, "mail.example.com", known, reports, now)
	if err != nil || n != 1 {
		t.Fatalf("stored %d, %v; want the first report only", n, err)
	}
	rows, err := pool.Query(t.Context(), `SELECT p.policy_domain, p.successful, p.failed, p.failures->0->>'result-type' FROM tlsrpt_received_policies p JOIN tlsrpt_received r ON r.id = p.report_id ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var d, result string
		var ok, failed int64
		if err := rows.Scan(&d, &ok, &failed, &result); err != nil {
			t.Fatal(err)
		}
		if ok != 90 || failed != 3 || result != "certificate-expired" {
			t.Errorf("%s: %d %d %s", d, ok, failed, result)
		}
		got = append(got, d)
	}
	if strings.Join(got, " ") != "bounce.example.com mail.example.com" {
		t.Fatalf("policies stored for %v", got)
	}
	if _, err := tlsrpt.Store(t.Context(), pool, "mail.example.com", func(context.Context, string) (bool, error) {
		return false, errors.New("database unavailable")
	}, []tlsrpt.Report{received("x.example", "x-1", "bounce.example.com")}, now); err == nil {
		t.Fatal("a failed lookup stored the report")
	}
}

func FuzzParse(f *testing.F) {
	r := received("google.com", "g-1", "mail.example.com")
	body, _ := tlsrpt.Gzip(r)
	f.Add(tlsrpt.Message(r, "mail.example.com", "a@google.com", []string{"tlsrpt@mail.example.com"}, body, time.Unix(0, 0)))
	f.Add([]byte("Content-Type: application/json\r\n\r\n{\"organization-name\":\"x\",\"report-id\":\"r\"}"))
	f.Fuzz(func(t *testing.T, msg []byte) {
		reports, err := tlsrpt.Parse(bytes.NewReader(msg))
		if err != nil {
			return
		}
		for _, r := range reports {
			if r.OrganizationName == "" || r.ReportID == "" || len(r.Policies) > tlsrpt.MaxPolicies {
				t.Fatalf("Parse accepted %+v", r)
			}
			for _, p := range r.Policies {
				if p.Summary.Successful < 0 || p.Summary.Failed < 0 || len(p.FailureDetails) > tlsrpt.MaxFailures {
					t.Fatalf("Parse accepted %+v", p)
				}
			}
		}
	})
}

func TestTheHostnameRecordSendsReportsToTheAddress(t *testing.T) {
	recs := mtasts.Records(mtasts.ModeTesting, "mail.example.com")
	last := recs[len(recs)-1]
	mailto, https, ok := tlsrpt.RUA([]string{last.Value})
	if last.Type != "TXT" || last.Host != "_smtp._tls.mail.example.com" || !ok || len(https) != 0 ||
		len(mailto) != 1 || mailto[0] != port.TLSReportAddress("mail.example.com") {
		t.Fatalf("record %+v reads as %v %v %v", last, mailto, https, ok)
	}
}
