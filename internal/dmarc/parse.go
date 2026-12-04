// Package dmarc reads DMARC aggregate (RUA) reports from the messages
// receivers send to the instance, and stores the reports about the
// instance's domains.
package dmarc

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/netip"
	"strings"
	"time"
)

// MaxReportBytes is the largest uncompressed report read.
const MaxReportBytes = 32 << 20

// MaxRecords is the most records one report keeps.
const MaxRecords = 20000

const maxParts = 32

// ErrNoReport means the message carries no aggregate report.
var ErrNoReport = errors.New("dmarc: no aggregate report in the message")

// Report is one aggregate report.
type Report struct {
	OrgName  string
	Email    string
	ReportID string
	Begin    time.Time
	End      time.Time
	// Domain is the domain of the published policy the report is about.
	Domain string
	// Policy is the published p= tag: none, quarantine or reject.
	Policy  string
	Records []Record
}

// Record is one row of a report: the messages from one source with one
// result.
type Record struct {
	SourceIP netip.Addr
	Count    int
	// Disposition is what the receiver did: none, quarantine or reject.
	Disposition string
	// DKIM and SPF are the aligned results the DMARC evaluation used: pass
	// or fail.
	DKIM, SPF    string
	HeaderFrom   string
	EnvelopeFrom string
	// DKIMDomain and SPFDomain are the domains the receiver authenticated,
	// aligned or not; "" when it reports none.
	DKIMDomain, SPFDomain string
	// DKIMResult and SPFResult are the receiver's results for those domains,
	// before alignment: pass, fail, softfail, neutral, none, temperror or
	// permerror; "" when it reports none.
	DKIMResult, SPFResult string
}

// Passed reports whether the messages passed DMARC: DKIM or SPF passed
// aligned.
func (r Record) Passed() bool { return r.DKIM == "pass" || r.SPF == "pass" }

type feedback struct {
	Metadata struct {
		OrgName   string `xml:"org_name"`
		Email     string `xml:"email"`
		ReportID  string `xml:"report_id"`
		DateRange struct {
			Begin int64 `xml:"begin"`
			End   int64 `xml:"end"`
		} `xml:"date_range"`
	} `xml:"report_metadata"`
	Policy struct {
		Domain string `xml:"domain"`
		P      string `xml:"p"`
	} `xml:"policy_published"`
	Records []struct {
		Row struct {
			SourceIP  string `xml:"source_ip"`
			Count     int    `xml:"count"`
			Evaluated struct {
				Disposition string `xml:"disposition"`
				DKIM        string `xml:"dkim"`
				SPF         string `xml:"spf"`
			} `xml:"policy_evaluated"`
		} `xml:"row"`
		Identifiers struct {
			HeaderFrom   string `xml:"header_from"`
			EnvelopeFrom string `xml:"envelope_from"`
		} `xml:"identifiers"`
		Auth struct {
			DKIM []struct {
				Domain string `xml:"domain"`
				Result string `xml:"result"`
			} `xml:"dkim"`
			SPF []struct {
				Domain string `xml:"domain"`
				Result string `xml:"result"`
			} `xml:"spf"`
		} `xml:"auth_results"`
	} `xml:"record"`
}

// Parse reads the aggregate reports a message carries: as its body or as
// attachments, each XML, gzip or zip.
func Parse(r io.Reader) ([]Report, error) {
	msg, err := mail.ReadMessage(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("dmarc: message: %w", err)
	}
	var out []Report
	parts := 0
	err = walk(msg.Header, msg.Body, &parts, func(body []byte) error {
		reports, err := unpack(body)
		if err != nil {
			return err
		}
		out = append(out, reports...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNoReport
	}
	return out, nil
}

type header interface{ Get(string) string }

func walk(h header, body io.Reader, parts *int, leaf func([]byte) error) error {
	*parts++
	if *parts > maxParts {
		return fmt.Errorf("dmarc: more than %d MIME parts", maxParts)
	}
	media, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err == nil && strings.HasPrefix(media, "multipart/") {
		mr := multipart.NewReader(body, params["boundary"])
		for {
			p, err := mr.NextRawPart()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("dmarc: MIME part: %w", err)
			}
			if err := walk(p.Header, p, parts, leaf); err != nil {
				return err
			}
		}
	}
	if strings.HasPrefix(media, "message/") || (strings.HasPrefix(media, "text/") && media != "text/xml") {
		return nil
	}
	dec := body
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "base64":
		dec = base64.NewDecoder(base64.StdEncoding, body)
	case "quoted-printable":
		dec = quotedprintable.NewReader(body)
	}
	raw, err := readAtMost(dec)
	if err != nil {
		return err
	}
	return leaf(raw)
}

// unpack reads the reports in one part, by its first bytes; a part that is
// none of XML, gzip or zip holds none.
func unpack(b []byte) ([]Report, error) {
	switch {
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, fmt.Errorf("dmarc: zip: %w", err)
		}
		var out []Report
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("dmarc: zip: %w", err)
			}
			raw, err := readAtMost(rc)
			_ = rc.Close()
			if err != nil {
				return nil, err
			}
			reports, err := unpack(raw)
			if err != nil {
				return nil, err
			}
			out = append(out, reports...)
		}
		return out, nil
	case bytes.HasPrefix(b, []byte{0x1f, 0x8b}):
		gr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("dmarc: gzip: %w", err)
		}
		raw, err := readAtMost(gr)
		if err != nil {
			return nil, fmt.Errorf("dmarc: gzip: %w", err)
		}
		return unpack(raw)
	case bytes.HasPrefix(bytes.TrimSpace(b), []byte("<")):
		r, err := parseXML(b)
		if err != nil {
			return nil, err
		}
		return []Report{r}, nil
	}
	return nil, nil
}

func readAtMost(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxReportBytes+1))
	if err != nil {
		return nil, fmt.Errorf("dmarc: read: %w", err)
	}
	if len(b) > MaxReportBytes {
		return nil, fmt.Errorf("dmarc: a report is over %d bytes", MaxReportBytes)
	}
	return b, nil
}

func parseXML(b []byte) (Report, error) {
	var f feedback
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = true
	if err := d.Decode(&f); err != nil {
		return Report{}, fmt.Errorf("dmarc: report XML: %w", err)
	}
	m := f.Metadata
	r := Report{
		OrgName: strings.TrimSpace(m.OrgName), Email: strings.TrimSpace(m.Email), ReportID: strings.TrimSpace(m.ReportID),
		Begin: time.Unix(m.DateRange.Begin, 0).UTC(), End: time.Unix(m.DateRange.End, 0).UTC(),
		Domain: strings.TrimSuffix(strings.ToLower(strings.TrimSpace(f.Policy.Domain)), "."),
		Policy: strings.ToLower(strings.TrimSpace(f.Policy.P)),
	}
	if r.OrgName == "" || r.ReportID == "" || r.Domain == "" || m.DateRange.End <= 0 || m.DateRange.Begin > m.DateRange.End {
		return Report{}, errors.New("dmarc: the report lacks its organization, id, domain or date range")
	}
	if len(f.Records) > MaxRecords {
		return Report{}, fmt.Errorf("dmarc: the report has over %d records", MaxRecords)
	}
	for _, x := range f.Records {
		ip, err := netip.ParseAddr(strings.TrimSpace(x.Row.SourceIP))
		if err != nil || x.Row.Count < 0 {
			return Report{}, errors.New("dmarc: a record lacks a valid source IP or count")
		}
		rec := Record{
			SourceIP: ip.Unmap(), Count: x.Row.Count,
			Disposition:  word(x.Row.Evaluated.Disposition),
			DKIM:         word(x.Row.Evaluated.DKIM),
			SPF:          word(x.Row.Evaluated.SPF),
			HeaderFrom:   strings.ToLower(strings.TrimSpace(x.Identifiers.HeaderFrom)),
			EnvelopeFrom: strings.ToLower(strings.TrimSpace(x.Identifiers.EnvelopeFrom)),
		}
		for i, a := range x.Auth.DKIM {
			if i == 0 || word(a.Result) == "pass" {
				rec.DKIMDomain, rec.DKIMResult = word(a.Domain), word(a.Result)
			}
			if word(a.Result) == "pass" {
				break
			}
		}
		if len(x.Auth.SPF) > 0 {
			rec.SPFDomain, rec.SPFResult = word(x.Auth.SPF[0].Domain), word(x.Auth.SPF[0].Result)
		}
		r.Records = append(r.Records, rec)
	}
	return r, nil
}

func word(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
