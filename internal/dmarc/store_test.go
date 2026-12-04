package dmarc_test

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/dmarc/dmarctest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/secrets"
)

func TestStoreKeepsTheEvidenceOfForwarding(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	d, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	xml := dmarctest.XML("google.com", "g-1", "example.com", now,
		dmarctest.Row{IP: "209.85.220.41", HeaderFrom: "example.com", Disposition: "none", DKIM: "fail", SPF: "fail", AuthSPF: "pass", SPFDomain: "list.example.org",
			Selector: strings.ToUpper(d.DkimSelector), Reason: "local_policy", Comment: "arc=pass", Count: 3},
		dmarctest.Row{IP: "209.85.220.69", HeaderFrom: "example.com", Disposition: "none", DKIM: "fail", SPF: "fail", Selector: "s1", Count: 2},
		dmarctest.Row{IP: "203.0.113.9", HeaderFrom: "example.com", Disposition: "none", DKIM: "fail", SPF: "fail", AuthDKIM: "pass",
			DKIMDomain: "example-com.20230601.gappssmtp.com", Selector: "20230601", Reason: "local_policy", Comment: "arc=fail", Count: 1},
	)
	reports, err := dmarc.Parse(strings.NewReader("From: a@b.example\r\nContent-Type: text/xml\r\n\r\n" + xml))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := dmarc.Store(t.Context(), pool, reports, now); err != nil || n != 1 {
		t.Fatalf("stored %d: %v", n, err)
	}
	rows, err := pool.Query(t.Context(), `SELECT host(source_ip), afluem_signed, receiver_forwarded, dkim_signatures::text, override_reasons::text FROM dmarc_records ORDER BY source_ip`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		signed, forwarded   bool
		signatures, reasons string
	}
	got := map[string]row{}
	for rows.Next() {
		var ip string
		var r row
		if err := rows.Scan(&ip, &r.signed, &r.forwarded, &r.signatures, &r.reasons); err != nil {
			t.Fatal(err)
		}
		got[ip] = r
	}
	if r := got["209.85.220.41"]; !r.signed || !r.forwarded ||
		!strings.Contains(r.signatures, `"selector": "`+d.DkimSelector+`"`) || !strings.Contains(r.reasons, `"comment": "arc=pass"`) {
		t.Errorf("signed by the instance, ARC passed %+v", r)
	}
	if r := got["209.85.220.69"]; r.signed || r.forwarded || r.reasons != "[]" {
		t.Errorf("another selector, no reason %+v", r)
	}
	if r := got["203.0.113.9"]; r.signed || r.forwarded || !strings.Contains(r.signatures, "gappssmtp.com") {
		t.Errorf("ARC failed, Google's default key %+v", r)
	}
}
