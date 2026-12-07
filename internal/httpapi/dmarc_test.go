package httpapi

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/dmarc/dmarctest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/secrets"
)

func TestDmarcSourcesAndReports(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	com, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := domains.Add(t.Context(), pool, box, "example.org", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address) SELECT id, 'eni-1', '203.0.113.7' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Hour)
	parse := func(xml string) dmarc.Report {
		t.Helper()
		r, err := dmarc.Parse(strings.NewReader("From: a@b.example\r\nContent-Type: text/xml\r\n\r\n" + xml))
		if err != nil {
			t.Fatal(err)
		}
		return r[0]
	}
	reports := []dmarc.Report{
		parse(dmarctest.XML("google.com", "g-1", "example.com", now.Add(-24*time.Hour),
			dmarctest.Row{IP: "203.0.113.7", HeaderFrom: "example.com", Disposition: "none", DKIM: "pass", SPF: "pass", Count: 40},
			dmarctest.Row{IP: "198.51.100.9", HeaderFrom: "example.com", Disposition: "reject", DKIM: "fail", SPF: "fail", Count: 3})),
		parse(dmarctest.XML("yahoo.com", "y-1", "example.com", now,
			dmarctest.Row{IP: "203.0.113.7", HeaderFrom: "example.com", Disposition: "none", DKIM: "pass", SPF: "fail", Count: 10},
			dmarctest.Row{IP: "198.51.100.9", HeaderFrom: "example.com", Disposition: "quarantine", DKIM: "fail", SPF: "pass", Count: 1})),
		parse(dmarctest.XML("google.com", "g-0", "example.org", now.Add(-20*24*time.Hour),
			dmarctest.Row{IP: "192.0.2.1", HeaderFrom: "example.org", Disposition: "none", DKIM: "pass", SPF: "pass", Count: 7})),
		parse(dmarctest.XML("google.com", "g-2", "organization.example", now,
			dmarctest.Row{IP: "192.0.2.2", HeaderFrom: "example.org", Disposition: "none", DKIM: "pass", SPF: "pass", Count: 5})),
		parse(dmarctest.XML("google.com", "g-3", "elsewhere.example", now,
			dmarctest.Row{IP: "192.0.2.3", HeaderFrom: "elsewhere.example", Disposition: "none", DKIM: "pass", SPF: "pass", Count: 9})),
	}
	n, err := dmarc.Store(t.Context(), pool, reports, now)
	if err != nil || n != 4 {
		t.Fatalf("stored %d: %v", n, err)
	}
	if n, err := dmarc.Store(t.Context(), pool, reports[:1], now); err != nil || n != 0 {
		t.Fatalf("stored again %d: %v", n, err)
	}

	a := &api{t: t, pool: pool, h: New(Deps{Pool: pool, Hostname: "mail.example.com"})}
	var src DmarcSourceList
	a.do(http.MethodGet, "/v1/dmarc/sources", "", http.StatusOK, &src)
	if src.Window != DmarcWindowN7d || len(src.Data) != 3 {
		t.Fatalf("7d sources %+v", src)
	}
	first, second, third := src.Data[0], src.Data[1], src.Data[2]
	if first.Domain != "example.com" || first.DomainId != com.ID.String() || first.SourceIp != "203.0.113.7" || !first.Ours || first.Messages != 50 ||
		first.Passed != 50 || first.DkimPassed != 50 || first.SpfPassed != 40 || first.Reporters != 2 || !first.LastSeenAt.Equal(now) {
		t.Fatalf("ours %+v", first)
	}
	if second.Domain != "example.org" || second.SourceIp != "192.0.2.2" || second.Ours || second.Messages != 5 {
		t.Fatalf("a report found by its header From %+v", second)
	}
	if third.SourceIp != "198.51.100.9" || third.Ours || third.Messages != 4 || third.Passed != 1 || third.DkimPassed != 0 || third.SpfPassed != 1 ||
		third.Quarantined != 1 || third.Rejected != 3 || third.Reporters != 2 {
		t.Fatalf("someone else %+v", third)
	}

	src = DmarcSourceList{}
	a.do(http.MethodGet, "/v1/dmarc/sources?window=30d&domain="+com.ID.String()+"&limit=1", "", http.StatusOK, &src)
	if src.Window != DmarcWindowN30d || len(src.Data) != 1 || src.Data[0].SourceIp != "203.0.113.7" || !src.HasMore || src.NextCursor == nil {
		t.Fatalf("30d, one domain, limit 1 %+v", src)
	}
	var rest DmarcSourceList
	a.do(http.MethodGet, "/v1/dmarc/sources?window=30d&domain="+com.ID.String()+"&limit=100&cursor="+*src.NextCursor, "", http.StatusOK, &rest)
	if len(rest.Data) == 0 || rest.HasMore || rest.NextCursor != nil || rest.Data[0].SourceIp == "203.0.113.7" {
		t.Fatalf("the next page %+v", rest)
	}
	src = DmarcSourceList{}
	a.do(http.MethodGet, "/v1/dmarc/sources?window=30d", "", http.StatusOK, &src)
	if len(src.Data) != 4 {
		t.Fatalf("30d %+v", src.Data)
	}

	var reps DmarcReportList
	a.do(http.MethodGet, "/v1/dmarc/reports", "", http.StatusOK, &reps)
	if len(reps.Data) != 3 || reps.HasMore {
		t.Fatalf("reports %+v", reps.Data)
	}
	var page DmarcReportList
	a.do(http.MethodGet, "/v1/dmarc/reports?limit=2", "", http.StatusOK, &page)
	if len(page.Data) != 2 || !page.HasMore || page.NextCursor == nil {
		t.Fatalf("a page of 2 %+v", page)
	}
	a.do(http.MethodGet, "/v1/dmarc/reports?limit=2&cursor="+*page.NextCursor, "", http.StatusOK, &page)
	if len(page.Data) != 1 || page.HasMore || page.Data[0].ReportId != "g-1" {
		t.Fatalf("the last page %+v", page)
	}
	if ids := []string{reps.Data[0].ReportId, reps.Data[1].ReportId, reps.Data[2].ReportId}; strings.Join(ids, ",") != "g-2,y-1,g-1" {
		t.Fatalf("order %v", ids)
	}
	var g1 DmarcReport
	for _, r := range reps.Data {
		if r.ReportId == "g-1" {
			g1 = r
		}
	}
	if g1.Domain != "example.com" || g1.OrgName != "google.com" || g1.OrgEmail == nil || *g1.OrgEmail != "noreply-dmarc@google.com" || g1.Messages != 43 || g1.Passed != 40 ||
		g1.Policy != "none" || !g1.End.Equal(now.Add(-24*time.Hour)) || !g1.Begin.Equal(now.Add(-48*time.Hour)) || !g1.ReceivedAt.Equal(now) {
		t.Fatalf("g-1 %+v", g1)
	}

	for _, q := range []string{"window=1d", "domain=nope", "limit=0", "limit=101", "cursor=nope"} {
		a.do(http.MethodGet, "/v1/dmarc/sources?"+q, "", http.StatusBadRequest, nil)
		a.do(http.MethodGet, "/v1/dmarc/reports?"+q, "", http.StatusBadRequest, nil)
	}
}

func TestDmarcSourcesAreClassifiedOnEvidence(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	com, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address) SELECT id, 'eni-1', '203.0.113.7' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	midnight := time.Now().UTC().Truncate(24 * time.Hour)
	ours := com.DkimSelector
	row := func(ip string, n int, r dmarctest.Row) dmarctest.Row {
		r.IP, r.Count, r.HeaderFrom, r.Disposition = ip, n, "example.com", "none"
		if r.DKIM == "" {
			r.DKIM, r.SPF = "fail", "fail"
		}
		return r
	}
	parse := func(xml string) dmarc.Report {
		t.Helper()
		r, err := dmarc.Parse(strings.NewReader("From: a@b.example\r\nContent-Type: text/xml\r\n\r\n" + xml))
		if err != nil {
			t.Fatal(err)
		}
		return r[0]
	}
	reports := []dmarc.Report{
		parse(dmarctest.XML("google.com", "g-1", "example.com", midnight,
			row("203.0.113.7", 40, dmarctest.Row{DKIM: "pass", SPF: "pass", Selector: ours}),
			row("203.0.113.7", 2, dmarctest.Row{Selector: ours}),
			row("209.85.220.41", 5, dmarctest.Row{Selector: ours}),
			row("209.85.220.69", 7, dmarctest.Row{AuthDKIM: "pass", DKIMDomain: "example-com.20230601.gappssmtp.com", Selector: "20230601", AuthSPF: "pass", SPFDomain: "example.com"}),
			row("108.177.16.1", 3, dmarctest.Row{}),
			row("198.51.100.10", 4, dmarctest.Row{Selector: ours}),
			row("192.0.2.60", 6, dmarctest.Row{}))),
		parse(dmarctest.XML("yahoo.com", "y-1", "example.com", midnight.Add(-2*24*time.Hour),
			row("198.51.100.9", 1, dmarctest.Row{Reason: "local_policy", Comment: "arc=pass"}),
			row("209.85.220.69", 2, dmarctest.Row{AuthDKIM: "pass", DKIMDomain: "example-com.20230601.gappssmtp.com", Selector: "20230601"}))),
	}
	if n, err := dmarc.Store(t.Context(), pool, reports, midnight); err != nil || n != 2 {
		t.Fatalf("stored %d: %v", n, err)
	}
	for ip, ptr := range map[string]string{
		"209.85.220.41": "mail-sor-f41.google.com", "209.85.220.69": "mail-sor-f69.google.com", "108.177.16.1": "1.r1.unverified-forwarding.1e100.net",
		"198.51.100.9": "smtp.mail.yahoo.com", "198.51.100.10": "mail.attacker.example",
	} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO dmarc_source_names (source_ip, ptr, confirmed, looked_up_at) VALUES ($1, $2, true, now())`, ip, ptr); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO dmarc_source_names (source_ip, ptr, confirmed, looked_up_at) VALUES ('192.0.2.60', 'o1.ptr4021.sendgrid.net', false, now())`); err != nil {
		t.Fatal(err)
	}

	a := &api{t: t, pool: pool, h: New(Deps{Pool: pool, Hostname: "mail.example.com"})}
	var src DmarcSourceList
	a.do(http.MethodGet, "/v1/dmarc/sources", "", http.StatusOK, &src)
	if src.Totals != (DmarcClassCounts{Compliant: 40, Forwarded: 9, Noncompliant: 11, Threat: 10}) {
		t.Fatalf("totals %+v", src.Totals)
	}
	by := map[string]DmarcSource{}
	for _, s := range src.Data {
		by[s.SourceIp] = s
	}
	fix := func(s DmarcSource) DmarcFix {
		if s.Fix == nil {
			return ""
		}
		return *s.Fix
	}
	sender := func(s DmarcSource) string {
		if s.Sender == nil {
			return ""
		}
		return s.Sender.Id + "/" + s.Sender.Name
	}
	for ip, want := range map[string]struct {
		classes DmarcClassCounts
		fix     DmarcFix
		sender  string
	}{
		"203.0.113.7":   {DmarcClassCounts{Compliant: 40, Noncompliant: 2}, DmarcFixInstance, ""},
		"209.85.220.41": {DmarcClassCounts{Forwarded: 5}, "", "google/Google"},
		"209.85.220.69": {DmarcClassCounts{Noncompliant: 9}, DmarcFixWorkspaceDkim, "google/Google"},
		"108.177.16.1":  {DmarcClassCounts{Forwarded: 3}, "", "google-forwarding/Google forwarding"},
		"198.51.100.9":  {DmarcClassCounts{Forwarded: 1}, "", "yahoo/Yahoo"},
		"198.51.100.10": {DmarcClassCounts{Threat: 4}, "", ""},
		"192.0.2.60":    {DmarcClassCounts{Threat: 6}, "", ""},
	} {
		s := by[ip]
		if s.Classes != want.classes || fix(s) != want.fix || sender(s) != want.sender {
			t.Errorf("%s: classes %+v fix %q sender %q", ip, s.Classes, fix(s), sender(s))
		}
	}
	if s := by["192.0.2.60"]; s.Ptr == nil || *s.Ptr != "o1.ptr4021.sendgrid.net" || s.PtrConfirmed {
		t.Errorf("an unconfirmed name is shown but names no sender %+v", s)
	}
	if s := by["198.51.100.9"]; s.Reporters != 1 || s.Messages != 1 || s.Passed != 0 {
		t.Errorf("counts %+v", s)
	}

	src = DmarcSourceList{}
	a.do(http.MethodGet, "/v1/dmarc/sources?class=threat", "", http.StatusOK, &src)
	if len(src.Data) != 2 || src.Data[0].SourceIp != "192.0.2.60" || src.Data[1].SourceIp != "198.51.100.10" || src.Totals.Compliant != 40 {
		t.Fatalf("threats, the most first, with every total %+v", src)
	}
	src = DmarcSourceList{}
	a.do(http.MethodGet, "/v1/dmarc/sources?class=noncompliant&limit=1", "", http.StatusOK, &src)
	if len(src.Data) != 1 || src.Data[0].SourceIp != "209.85.220.69" {
		t.Fatalf("non-compliant, ranked by that class %+v", src.Data)
	}
	a.do(http.MethodGet, "/v1/dmarc/sources?class=spoofed", "", http.StatusBadRequest, nil)

	var series DmarcSeries
	a.do(http.MethodGet, "/v1/dmarc/series", "", http.StatusOK, &series)
	if series.Window != DmarcWindowN7d || len(series.Data) != 8 {
		t.Fatalf("7d series %+v", series)
	}
	days := map[string]DmarcDay{}
	var sum DmarcClassCounts
	for i, d := range series.Data {
		days[d.Day.Format(time.DateOnly)] = d
		sum.Compliant, sum.Forwarded, sum.Noncompliant, sum.Threat = sum.Compliant+d.Compliant, sum.Forwarded+d.Forwarded, sum.Noncompliant+d.Noncompliant, sum.Threat+d.Threat
		if i > 0 && !d.Day.After(series.Data[i-1].Day.Time) {
			t.Fatalf("not oldest first %+v", series.Data)
		}
	}
	yesterday, three := midnight.AddDate(0, 0, -1).Format(time.DateOnly), midnight.AddDate(0, 0, -3).Format(time.DateOnly)
	if d := days[yesterday]; d.Compliant != 40 || d.Forwarded != 8 || d.Noncompliant != 9 || d.Threat != 10 {
		t.Errorf("the day g-1 covers %+v", d)
	}
	if d := days[three]; d.Forwarded != 1 || d.Noncompliant != 2 || d.Compliant != 0 || d.Threat != 0 {
		t.Errorf("the day y-1 covers %+v", d)
	}
	if sum != (DmarcClassCounts{Compliant: 40, Forwarded: 9, Noncompliant: 11, Threat: 10}) {
		t.Errorf("the days add up to %+v", sum)
	}
	for _, q := range []string{"window=1d", "domain=nope"} {
		a.do(http.MethodGet, "/v1/dmarc/series?"+q, "", http.StatusBadRequest, nil)
	}
}
