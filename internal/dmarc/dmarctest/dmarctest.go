// Package dmarctest builds DMARC aggregate reports and the messages that
// carry them, for tests.
package dmarctest

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
)

// Row is one record of a report. AuthSPF and SPFDomain are the SPF result
// and domain before alignment, SPF and bounce.<HeaderFrom> when empty;
// AuthDKIM, DKIMDomain and Selector are the second DKIM signature's result,
// domain and selector, DKIM, HeaderFrom and none when empty. Reason and
// Comment are a policy override, none when Reason is empty.
type Row struct {
	IP, HeaderFrom, Disposition, DKIM, SPF string
	AuthSPF, SPFDomain                     string
	AuthDKIM, DKIMDomain, Selector         string
	Reason, Comment                        string
	Count                                  int
}

// XML is an aggregate report from org with id, about domain, over the day
// that ends at end.
func XML(org, id, domain string, end time.Time, rows ...Row) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8"?>
<feedback xmlns="urn:ietf:params:xml:ns:dmarc-2.0">
  <report_metadata><org_name>%s</org_name><email>noreply-dmarc@%s</email><report_id>%s</report_id>
    <date_range><begin>%d</begin><end>%d</end></date_range></report_metadata>
  <policy_published><domain>%s</domain><p>none</p></policy_published>
`, org, org, id, end.Add(-24*time.Hour).Unix(), end.Unix(), domain)
	for _, r := range rows {
		auth, spfDomain, dkimDomain, authDKIM := r.AuthSPF, r.SPFDomain, r.DKIMDomain, r.AuthDKIM
		if auth == "" {
			auth = r.SPF
		}
		if authDKIM == "" {
			authDKIM = r.DKIM
		}
		var reason, selector string
		if r.Reason != "" {
			reason = fmt.Sprintf("<reason><type>%s</type><comment>%s</comment></reason>", r.Reason, r.Comment)
		}
		if r.Selector != "" {
			selector = "<selector>" + r.Selector + "</selector>"
		}
		if spfDomain == "" {
			spfDomain = "bounce." + r.HeaderFrom
		}
		if dkimDomain == "" {
			dkimDomain = r.HeaderFrom
		}
		fmt.Fprintf(&b, `  <record>
    <row><source_ip>%s</source_ip><count>%d</count>
      <policy_evaluated><disposition>%s</disposition><dkim>%s</dkim><spf>%s</spf>%s</policy_evaluated></row>
    <identifiers><header_from>%s</header_from><envelope_from>%s</envelope_from></identifiers>
    <auth_results><dkim><domain>other.example</domain><result>fail</result></dkim><dkim><domain>%s</domain>%s<result>%s</result></dkim><spf><domain>%s</domain><result>%s</result></spf></auth_results>
  </record>
`, r.IP, r.Count, r.Disposition, r.DKIM, r.SPF, reason, r.HeaderFrom, spfDomain, dkimDomain, selector, authDKIM, spfDomain, auth)
	}
	b.WriteString("</feedback>\n")
	return b.String()
}

// Gzip compresses s.
func Gzip(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

// Zip stores s as one file.
func Zip(name, s string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, _ := w.Create(name)
	_, _ = f.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

// Message is a report email to to with attachment as its second part.
func Message(to, contentType, filename string, attachment []byte) string {
	enc := base64.StdEncoding.EncodeToString(attachment)
	var lines []string
	for len(enc) > 76 {
		lines, enc = append(lines, enc[:76]), enc[76:]
	}
	lines = append(lines, enc)
	return "From: noreply-dmarc-support@google.com\r\nTo: " + to + "\r\nSubject: Report domain: example.com\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"R\"\r\n\r\n--R\r\nContent-Type: text/plain\r\n\r\nThis is an aggregate report.\r\n" +
		"--R\r\nContent-Type: " + contentType + "; name=\"" + filename + "\"\r\nContent-Disposition: attachment; filename=\"" + filename + "\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + strings.Join(lines, "\r\n") + "\r\n--R--\r\n"
}
