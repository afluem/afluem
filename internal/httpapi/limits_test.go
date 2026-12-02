package httpapi

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/secrets"
)

func TestSendingLimits(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	e := &mta.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}
	d := &mta.Deliverer{Rate: 100, Batch: 50, PerProvider: 8}
	s := &sender{api: &api{t: t, pool: pool, h: New(Deps{Pool: pool, Secrets: box, Hostname: "mail.example.com", Enqueuer: e, Deliverer: d})}}
	s.do(http.MethodPost, "/v1/api-keys", `{"name":"billing","messages_per_hour":500}`, http.StatusCreated, &s.key)
	var open, revoked ApiKeyCreated
	s.do(http.MethodPost, "/v1/api-keys", `{"name":"crm"}`, http.StatusCreated, &open)
	s.do(http.MethodPost, "/v1/api-keys", `{"name":"old"}`, http.StatusCreated, &revoked)
	s.do(http.MethodDelete, "/v1/api-keys/"+revoked.Id, "", http.StatusNoContent, nil)
	s.send(s.bearer(), "", `{"from":"billing@example.com","to":["ana@gmail.com","bia@googlemail.com","caio@omega.example","dani@yahoo.com"],"subject":"Hi","text":"Hi."}`, http.StatusAccepted)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE mta_queue SET state = 'sending' WHERE recipient <> 'dani@yahoo.com'`)
	exec(`INSERT INTO delivery_events (connection_id, key, source, type, provider_message_id, recipient, occurred_at)
		SELECT c.id, 'e' || n, 'afluem', t, 'p' || n, r, now() - a::interval
		FROM provider_connections c, (VALUES (1, 'delivered', 'x@gmail.com', '10 seconds'), (2, 'deferred', 'y@googlemail.com', '20 seconds'),
			(3, 'bounced', 'z@omega.example', '30 seconds'), (4, 'delivered', 'w@gmail.com', '2 minutes'), (5, 'accepted', 'v@gmail.com', '1 second')) v(n, t, r, a)
		WHERE c.provider = 'afluem'`)
	exec(`INSERT INTO mta_backoffs VALUES ('outlook', 'outlook', 30, now() - interval '5 minutes', now(), now() + interval '20 minutes', now(), 421, '4.7.650', 'slow down', 'outlook-com.olc.protection.outlook.com'),
		('zeta.example', 'other', 60, now(), now(), now() + interval '30 minutes', now(), 451, '4.7.28', 'slow down', 'mx.zeta.example'),
		('beta.example', 'other', 60, now(), now(), now() + interval '30 minutes', now(), 451, '4.7.28', 'slow down', 'mx.beta.example'),
		('yahoo', 'yahoo', 60, now() - interval '2 hours', now(), now() - interval '1 minute', now(), 421, '4.7.0', 'old', 'mx.yahoo.com')`)

	exec(`INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
		VALUES ('ses', '123456789012', 'us-east-1', 'ext', 'https://sqs.us-east-1.amazonaws.com/123456789012/q')`)
	exec(`INSERT INTO delivery_events (connection_id, key, source, type, provider_message_id, recipient, occurred_at)
		SELECT id, 'ses1', 'ses', 'delivered', 'ses1', 'u@gmail.com', now() FROM provider_connections WHERE provider = 'ses'`)

	var l SendingLimits
	s.do(http.MethodGet, "/v1/settings/sending-limits", "", http.StatusOK, &l)
	if l.Instance.MessagesPerSecond != 100 || l.Instance.Connections != 50 || l.Instance.ConnectionsInUse != 3 || l.Instance.RateLastMinute != 0.1 {
		t.Fatalf("instance %+v", l.Instance)
	}
	var ids []string
	for _, p := range l.Providers {
		ids = append(ids, p.Provider.Id)
	}
	if got := fmt.Sprint(ids); got != "[gmail outlook yahoo icloud proton beta.example omega.example zeta.example]" {
		t.Fatalf("providers %s", got)
	}
	gmail, outlook, yahoo, acme, zeta := l.Providers[0], l.Providers[1], l.Providers[2], l.Providers[6], l.Providers[7]
	if gmail.Provider.Label != "Gmail" || gmail.Connections != 8 || gmail.ConnectionsInUse != 2 || gmail.SentLastMinute != 2 || gmail.Backoff != nil || gmail.MessagesPerMinute != nil {
		t.Fatalf("gmail %+v", gmail)
	}
	if outlook.Backoff == nil || outlook.Backoff.MessagesPerMinute != 30 || time.Since(outlook.Backoff.Since) < 4*time.Minute || outlook.Backoff.Reply.Code != 421 ||
		outlook.Backoff.Reply.EnhancedCode == nil || *outlook.Backoff.Reply.EnhancedCode != "4.7.650" || outlook.Backoff.Reply.Category == nil || *outlook.Backoff.Reply.Category != ReplyCategoryRateLimited {
		t.Fatalf("outlook %+v", outlook)
	}
	if yahoo.Backoff != nil || yahoo.ConnectionsInUse != 0 {
		t.Fatalf("an ended backoff shows: %+v", yahoo)
	}
	if acme.Provider.Label != "omega.example" || acme.Connections != 5 || acme.ConnectionsInUse != 1 || acme.SentLastMinute != 1 || zeta.Backoff == nil || zeta.ConnectionsInUse != 0 {
		t.Fatalf("other domains %+v %+v", acme, zeta)
	}
	if len(l.Sources) != 2 || l.Sources[0].Source.Id != s.key.Id || l.Sources[0].Source.Type != SourceTypeApiKey || l.Sources[0].Source.Name != "billing" ||
		l.Sources[0].MessagesPerHour == nil || *l.Sources[0].MessagesPerHour != 500 || l.Sources[0].SentLastHour != 4 ||
		l.Sources[1].Source.Id != open.Id || l.Sources[1].MessagesPerHour != nil || l.Sources[1].SentLastHour != 0 {
		t.Fatalf("sources %+v", l.Sources)
	}

	s.h = New(Deps{Pool: pool})
	l = SendingLimits{}
	s.do(http.MethodGet, "/v1/settings/sending-limits", "", http.StatusOK, &l)
	if l.Instance.MessagesPerSecond != 0 || l.Providers[0].Connections != 10 {
		t.Fatalf("without a deliverer %+v", l)
	}
}
