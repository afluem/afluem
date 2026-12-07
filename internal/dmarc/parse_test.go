package dmarc_test

import (
	"bytes"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/dmarc/dmarctest"
)

func TestParseReadsXMLGzipAndZip(t *testing.T) {
	end := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	report := dmarctest.XML("google.com", "r-1", "Example.COM.", end,
		dmarctest.Row{IP: "203.0.113.7", HeaderFrom: "example.com", Disposition: "none", DKIM: "pass", SPF: "fail", Count: 12},
		dmarctest.Row{IP: "::ffff:198.51.100.9", HeaderFrom: "example.com", Disposition: "quarantine", DKIM: "fail", SPF: "fail", Count: 3},
	)
	for name, raw := range map[string]string{
		"gzip":  dmarctest.Message("dmarc@mail.example.com", "application/gzip", "google.com!example.com!1.xml.gz", dmarctest.Gzip(report)),
		"zip":   dmarctest.Message("dmarc@mail.example.com", "application/zip", "google.com!example.com!1.zip", dmarctest.Zip("report.xml", report)),
		"xml":   dmarctest.Message("dmarc@mail.example.com", "text/xml", "report.xml", []byte(report)),
		"octet": dmarctest.Message("dmarc@mail.example.com", "application/octet-stream", "report", dmarctest.Gzip(report)),
		"body":  "From: a@b.example\r\nContent-Type: text/xml\r\n\r\n" + report,
	} {
		got, err := dmarc.Parse(strings.NewReader(raw))
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v %+v", name, err, got)
		}
		r := got[0]
		if r.OrgName != "google.com" || r.ReportID != "r-1" || r.Domain != "example.com" || r.Policy != "none" || !r.End.Equal(end) || !r.Begin.Equal(end.Add(-24*time.Hour)) || r.Email != "noreply-dmarc@google.com" {
			t.Fatalf("%s: report %+v", name, r)
		}
		if len(r.Records) != 2 {
			t.Fatalf("%s: records %+v", name, r.Records)
		}
		a, b := r.Records[0], r.Records[1]
		if a.SourceIP != netip.MustParseAddr("203.0.113.7") || a.Count != 12 || a.DKIM != "pass" || a.SPF != "fail" ||
			a.HeaderFrom != "example.com" || a.EnvelopeFrom != "bounce.example.com" || !slices.Contains(a.Signatures, dmarc.Signature{Domain: "example.com", Result: "pass"}) {
			t.Fatalf("%s: first %+v", name, a)
		}
		if b.SourceIP != netip.MustParseAddr("198.51.100.9") || b.Disposition != "quarantine" || b.DKIM == "pass" || b.SPF == "pass" || !slices.ContainsFunc(b.Signatures, func(s dmarc.Signature) bool { return s.Domain == "other.example" }) {
			t.Fatalf("%s: second %+v", name, b)
		}
	}
}

func TestParseRefusesWhatIsNotAReport(t *testing.T) {
	end := time.Now()
	for name, raw := range map[string]string{
		"text":       "From: a@b.example\r\nSubject: hi\r\n\r\nHello.\r\n",
		"no id":      "From: a@b.example\r\nContent-Type: text/xml\r\n\r\n" + strings.Replace(dmarctest.XML("google.com", "r", "example.com", end), "<report_id>r</report_id>", "", 1),
		"bad ip":     "From: a@b.example\r\nContent-Type: text/xml\r\n\r\n" + dmarctest.XML("google.com", "r", "example.com", end, dmarctest.Row{IP: "nope", Count: 1}),
		"broken xml": "From: a@b.example\r\nContent-Type: text/xml\r\n\r\n<feedback><report_metadata>",
		"bomb":       dmarctest.Message("dmarc@mail.example.com", "application/gzip", "r.xml.gz", dmarctest.Gzip(strings.Replace(dmarctest.XML("google.com", "r", "example.com", end), "</feedback>", strings.Repeat(" ", dmarc.MaxReportBytes)+"</feedback>", 1))),
	} {
		got, err := dmarc.Parse(strings.NewReader(raw))
		if err == nil {
			t.Errorf("%s: parsed %+v", name, got)
		} else if name == "bomb" && !strings.Contains(err.Error(), "over 33554432 bytes") {
			t.Errorf("bomb: %v", err)
		}
	}
	if _, err := dmarc.Parse(bytes.NewReader([]byte("From: a@b.example\r\n\r\nHi.\r\n"))); !errors.Is(err, dmarc.ErrNoReport) {
		t.Errorf("a plain message: %v", err)
	}
}
