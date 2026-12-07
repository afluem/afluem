package httpapi

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/store"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/delivery"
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
			from_address, subject, header_message_id, sent_at, headers, region, identity, configuration_set, mailbox, sending_domain)
			VALUES ($1, $2, $3, $4, true, $5, $5, $6, $7, $8, $5, $9, 'us-east-1', split_part($6, '@', 2), 'prod', $10, split_part($6, '@', 2)) RETURNING id`,
			conn, "ses-"+m.key, m.rcpt, m.state, at, m.from, m.subject, fmt.Sprintf("<%s@example.com>", m.key),
			`[{"name":"Subject","value":"`+m.subject+`"}]`, delivery.MailboxOf(m.rcpt).ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[m.key] = id
	}
	if _, err := pool.Exec(t.Context(), `UPDATE messages SET last_reply_code = 550, last_reply_enhanced = '5.1.1', last_reply_category = 'recipient_unknown', last_reply_at = now()
		WHERE provider_message_id = 'ses-bounce'`); err != nil {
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
		var asc, asc2 MessageList
		a.do(http.MethodGet, "/v1/messages?sort=created_at&limit=3", "", http.StatusOK, &asc)
		if len(asc.Data) != 3 || asc.Data[0].Id != ids["old"] || asc.Data[2].Id != ids["wait"] || asc.NextCursor == nil {
			t.Fatalf("oldest first %+v", asc.Data)
		}
		a.do(http.MethodGet, "/v1/messages?sort=created_at&limit=3&cursor="+*asc.NextCursor, "", http.StatusOK, &asc2)
		if len(asc2.Data) != 1 || asc2.Data[0].Id != ids["new"] || asc2.HasMore {
			t.Fatalf("oldest first, second page %+v", asc2.Data)
		}
	})

	t.Run("a message read from SES carries what SES said", func(t *testing.T) {
		var l MessageList
		a.do(http.MethodGet, "/v1/messages?status=returned", "", http.StatusOK, &l)
		if l.Total != 1 {
			t.Fatalf("returned %+v", l)
		}
		m := l.Data[0]
		if m.Status != MessageStatusReturned || m.From != "news@mail.example.com" || m.Mailbox.Id != "other" || m.Source != nil || m.IpPool != nil || m.Attempts != nil ||
			m.Observed == nil || m.Observed.Provider != ProviderKindAmazonSes || m.Observed.Region != "us-east-1" || store.Deref(m.Observed.ConfigurationSet) != "prod" ||
			m.LastReply == nil || m.LastReply.Code != 550 || m.LastReply.Category == nil || *m.LastReply.Category != ReplyCategoryRecipientUnknown {
			t.Fatalf("message %+v", m)
		}
	})

	t.Run("filters", func(t *testing.T) {
		for path, want := range map[string][]string{
			"/v1/messages?status=sent":                                 {"new"},
			"/v1/messages?status=sent&status=deferred":                 {"new", "wait"},
			"/v1/messages?q=YOUR":                                      {"new", "wait"},
			"/v1/messages?q=invoice":                                   {},
			"/v1/messages?q=ANA%40":                                    {"old"},
			"/v1/messages?q=wait%40example.com":                        {"wait"},
			"/v1/messages?q=ses-bounce":                                {"bounce"},
			"/v1/messages?mailbox=gmail&mailbox=yahoo":                 {"wait", "old"},
			"/v1/messages?mailbox=other":                               {"bounce"},
			"/v1/messages?mailbox=microsoft_365":                       {},
			"/v1/messages?sending_domain=Example.com":                  {"new", "wait"},
			"/v1/messages?source=key_01":                               {},
			"/v1/messages?q=%25":                                       {},
			"/v1/messages?q=" + ids["wait"]:                            {"wait"},
			"/v1/messages?q=" + ids["wait"][:8]:                        {},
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
		if d.HeaderMessageId != "<wait@example.com>" || len(d.Headers) != 1 || d.Headers[0].Value != "Your invoice" || len(d.Sessions) != 0 || d.FinishedAt != nil {
			t.Fatalf("detail %+v", d)
		}
		if n := d.Neighbors; n == nil || n.Position != 2 || n.Total != 4 || store.Deref(n.PreviousId) != ids["new"] || store.Deref(n.NextId) != ids["bounce"] {
			t.Fatalf("neighbors %+v", d.Neighbors)
		}
		var searched MessageDetail
		a.do(http.MethodGet, "/v1/messages/"+ids["wait"]+"?q=your", "", http.StatusOK, &searched)
		if n := searched.Neighbors; n == nil || n.Position != 2 || n.Total != 2 || n.NextId != nil {
			t.Fatalf("neighbors within a search %+v", searched.Neighbors)
		}
		var oldest MessageDetail
		a.do(http.MethodGet, "/v1/messages/"+ids["wait"]+"?sort=created_at", "", http.StatusOK, &oldest)
		if n := oldest.Neighbors; n == nil || n.Position != 3 || n.Total != 4 || store.Deref(n.PreviousId) != ids["bounce"] || store.Deref(n.NextId) != ids["new"] {
			t.Fatalf("neighbors oldest first %+v", oldest.Neighbors)
		}
		var delivered MessageDetail
		a.do(http.MethodGet, "/v1/messages/"+ids["old"], "", http.StatusOK, &delivered)
		if delivered.FinishedAt == nil {
			t.Fatalf("a delivered message without finished_at: %+v", delivered)
		}
		a.do(http.MethodGet, "/v1/messages/msg_01", "", http.StatusNotFound, nil)
		a.do(http.MethodGet, "/v1/messages/00000000-0000-0000-0000-000000000000", "", http.StatusNotFound, nil)
	})

	t.Run("get answers the recorded sessions oldest first", func(t *testing.T) {
		if _, err := pool.Exec(t.Context(), `INSERT INTO mta_sessions (message_id, started_at, mx, ip, tls, reply_code, reply_enhanced, reply_category, reply_text, duration_ms, next_attempt_at, transcript) VALUES
			($1, now() - interval '1 minute', 'mx1.yahoo.com:25', '203.0.113.10', NULL, 421, '4.7.0', 'rate_limited', '421 4.7.0 try later', 12.5, now(), '[{"from":"C","text":"connect 203.0.113.10 -> 192.0.2.1:25"},{"from":"S","text":"421 4.7.0 try later","ms":12.4}]'),
			($1, now(), 'mx2.yahoo.com:25', '203.0.113.11', 'TLS 1.3', 250, '2.0.0', NULL, '250 2.0.0 ok', 40, NULL, '[]')`, ids["wait"]); err != nil {
			t.Fatal(err)
		}
		var d MessageDetail
		a.do(http.MethodGet, "/v1/messages/"+ids["wait"], "", http.StatusOK, &d)
		if len(d.Sessions) != 2 || store.Deref(d.Ip) != "203.0.113.11" {
			t.Fatalf("sessions %+v, ip %v", d.Sessions, d.Ip)
		}
		first, last := d.Sessions[0], d.Sessions[1]
		if first.Number != 1 || first.Mx != "mx1.yahoo.com:25" || first.Tls != nil || first.Reply == nil || first.Reply.Code != 421 ||
			first.Reply.Category == nil || *first.Reply.Category != ReplyCategoryRateLimited || first.NextAttemptAt == nil || first.DurationMs != 12.5 {
			t.Fatalf("first session %+v", first)
		}
		if len(first.Transcript) != 2 || first.Transcript[0].From != TranscriptLineFromC || first.Transcript[0].Ms != nil ||
			first.Transcript[1].Ms == nil || *first.Transcript[1].Ms != 12.4 {
			t.Fatalf("first transcript %+v", first.Transcript)
		}
		if last.Number != 2 || store.Deref(last.Tls) != "TLS 1.3" || last.Reply == nil || last.Reply.Category != nil || last.NextAttemptAt != nil || last.Transcript == nil {
			t.Fatalf("last session %+v", last)
		}
	})
}

func TestMessagesCountUpToTheCap(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	if _, err := pool.Exec(t.Context(), `INSERT INTO provider_connections (id, provider, account_id, region, external_id, queue_url)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ses', '123456789012', 'us-east-1', 'afl-ext-c', 'https://sqs.us-east-1.amazonaws.com/123456789012/q')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at, sent_at, mailbox)
		SELECT '00000000-0000-0000-0000-000000000001', 'cap-' || i, 'u' || i || '@gmail.com', 'delivered', true, t, t, t, 'gmail'
		FROM generate_series(1, 10050) AS i, LATERAL (SELECT now() - make_interval(secs => i) AS t) x`); err != nil {
		t.Fatal(err)
	}
	var l MessageList
	a.do(http.MethodGet, "/v1/messages?limit=2", "", http.StatusOK, &l)
	if l.Total != 10000 || !l.TotalCapped || !l.HasMore || len(l.Data) != 2 {
		t.Fatalf("list %d capped %v more %v rows %d", l.Total, l.TotalCapped, l.HasMore, len(l.Data))
	}
	var few MessageList
	a.do(http.MethodGet, "/v1/messages?q=u1005", "", http.StatusOK, &few)
	if few.TotalCapped || few.Total != 2 {
		t.Fatalf("a search under the cap: %d capped %v", few.Total, few.TotalCapped)
	}
	var deepID, firstID string
	if err := pool.QueryRow(t.Context(), `SELECT id FROM messages WHERE provider_message_id = 'cap-10040'`).Scan(&deepID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT id FROM messages WHERE provider_message_id = 'cap-10050'`).Scan(&firstID); err != nil {
		t.Fatal(err)
	}
	var deep MessageDetail
	a.do(http.MethodGet, "/v1/messages/"+deepID, "", http.StatusOK, &deep)
	if n := deep.Neighbors; n == nil || n.Position != 10001 || !n.Capped || n.PreviousId == nil || n.NextId == nil {
		t.Fatalf("a message past the cap, newest first: %+v", deep.Neighbors)
	}
	var oldest MessageDetail
	a.do(http.MethodGet, "/v1/messages/"+firstID+"?sort=created_at", "", http.StatusOK, &oldest)
	if n := oldest.Neighbors; n == nil || n.Position != 1 || !n.Capped || n.PreviousId != nil || n.NextId == nil {
		t.Fatalf("the oldest message, oldest first: %+v", oldest.Neighbors)
	}
}

func TestSourceOf(t *testing.T) {
	for _, c := range []struct{ typ, id, name, want string }{
		{"api_key", "k1", "billing", "billing"},
		{"test", "test", "", "Send test"},
		{"account", "signup", "", "Sign-up code"},
		{"account", "tlsrpt", "", "TLS report"},
		{"account", "other", "", "other"},
	} {
		if got := sourceOf(c.typ, c.id, c.name); got.Name != c.want || got.Id != c.id || string(got.Type) != c.typ {
			t.Errorf("%s %s: %+v, want %s", c.typ, c.id, got, c.want)
		}
	}
}
