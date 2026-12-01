package httpapi

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestMessages(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	var conn string
	if err := pool.QueryRow(t.Context(), `INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
		VALUES ('ses', '123456789012', 'us-east-1', 'afl-ext-m', 'https://sqs.us-east-1.amazonaws.com/123456789012/q') RETURNING id`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ids := map[string]string{}
	for i, m := range []struct{ key, rcpt, state, from, subject string }{
		{"old", "ana@gmail.com", "delivered", "news@mail.example.com", "Novembro na Example"},
		{"bounce", "bob@corp.example.org", "bounced", "news@mail.example.com", "Novembro na Example"},
		{"wait", "carol@yahoo.com", "deferred", "billing@example.com", "Your invoice"},
		{"new", "dave@outlook.com", "accepted", "billing@example.com", "Your invoice"},
	} {
		at := now.Add(time.Duration(i-4) * time.Minute)
		var id string
		if err := pool.QueryRow(t.Context(), `INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at,
			from_address, subject, header_message_id, sent_at, headers, region, identity, configuration_set)
			VALUES ($1, $2, $3, $4, true, $5, $5, $6, $7, $8, $5, $9, 'us-east-1', split_part($6, '@', 2), 'prod') RETURNING id`,
			conn, "ses-"+m.key, m.rcpt, m.state, at, m.from, m.subject, fmt.Sprintf("<%s@example.com>", m.key),
			`[{"name":"Subject","value":"`+m.subject+`"}]`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[m.key] = id
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO delivery_events (connection_id, key, source, type, provider_message_id, recipient, occurred_at, reply_code, reply_enhanced, category)
		VALUES ($1, 'k-b', 'ses', 'bounced', 'ses-bounce', 'bob@corp.example.org', now(), 550, '5.1.1', 'recipient_unknown')`, conn); err != nil {
		t.Fatal(err)
	}

	t.Run("list pages the window newest first", func(t *testing.T) {
		var first, second MessageList
		a.do(http.MethodGet, "/v1/messages?limit=3", "", http.StatusOK, &first)
		if first.Window != StatsWindowN24h || !first.To.After(now) || first.To.Sub(first.From) != 24*time.Hour {
			t.Fatalf("bounds %s %s %s", first.Window, first.From, first.To)
		}
		if first.Total != 4 || len(first.Data) != 3 || !first.HasMore || first.Data[0].Id != ids["new"] {
			t.Fatalf("first page %+v", first)
		}
		a.do(http.MethodGet, "/v1/messages?limit=3&cursor="+*first.NextCursor, "", http.StatusOK, &second)
		if len(second.Data) != 1 || second.HasMore || second.Data[0].Id != ids["old"] || second.Total != 4 {
			t.Fatalf("second page %+v", second)
		}
		var asc MessageList
		a.do(http.MethodGet, "/v1/messages?sort=created_at&limit=1", "", http.StatusOK, &asc)
		if asc.Data[0].Id != ids["old"] {
			t.Fatalf("oldest first %+v", asc.Data)
		}
	})

	t.Run("a message read from SES carries what SES said", func(t *testing.T) {
		var l MessageList
		a.do(http.MethodGet, "/v1/messages?status=returned", "", http.StatusOK, &l)
		if l.Total != 1 {
			t.Fatalf("returned %+v", l)
		}
		m := l.Data[0]
		if m.Status != MessageStatusReturned || m.From != "news@mail.example.com" || m.Provider.Id != "other" || m.Source != nil || m.IpPool != nil || m.Attempts != nil ||
			m.Observed == nil || m.Observed.Provider != ProviderKindAmazonSes || m.Observed.Region != "us-east-1" || deref(m.Observed.ConfigurationSet) != "prod" ||
			m.LastReply == nil || m.LastReply.Code != 550 || m.LastReply.Category == nil || *m.LastReply.Category != ReplyCategoryRecipientUnknown {
			t.Fatalf("message %+v", m)
		}
	})

	t.Run("filters", func(t *testing.T) {
		for path, want := range map[string][]string{
			"/v1/messages?status=sent":                                 {"new"},
			"/v1/messages?status=sent&status=deferred":                 {"new", "wait"},
			"/v1/messages?q=INVOICE":                                   {"new", "wait"},
			"/v1/messages?q=novembro+ana":                              {"old"},
			"/v1/messages?provider=gmail&provider=yahoo":               {"wait", "old"},
			"/v1/messages?provider=other":                              {"bounce"},
			"/v1/messages?provider=microsoft_365":                      {},
			"/v1/messages?sending_domain=Example.com":                  {"new", "wait"},
			"/v1/messages?source=key_01":                               {},
			"/v1/messages?newsletter=nl_04":                            {},
			"/v1/messages?window=1h&start=" + now.Format(time.RFC3339): nil,
		} {
			if want == nil {
				a.do(http.MethodGet, path, "", http.StatusBadRequest, nil)
				continue
			}
			var l MessageList
			a.do(http.MethodGet, path, "", http.StatusOK, &l)
			var got []string
			for _, m := range l.Data {
				for k, id := range ids {
					if id == m.Id {
						got = append(got, k)
					}
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(want) && (len(got) != 0 || len(want) != 0) {
				t.Errorf("%s: %v, want %v", path, got, want)
			}
		}
	})

	t.Run("get answers the headers and the neighbors in the list", func(t *testing.T) {
		var d MessageDetail
		a.do(http.MethodGet, "/v1/messages/"+ids["wait"], "", http.StatusOK, &d)
		if d.MessageId != "<wait@example.com>" || len(d.Headers) != 1 || d.Headers[0].Value != "Your invoice" || len(d.Sessions) != 0 || d.FinishedAt != nil {
			t.Fatalf("detail %+v", d)
		}
		if n := d.Neighbors; n == nil || n.Position != 2 || n.Total != 4 || deref(n.PreviousId) != ids["new"] || deref(n.NextId) != ids["bounce"] {
			t.Fatalf("neighbors %+v", d.Neighbors)
		}
		var searched MessageDetail
		a.do(http.MethodGet, "/v1/messages/"+ids["wait"]+"?q=invoice", "", http.StatusOK, &searched)
		if n := searched.Neighbors; n == nil || n.Position != 2 || n.Total != 2 || n.NextId != nil {
			t.Fatalf("neighbors within a search %+v", searched.Neighbors)
		}
		var delivered MessageDetail
		a.do(http.MethodGet, "/v1/messages/"+ids["old"], "", http.StatusOK, &delivered)
		if delivered.FinishedAt == nil {
			t.Fatalf("a delivered message without finished_at: %+v", delivered)
		}
		a.do(http.MethodGet, "/v1/messages/msg_01", "", http.StatusNotFound, nil)
		a.do(http.MethodGet, "/v1/messages/00000000-0000-0000-0000-000000000000", "", http.StatusNotFound, nil)
	})
}
