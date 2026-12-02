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
		first.Passed != 50 || first.DkimPassed != 50 || first.SpfPassed != 40 || first.Reporters != 2 || !first.LastSeen.Equal(now) {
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
	if src.Window != DmarcWindowN30d || len(src.Data) != 1 || src.Data[0].SourceIp != "203.0.113.7" {
		t.Fatalf("30d, one domain, limit 1 %+v", src)
	}
	src = DmarcSourceList{}
	a.do(http.MethodGet, "/v1/dmarc/sources?window=30d", "", http.StatusOK, &src)
	if len(src.Data) != 4 {
		t.Fatalf("30d %+v", src.Data)
	}

	var reps DmarcReportList
	a.do(http.MethodGet, "/v1/dmarc/reports", "", http.StatusOK, &reps)
	if len(reps.Data) != 3 {
		t.Fatalf("reports %+v", reps.Data)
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

	for _, q := range []string{"window=1d", "domain=nope", "limit=0", "limit=501"} {
		a.do(http.MethodGet, "/v1/dmarc/sources?"+q, "", http.StatusBadRequest, nil)
		a.do(http.MethodGet, "/v1/dmarc/reports?"+q, "", http.StatusBadRequest, nil)
	}
}
