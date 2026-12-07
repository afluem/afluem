package httpapi

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/tlsrpt"
)

func TestTlsReports(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	report := func(org, id string, start time.Time, policies ...tlsrpt.PolicyResult) tlsrpt.Report {
		return tlsrpt.Report{OrganizationName: org, ContactInfo: "tlsrpt@" + org, ReportID: id,
			DateRange: tlsrpt.DateRange{Start: start, End: start.Add(24*time.Hour - time.Second)}, Policies: policies}
	}
	ok := tlsrpt.PolicyResult{Policy: tlsrpt.Policy{Type: "sts", Domain: "mail.example.com"}, Summary: tlsrpt.Summary{Successful: 50}}
	failing := tlsrpt.PolicyResult{
		Policy: tlsrpt.Policy{Type: "sts", Domain: "bounce.example.com"}, Summary: tlsrpt.Summary{Successful: 7, Failed: 2},
		FailureDetails: []tlsrpt.Failure{{ResultType: "certificate-expired", SendingMTAIP: "198.51.100.4", ReceivingMXHostname: "mail.example.com", FailedSessionCount: 2}},
	}
	reports := []tlsrpt.Report{
		report("google.com", "g-1", day.Add(-48*time.Hour), ok, failing),
		report("microsoft.com", "m-1", day.Add(-24*time.Hour), ok),
		report("yahoo.com", "y-old", day.Add(-20*24*time.Hour), ok),
	}
	if n, err := tlsrpt.Store(t.Context(), pool, "mail.example.com", domains.Known(pool), reports, day); err != nil || n != 3 {
		t.Fatalf("stored %d, %v", n, err)
	}
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com"}), pool: pool}

	var list TlsReportList
	a.do(http.MethodGet, "/v1/tlsrpt/reports", "", http.StatusOK, &list)
	if list.Window != DmarcWindowN7d || len(list.Data) != 2 || list.Data[0].ReportId != "m-1" || list.Data[1].ReportId != "g-1" {
		t.Fatalf("7d %+v", list)
	}
	g := list.Data[1]
	if g.OrgName != "google.com" || g.Contact == nil || *g.Contact != "tlsrpt@google.com" || len(g.Policies) != 2 || !g.Begin.Equal(day.Add(-48*time.Hour)) {
		t.Fatalf("g-1 %+v", g)
	}
	b := g.Policies[0]
	if b.PolicyDomain != "bounce.example.com" || b.PolicyType != "sts" || b.Successful != 7 || b.Failed != 2 || len(b.Failures) != 1 ||
		b.Failures[0].ResultType != "certificate-expired" || b.Failures[0].SendingMtaIp == nil || *b.Failures[0].SendingMtaIp != "198.51.100.4" ||
		b.Failures[0].ReceivingIp != nil || b.Failures[0].FailedSessionCount != 2 {
		t.Fatalf("bounce policy %+v", b)
	}
	if m := list.Data[0].Policies[0]; m.Failures == nil || len(m.Failures) != 0 {
		t.Fatalf("a policy without failures answers %+v", m)
	}

	a.do(http.MethodGet, "/v1/tlsrpt/reports?window=30d&limit=1", "", http.StatusOK, &list)
	if list.Window != DmarcWindowN30d || len(list.Data) != 1 || list.Data[0].ReportId != "m-1" || !list.HasMore || list.NextCursor == nil {
		t.Fatalf("30d, limit 1 %+v", list)
	}
	list = TlsReportList{}
	a.do(http.MethodGet, "/v1/tlsrpt/reports?window=30d", "", http.StatusOK, &list)
	if len(list.Data) != 3 || list.HasMore || list.NextCursor != nil {
		t.Fatalf("30d %+v", list)
	}
	for _, q := range []string{"window=1d", "limit=0", "limit=101", "cursor=nope"} {
		a.do(http.MethodGet, "/v1/tlsrpt/reports?"+q, "", http.StatusBadRequest, nil)
	}
}
