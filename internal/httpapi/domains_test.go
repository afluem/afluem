package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

type fakeDNS struct {
	txt   map[string][]string
	cname map[string]string
}

func (f fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := f.txt[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (f fakeDNS) LookupCNAME(_ context.Context, name string) (string, error) {
	if v, ok := f.cname[name]; ok {
		return v, nil
	}
	return "", &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestDomains(t *testing.T) {
	pool := connectiontest.Database(t)
	box, err := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	dns := fakeDNS{txt: map[string][]string{}, cname: map[string]string{}}
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", Secrets: box, DNS: dns}), pool: pool}

	var added DomainDetail
	a.do(http.MethodPost, "/v1/domains", `{"name":"Example.COM."}`, http.StatusCreated, &added)
	if added.Name != "example.com" || added.Status != DomainStatusPending || len(added.DnsRecords) != 7 || added.CheckedAt != nil {
		t.Fatalf("added %+v", added)
	}
	want := map[RecordKind][2]string{
		RecordKindSpf:        {"@", "v=spf1 include:_spf.mail.example.com -all"},
		RecordKindDmarc:      {"_dmarc", "v=DMARC1; p=none; rua=mailto:dmarc@mail.example.com"},
		RecordKindReturnPath: {"bounce", "mail.example.com"},
		RecordKindMtaSts:     {"_mta-sts.bounce", "_mta-sts.mail.example.com"},
		RecordKindMtaStsHost: {"mta-sts.bounce", "mail.example.com"},
		RecordKindTlsRpt:     {"_smtp._tls.bounce", "_smtp._tls.mail.example.com"},
	}
	var dkim string
	for _, r := range added.DnsRecords {
		if r.State != RecordStatePending || r.Severity != CheckStatusOk {
			t.Errorf("record before a check %+v", r)
		}
		if w, ok := want[r.Kind]; ok && (r.Host != w[0] || r.Expected != w[1]) {
			t.Errorf("%s: %s %q, want %s %q", r.Kind, r.Host, r.Expected, w[0], w[1])
		}
		if r.Kind == RecordKindDkim {
			dkim = r.Expected
			if r.Host != "afl1._domainkey" || len(dkim) < 300 {
				t.Errorf("dkim %s %q", r.Host, dkim)
			}
		}
	}
	a.do(http.MethodPost, "/v1/domains", `{"name":"example.com"}`, http.StatusConflict, nil)
	a.do(http.MethodPost, "/v1/domains", `{"name":"not a domain"}`, http.StatusBadRequest, nil)

	row, err := store.New(pool).GetDomainByName(t.Context(), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(row.DkimPrivateKey, []byte("PRIVATE")) || len(row.DkimPrivateKey) < 1000 {
		t.Fatalf("the private key is stored as %d bytes", len(row.DkimPrivateKey))
	}
	key, err := domains.PrivateKey(box, row)
	if err != nil || key.N.BitLen() != 2048 {
		t.Fatalf("the sealed key does not open: %v", err)
	}

	var checked DomainDetail
	a.do(http.MethodPost, "/v1/domains/"+added.Id+"/check", "", http.StatusOK, &checked)
	if checked.Status != DomainStatusFailing || checked.CheckedAt == nil || checked.LastCheck == nil || len(checked.LastCheck.Queries) != 7 ||
		checked.LastCheck.Queries[0].Answer != "NXDOMAIN" {
		t.Fatalf("nothing published %+v", checked)
	}
	for _, r := range checked.DnsRecords {
		wantSev := CheckStatusFail
		if r.Kind == RecordKindDmarc || r.Kind == RecordKindMtaSts || r.Kind == RecordKindMtaStsHost || r.Kind == RecordKindTlsRpt {
			wantSev = CheckStatusWarn
		}
		if r.State != RecordStateMissing || r.Severity != wantSev {
			t.Errorf("unpublished %s: %s %s", r.Kind, r.State, r.Severity)
		}
	}

	dns.txt["example.com"] = []string{"google-site-verification=abc", "v=spf1 include:_spf.google.com include:_spf.mail.example.com ~all"}
	dns.txt["afl1._domainkey.example.com"] = []string{dkim}
	dns.cname["bounce.example.com"] = "mail.example.com."
	a.do(http.MethodPost, "/v1/domains/"+added.Id+"/check", "", http.StatusOK, &checked)
	if checked.Status != DomainStatusAttention {
		t.Fatalf("all but DMARC: %+v", checked.Records)
	}
	dns.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=reject"}
	a.do(http.MethodPost, "/v1/domains/"+added.Id+"/check", "", http.StatusOK, &checked)
	if checked.Status != DomainStatusAttention {
		t.Fatalf("all but MTA-STS: %+v", checked.Records)
	}
	dns.cname["_mta-sts.bounce.example.com"] = "_mta-sts.mail.example.com."
	dns.cname["_smtp._tls.bounce.example.com"] = "_smtp._tls.mail.example.com."
	dns.cname["mta-sts.bounce.example.com"] = "mta-sts.mail.example.com."
	a.do(http.MethodPost, "/v1/domains/"+added.Id+"/check", "", http.StatusOK, &checked)
	for _, r := range checked.DnsRecords {
		if r.Kind == RecordKindMtaStsHost && (r.State != RecordStateMismatch || r.Severity != CheckStatusWarn || r.Found == nil || *r.Found != "mta-sts.mail.example.com") {
			t.Errorf("a policy host CNAME to another name %+v", r)
		}
		if r.Kind == RecordKindMtaSts && r.State != RecordStateVerified {
			t.Errorf("the _mta-sts CNAME %+v", r)
		}
	}
	dns.cname["mta-sts.bounce.example.com"] = "MAIL.example.com."
	a.do(http.MethodPost, "/v1/domains/"+added.Id+"/check", "", http.StatusOK, &checked)
	if checked.Status != DomainStatusVerified {
		t.Fatalf("every record published: %+v", checked.DnsRecords)
	}

	dns.cname["bounce.example.com"] = "bounce.other.example."
	dns.txt["example.com"] = []string{"v=spf1 -all", "v=spf1 include:_spf.mail.example.com -all"}
	a.do(http.MethodPost, "/v1/domains/"+added.Id+"/check", "", http.StatusOK, &checked)
	got := map[RecordKind]DnsRecordCheck{}
	for _, r := range checked.DnsRecords {
		got[r.Kind] = r
	}
	if rp := got[RecordKindReturnPath]; rp.State != RecordStateMismatch || rp.Found == nil || *rp.Found != "bounce.other.example" {
		t.Errorf("a CNAME elsewhere %+v", rp)
	}
	if spf := got[RecordKindSpf]; spf.State != RecordStateMismatch || spf.Severity != CheckStatusFail {
		t.Errorf("two SPF records %+v", spf)
	}

	var other DomainDetail
	a.do(http.MethodPost, "/v1/domains", `{"name":"example.org"}`, http.StatusCreated, &other)
	var list DomainList
	a.do(http.MethodGet, "/v1/domains", "", http.StatusOK, &list)
	if len(list.Data) != 2 || list.Data[0].Name != "example.com" || list.Data[1].Status != DomainStatusPending {
		t.Fatalf("list %+v", list.Data)
	}
	a.do(http.MethodGet, "/v1/domains/"+other.Id, "", http.StatusOK, nil)
	a.do(http.MethodGet, "/v1/domains/dom_01", "", http.StatusNotFound, nil)
	a.do(http.MethodGet, "/v1/domains/00000000-0000-0000-0000-000000000000", "", http.StatusNotFound, nil)

	noKey := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com"}), pool: pool}
	noKey.do(http.MethodPost, "/v1/domains", `{"name":"example.net"}`, http.StatusServiceUnavailable, nil)
	noHost := &api{t: t, h: New(Deps{Pool: pool, Secrets: box}), pool: pool}
	noHost.do(http.MethodPost, "/v1/domains", `{"name":"example.net"}`, http.StatusServiceUnavailable, nil)
	noHost.do(http.MethodPost, "/v1/domains/"+added.Id+"/check", "", http.StatusServiceUnavailable, nil)
}

func TestDomainCheckerChecksWhatIsDue(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	d, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	c := &domains.Checker{Pool: pool, Resolver: fakeDNS{}, Hostname: "mail.example.com", Interval: 15 * time.Minute, Now: time.Now}
	if err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, _ := store.New(pool).GetDomain(t.Context(), d.ID)
	if !got.CheckedAt.Valid {
		t.Fatal("an unchecked domain was not checked")
	}
	first := got.CheckedAt.Time
	if err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	again, _ := store.New(pool).GetDomain(t.Context(), d.ID)
	if !again.CheckedAt.Time.Equal(first) {
		t.Error("a domain checked a moment ago was checked again")
	}
}

func TestDomainOfAnotherOrganizationAuthorizesTheReports(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	dns := fakeDNS{txt: map[string][]string{}, cname: map[string]string{}}
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", Secrets: box, DNS: dns}), pool: pool}

	var same DomainDetail
	a.do(http.MethodPost, "/v1/domains", `{"name":"news.example.com"}`, http.StatusCreated, &same)
	if len(same.DnsRecords) != 7 {
		t.Fatalf("a domain under the hostname's organization: %+v", same.DnsRecords)
	}
	var d DomainDetail
	a.do(http.MethodPost, "/v1/domains", `{"name":"example.co.uk"}`, http.StatusCreated, &d)
	if len(d.DnsRecords) != 8 {
		t.Fatalf("records %+v", d.DnsRecords)
	}
	auth := d.DnsRecords[7]
	if auth.Kind != RecordKindDmarcReport || auth.Type != DnsRecordCheckTypeTXT || auth.Host != "example.co.uk._report._dmarc.mail.example.com." || auth.Expected != "v=DMARC1" {
		t.Fatalf("authorization %+v", auth)
	}
	var dkim string
	for _, r := range d.DnsRecords {
		if r.Kind == RecordKindDkim {
			dkim = r.Expected
		}
	}
	dns.txt["example.co.uk"] = []string{"v=spf1 include:_spf.mail.example.com -all"}
	dns.txt["afl1._domainkey.example.co.uk"] = []string{dkim}
	dns.txt["_dmarc.example.co.uk"] = []string{"v=DMARC1; p=none; rua=mailto:dmarc@mail.example.com"}
	dns.cname["bounce.example.co.uk"] = "mail.example.com."
	dns.cname["_mta-sts.bounce.example.co.uk"] = "_mta-sts.mail.example.com"
	dns.cname["mta-sts.bounce.example.co.uk"] = "mail.example.com"
	dns.cname["_smtp._tls.bounce.example.co.uk"] = "_smtp._tls.mail.example.com"
	var checked DomainDetail
	a.do(http.MethodPost, "/v1/domains/"+d.Id+"/check", "", http.StatusOK, &checked)
	if got := checked.DnsRecords[7]; checked.Status != DomainStatusAttention || got.State != RecordStateMissing || got.Severity != CheckStatusWarn {
		t.Fatalf("without the authorization: %s %+v", checked.Status, got)
	}
	if q := checked.LastCheck.Queries[7]; q.Question != "TXT example.co.uk._report._dmarc.mail.example.com" {
		t.Fatalf("question %q", q.Question)
	}
	dns.txt["example.co.uk._report._dmarc.mail.example.com"] = []string{"v=DMARC1"}
	a.do(http.MethodPost, "/v1/domains/"+d.Id+"/check", "", http.StatusOK, &checked)
	if checked.Status != DomainStatusVerified {
		t.Fatalf("with the authorization: %+v", checked.DnsRecords)
	}
}

func TestKnownDomainOpensItsPolicyHost(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	known := domains.Known(pool)
	for name, want := range map[string]bool{"example.com": true, "example.org": false} {
		if got, err := known(t.Context(), name); got != want || err != nil {
			t.Errorf("Known(%s) = %v, %v; want %v", name, got, err, want)
		}
	}
	s := &mtasts.Server{Hostname: "mail.example.com", Mode: mtasts.StoredMode(pool), Known: known}
	if ok, err := s.Allowed(t.Context(), "mta-sts.bounce.example.com"); !ok || err != nil {
		t.Errorf("the policy host of a domain on the instance: %v, %v", ok, err)
	}
}
