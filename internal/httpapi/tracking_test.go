package httpapi

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/track"
)

func verifiedExceptTracking(dns fakeDNS, dkim string) {
	dns.txt["example.com"] = []string{"v=spf1 include:_spf.mail.example.com -all"}
	dns.txt["afl1._domainkey.example.com"] = []string{dkim}
	dns.txt["_dmarc.example.com"] = []string{"v=DMARC1; p=reject"}
	dns.cname["bounce.example.com"] = "mail.example.com."
	dns.cname["_mta-sts.bounce.example.com"] = "_mta-sts.mail.example.com."
	dns.cname["mta-sts.bounce.example.com"] = "mail.example.com."
	dns.cname["_smtp._tls.bounce.example.com"] = "_smtp._tls.mail.example.com."
}

func recordOf(d DomainDetail, kind RecordKind) (DnsRecordCheck, bool) {
	for _, r := range d.DnsRecords {
		if r.Kind == kind {
			return r, true
		}
	}
	return DnsRecordCheck{}, false
}

func TestDomainTracking(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	dns := fakeDNS{txt: map[string][]string{}, cname: map[string]string{}}
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", Secrets: box, DNS: dns}), pool: pool}

	var d DomainDetail
	a.do(http.MethodPost, "/v1/domains", `{"name":"example.com"}`, http.StatusCreated, &d)
	if d.Tracking != (DomainTracking{Subdomain: "click", Host: "click.example.com", State: DomainTrackingStateOff}) {
		t.Fatalf("a new domain's tracking %+v", d.Tracking)
	}
	if _, ok := recordOf(d, RecordKindTracking); ok {
		t.Fatal("a domain without tracking asks for the tracking record")
	}
	dkim, _ := recordOf(d, RecordKindDkim)
	verifiedExceptTracking(dns, dkim.Expected)
	a.do(http.MethodPost, "/v1/domains/"+d.Id+"/check", "", http.StatusOK, &d)
	if d.Status != DomainStatusVerified {
		t.Fatalf("every record published: %+v", d.Records)
	}

	a.do(http.MethodPatch, "/v1/domains/"+d.Id, `{"tracking":{"opens":true,"clicks":true}}`, http.StatusOK, &d)
	rec, ok := recordOf(d, RecordKindTracking)
	if !ok || rec.Type != DnsRecordCheckTypeCNAME || rec.Host != "click" || rec.Expected != "track.mail.example.com" || rec.State != RecordStateMissing || rec.Severity != CheckStatusWarn {
		t.Fatalf("the tracking record %+v", rec)
	}
	if d.Status != DomainStatusAttention || d.Tracking.State != DomainTrackingStatePending || !d.Tracking.Opens || !d.Tracking.Clicks {
		t.Fatalf("tracking on without its CNAME: %s %+v", d.Status, d.Tracking)
	}

	dns.cname["click.example.com"] = "track.mail.example.com."
	a.do(http.MethodPatch, "/v1/domains/"+d.Id, `{"tracking":{"opens":false}}`, http.StatusOK, &d)
	if d.Status != DomainStatusVerified || d.Tracking.State != DomainTrackingStateActive || d.Tracking.Opens || !d.Tracking.Clicks {
		t.Fatalf("the CNAME published and opens off: %s %+v", d.Status, d.Tracking)
	}
	hosts := &track.Hosts{Pool: pool}
	if err := hosts.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if allowed, known := hosts.Allowed("click.example.com"); !allowed || !known {
		t.Fatalf("a verified tracking host is not allowed: %v %v", allowed, known)
	}

	a.do(http.MethodPatch, "/v1/domains/"+d.Id, `{"tracking":{"subdomain":"Links"}}`, http.StatusOK, &d)
	rec, _ = recordOf(d, RecordKindTracking)
	if d.Tracking.Host != "links.example.com" || d.Tracking.State != DomainTrackingStatePending || rec.Host != "links" || rec.State != RecordStateMissing {
		t.Fatalf("a new subdomain: %+v %+v", d.Tracking, rec)
	}
	if err := hosts.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if allowed, _ := hosts.Allowed("click.example.com"); allowed {
		t.Fatal("the old tracking host is still allowed")
	}
	a.do(http.MethodPatch, "/v1/domains/"+d.Id, `{"tracking":{"subdomain":"not.one"}}`, http.StatusBadRequest, nil)
	a.do(http.MethodPatch, "/v1/domains/"+d.Id, `{"tracking":{"opens":false,"clicks":false,"subdomain":"click"}}`, http.StatusOK, &d)
	if d.Tracking.State != DomainTrackingStateOff || d.Status != DomainStatusVerified {
		t.Fatalf("tracking off: %s %+v", d.Status, d.Tracking)
	}
	if _, ok := recordOf(d, RecordKindTracking); ok {
		t.Fatal("tracking off still asks for the record")
	}
	a.do(http.MethodPatch, "/v1/domains/00000000-0000-0000-0000-000000000000", `{"tracking":{}}`, http.StatusNotFound, nil)

	var list DomainList
	a.do(http.MethodGet, "/v1/domains", "", http.StatusOK, &list)
	if len(list.Data) != 1 || list.Data[0].Tracking.Host != "click.example.com" {
		t.Fatalf("list %+v", list.Data)
	}
}

func TestMessageEngagement(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}
	queued, err := e.Enqueue(t.Context(), queue.Message{
		Raw: []byte("From: news@example.com\r\nTo: ana@example.com\r\nSubject: Hi\r\nContent-Type: text/plain\r\n\r\nHi\r\n"), To: []string{"ana@example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com", Secrets: box}), pool: pool}
	var m MessageDetail
	a.do(http.MethodGet, "/v1/messages/"+queued[0].MessageID, "", http.StatusOK, &m)
	if m.Engagement != nil {
		t.Fatalf("a message nobody opened has engagement %+v", m.Engagement)
	}

	now := time.Now().UTC().Truncate(time.Second)
	id := uuid.MustParse(queued[0].ID)
	if err := (track.PostgresSink{Pool: pool}).Write(t.Context(), []track.Event{
		{At: now.Add(-time.Minute), QueueID: id, Type: track.Opened, Link: -1, UserAgent: "Mozilla/5.0", IP: "17.58.1.1", Machine: track.MachineAppleMPP},
		{At: now.Add(-30 * time.Second), QueueID: id, Type: track.Opened, Link: -1, UserAgent: "Thunderbird", IP: "198.51.100.7"},
		{At: now, QueueID: id, Type: track.Clicked, Link: 2, URL: "https://example.com/pricing", UserAgent: "Thunderbird", IP: "198.51.100.7"},
	}); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/messages/"+queued[0].MessageID, "", http.StatusOK, &m)
	g := m.Engagement
	if g == nil || g.Opens != 2 || g.Clicks != 1 || g.OpenedAt == nil || !g.OpenedAt.Equal(now.Add(-30*time.Second)) || g.ClickedAt == nil || len(g.Events) != 3 {
		t.Fatalf("engagement %+v", g)
	}
	first, last := g.Events[0], g.Events[2]
	if first.Type != EngagementTypeClicked || first.Url == nil || *first.Url != "https://example.com/pricing" || first.Link == nil || *first.Link != 2 || first.Machine != nil {
		t.Errorf("the newest event %+v", first)
	}
	if last.Machine == nil || *last.Machine != EngagementMachineAppleMpp || last.Url != nil {
		t.Errorf("the Apple open %+v", last)
	}
	if _, err := e.Enqueue(t.Context(), queue.Message{
		Raw: []byte("From: news@example.com\r\nTo: bia@example.com\r\nSubject: Hi\r\nContent-Type: text/plain\r\n\r\nHi\r\n"), To: []string{"bia@example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := (&track.Processor{Pool: pool, Batch: 10, Now: time.Now}).Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	var list MessageList
	a.do(http.MethodGet, "/v1/messages?window=1h", "", http.StatusOK, &list)
	if len(list.Data) != 2 || list.Data[1].Engagement == nil || *list.Data[1].Engagement != (EngagementCounts{Opens: 2, Clicks: 1}) || list.Data[0].Engagement != nil {
		t.Fatalf("engagement on the list %+v", list.Data)
	}
	for q, want := range map[string]int{"engagement=opened": 1, "engagement=clicked": 1, "engagement=opened&engagement=clicked": 1} {
		a.do(http.MethodGet, "/v1/messages?window=1h&"+q, "", http.StatusOK, &list)
		if len(list.Data) != want || list.Total != want || list.Data[0].To != "ana@example.com" {
			t.Errorf("%s: %+v", q, list.Data)
		}
	}
	if _, err := pool.Exec(t.Context(), `UPDATE message_engagement SET clicked_at = NULL, opened_at = NULL`); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/messages?window=1h&engagement=opened", "", http.StatusOK, &list)
	if len(list.Data) != 0 {
		t.Errorf("a machine open alone is not opened: %+v", list.Data)
	}
	a.do(http.MethodGet, "/v1/messages?engagement=replied", "", http.StatusBadRequest, nil)
}
