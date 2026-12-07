package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/bounce"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

func TestReplyStats(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	q := store.New(pool)
	now := time.Now().UTC()
	reply := func(at time.Time, mailbox, domain string, code int, enhanced string, cat bounce.Category, first bool) {
		t.Helper()
		k := rollups.Key{Bucket: at.Truncate(rollups.Bucket), Mailbox: mailbox, SendingDomain: domain}
		if err := rollups.AddReply(t.Context(), q, k, rollups.Reply{Code: code, Enhanced: enhanced, Category: cat, At: at, DeferredFirst: first}); err != nil {
			t.Fatal(err)
		}
	}
	base := now.Add(-time.Hour)
	for range 3 {
		reply(base, "gmail", "example.com", 451, "4.2.2", bounce.CategoryMailboxFull, false)
	}
	reply(base, "yahoo", "example.com", 451, "4.2.2", bounce.CategoryMailboxFull, false)
	reply(base, "gmail", "example.com", 550, "5.1.1", bounce.CategoryRecipientUnknown, true)
	reply(base.Add(time.Minute), "other", "news.example.com", 550, "5.1.1", bounce.CategoryRecipientUnknown, false)
	reply(base, "gmail", "example.com", 250, "2.0.0", "", false)
	reply(now.Add(-30*time.Hour), "gmail", "example.com", 550, "5.7.1", bounce.CategoryPolicy, false)

	var conn string
	if err := pool.QueryRow(t.Context(), `INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
		VALUES ('ses', '123456789012', 'us-east-1', 'afl-ext-r', 'https://sqs.us-east-1.amazonaws.com/123456789012/q') RETURNING id`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	for i, rcpt := range []string{"ana@corp.example", "bia@corp.example", "cid@corp.example"} {
		text := "550 5.1.1 <" + rcpt + ">: Recipient address rejected"
		if i == 2 {
			text = "550 5.1.1 User unknown"
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO delivery_events (message_id, connection_id, key, source, type, provider_message_id, recipient, occurred_at, reply_code, reply_enhanced, reply_text)
			VALUES (uuidv7(), $1, $2, 'ses', 'bounced', $2, $3, $4, 550, '5.1.1', $5)`, conn, "k"+rcpt, rcpt, base.Add(time.Duration(i)*time.Second), text); err != nil {
			t.Fatal(err)
		}
	}

	var all ReplyStatsList
	a.do(http.MethodGet, "/v1/stats/replies?window=24h", "", http.StatusOK, &all)
	if len(all.Data) != 3 || all.Data[0].Code != 451 || all.Data[0].Count != 4 || all.Data[0].TopMailbox == nil || all.Data[0].TopMailbox.Id != "gmail" ||
		all.Data[0].Category == nil || *all.Data[0].Category != ReplyCategoryMailboxFull || all.Data[2].Code != 250 || all.Data[2].Category != nil {
		t.Fatalf("replies %+v", all.Data)
	}
	if all.Window != StatsWindowN24h || all.To.Sub(all.From) != 24*time.Hour {
		t.Errorf("bounds %s %s %s", all.Window, all.From, all.To)
	}

	var returned ReplyStatsList
	a.do(http.MethodGet, "/v1/stats/replies?class=returned&samples=2", "", http.StatusOK, &returned)
	if len(returned.Data) != 1 {
		t.Fatalf("returned %+v", returned.Data)
	}
	r := returned.Data[0]
	if r.Code != 550 || r.Count != 2 || r.DeferredFirst == nil || *r.DeferredFirst != 1 || r.Samples == nil || len(*r.Samples) != 2 {
		t.Fatalf("returned row %+v", r)
	}
	if s := (*r.Samples)[0]; s.Text != "550 5.1.1 <<recipient>>: Recipient address rejected" || s.Count != 2 {
		t.Errorf("first sample %+v", s)
	}

	for path, want := range map[string]int{
		"/v1/stats/replies?class=deferred":                  1,
		"/v1/stats/replies?mailbox=other":                   1,
		"/v1/stats/replies?sending_domain=News.Example.com": 1,
		"/v1/stats/replies?limit=1":                         1,
		"/v1/stats/replies?source=key_01":                   0,
		"/v1/stats/replies?window=7d&class=returned":        2,
	} {
		var l ReplyStatsList
		a.do(http.MethodGet, path, "", http.StatusOK, &l)
		if len(l.Data) != want {
			t.Errorf("%s: %d rows, want %d", path, len(l.Data), want)
		}
	}
}
