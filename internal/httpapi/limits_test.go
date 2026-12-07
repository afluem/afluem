package httpapi

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/nodes"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
)

func TestSendingLimits(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}
	s := &sender{api: &api{t: t, pool: pool, h: New(Deps{Pool: pool, Secrets: box, Hostname: "mail.example.com", Enqueuer: e})}}
	var l SendingLimits
	s.do(http.MethodGet, "/v1/settings/sending-limits", "", http.StatusOK, &l)
	if l.Instance.MessagesPerSecond != 0 || l.Instance.Sessions != 0 || l.Mailboxes[0].Sessions != 5 {
		t.Fatalf("without a live delivery node %+v", l)
	}
	for id, settings := range map[string]string{
		"node-a": `{"batch":50,"rate":100,"per_mailbox":8}`, "node-b": `{"batch":30,"rate":100}`, "node-stopped": `{"batch":500,"rate":900,"per_mailbox":40}`,
	} {
		if _, err := nodes.See(t.Context(), pool, nodes.Node{ID: id, Instance: uuid.New(), Settings: []byte(settings)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `UPDATE mta_nodes SET seen_at = now() - interval '1 hour' WHERE id = 'node-stopped'`); err != nil {
		t.Fatal(err)
	}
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
	exec(`INSERT INTO delivery_events (message_id, connection_id, key, source, type, provider_message_id, recipient, occurred_at)
		SELECT uuidv7(), c.id, 'e' || n, 'afluem', t, 'p' || n, r, now() - a::interval
		FROM provider_connections c, (VALUES (1, 'delivered', 'x@gmail.com', '10 seconds'), (2, 'deferred', 'y@googlemail.com', '20 seconds'),
			(3, 'bounced', 'z@omega.example', '30 seconds'), (4, 'delivered', 'w@gmail.com', '2 minutes'), (5, 'accepted', 'v@gmail.com', '1 second')) v(n, t, r, a)
		WHERE c.provider = 'afluem'`)

	exec(`INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
		VALUES ('ses', '123456789012', 'us-east-1', 'ext', 'https://sqs.us-east-1.amazonaws.com/123456789012/q')`)
	exec(`INSERT INTO delivery_events (message_id, connection_id, key, source, type, provider_message_id, recipient, occurred_at)
		SELECT uuidv7(), id, 'ses1', 'ses', 'delivered', 'ses1', 'u@gmail.com', now() FROM provider_connections WHERE provider = 'ses'`)

	l = SendingLimits{}
	s.do(http.MethodGet, "/v1/settings/sending-limits", "", http.StatusOK, &l)
	if l.Instance.MessagesPerSecond != 100 || l.Instance.Sessions != 50 || l.Instance.SessionsInUse != 3 || l.Instance.RateLastMinute != 0.1 {
		t.Fatalf("instance %+v", l.Instance)
	}
	var ids []string
	for _, p := range l.Mailboxes {
		ids = append(ids, p.Mailbox.Id)
	}
	if got := fmt.Sprint(ids); got != "[gmail outlook yahoo icloud proton omega.example]" {
		t.Fatalf("providers %s", got)
	}
	gmail, yahoo, acme := l.Mailboxes[0], l.Mailboxes[2], l.Mailboxes[5]
	if gmail.Mailbox.Label != "Gmail" || gmail.Sessions != 8 || gmail.SessionsInUse != 2 || gmail.SentLastMinute != 2 {
		t.Fatalf("gmail %+v", gmail)
	}
	if yahoo.SessionsInUse != 0 {
		t.Fatalf("yahoo %+v", yahoo)
	}
	if acme.Mailbox.Label != "omega.example" || acme.Sessions != 5 || acme.SessionsInUse != 1 || acme.SentLastMinute != 1 {
		t.Fatalf("other domains %+v", acme)
	}
	if len(l.Sources) != 2 || l.Sources[0].Source.Id != s.key.Id || l.Sources[0].Source.Type != SourceTypeApiKey || l.Sources[0].Source.Name != "billing" ||
		l.Sources[0].MessagesPerHour == nil || *l.Sources[0].MessagesPerHour != 500 || l.Sources[0].SentLastHour != 4 ||
		l.Sources[1].Source.Id != open.Id || l.Sources[1].MessagesPerHour != nil || l.Sources[1].SentLastHour != 0 {
		t.Fatalf("sources %+v", l.Sources)
	}
}
