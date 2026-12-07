package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/store"

	"github.com/afluem/suppression"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/suppressions"
)

func TestSuppressions(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	list := suppressions.New(pool)
	for i, r := range []suppression.Record{
		{Recipient: "bob@example.net", Topic: suppression.AllMail, Reason: suppression.ReasonHardBounce, Source: "dsn:5.1.1"},
		{Recipient: "carol@example.net", Topic: suppression.AllMarketing, Reason: suppression.ReasonComplaint, Source: "fbl:abuse"},
		{Recipient: "lena@example.org", Topic: "product-updates", Reason: suppression.ReasonManual},
		{Recipient: "old@example.net", Topic: suppression.AllMail, Reason: suppression.ReasonManual, ExpiresAt: time.Now().Add(time.Hour)},
	} {
		r.Tenant = suppressions.Tenant
		r.OccurredAt = time.Now().Add(time.Duration(i-10) * time.Minute)
		if _, err := list.Suppress(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}

	t.Run("list pages the active records, the most recent first", func(t *testing.T) {
		var first, second SuppressionList
		a.do(http.MethodGet, "/v1/suppressions?limit=3", "", http.StatusOK, &first)
		if first.Total != 4 || len(first.Data) != 3 || !first.HasMore || first.NextCursor == nil || first.Data[0].Recipient != "old@example.net" {
			t.Fatalf("first page %+v", first)
		}
		a.do(http.MethodGet, "/v1/suppressions?limit=3&cursor="+*first.NextCursor, "", http.StatusOK, &second)
		if len(second.Data) != 1 || second.HasMore || second.Data[0].Recipient != "bob@example.net" || store.Deref(second.Data[0].Evidence) != "dsn:5.1.1" {
			t.Fatalf("second page %+v", second)
		}
		var found SuppressionList
		a.do(http.MethodGet, "/v1/suppressions?q=LENA&reason=manual", "", http.StatusOK, &found)
		if found.Total != 1 || found.Data[0].Topic != "product-updates" {
			t.Fatalf("search %+v", found)
		}
		want := SuppressionCounts{All: 4, HardBounce: 1, Complaint: 1, Manual: 2}
		if first.Counts != want {
			t.Fatalf("counts %+v, want %+v", first.Counts, want)
		}
		if found.Counts != (SuppressionCounts{All: 1, Manual: 1}) {
			t.Fatalf("counts follow the search, not the reason filter: %+v", found.Counts)
		}
		var hard SuppressionList
		a.do(http.MethodGet, "/v1/suppressions?reason=hard_bounce", "", http.StatusOK, &hard)
		if hard.Total != 1 || hard.Counts != want {
			t.Fatalf("a reason filter keeps every count: %+v", hard)
		}
		a.do(http.MethodGet, "/v1/suppressions?reason=spam", "", http.StatusBadRequest, nil)
		a.do(http.MethodGet, "/v1/suppressions?cursor=nope", "", http.StatusBadRequest, nil)
	})

	t.Run("a record names the message that caused it", func(t *testing.T) {
		var conn, msg string
		if err := pool.QueryRow(t.Context(), `INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
			VALUES ('ses', '123456789012', 'us-east-1', 'afl-ext-s', 'https://sqs.us-east-1.amazonaws.com/123456789012/q') RETURNING id`).Scan(&conn); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(t.Context(), `INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at)
			VALUES ($1, 'm-1', 'bob@example.net', 'bounced', true, now(), now()) RETURNING id`, conn).Scan(&msg); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `UPDATE suppression_records SET message_id = $1 WHERE recipient = 'bob@example.net'`, msg); err != nil {
			t.Fatal(err)
		}
		var d SuppressionDetail
		a.do(http.MethodGet, "/v1/suppressions/bob@example.net", "", http.StatusOK, &d)
		if len(d.Records) != 1 || store.Deref(d.Records[0].MessageId) != msg {
			t.Fatalf("bob %+v, want message %s", d, msg)
		}
		var l SuppressionList
		a.do(http.MethodGet, "/v1/suppressions?q=bob", "", http.StatusOK, &l)
		if l.Total != 1 || store.Deref(l.Data[0].MessageId) != msg {
			t.Fatalf("list %+v, want message %s", l, msg)
		}
	})

	t.Run("get says what a message would do now", func(t *testing.T) {
		var d SuppressionDetail
		a.do(http.MethodGet, "/v1/suppressions/carol@example.net", "", http.StatusOK, &d)
		if len(d.Records) != 1 || d.Transactional != SuppressionDetailTransactionalNotSuppressed || d.Marketing != SuppressionDetailMarketingSuppressed {
			t.Fatalf("carol %+v", d)
		}
		a.do(http.MethodGet, "/v1/suppressions/bob@example.net", "", http.StatusOK, &d)
		if d.Transactional != SuppressionDetailTransactionalSuppressed || d.Marketing != SuppressionDetailMarketingSuppressed {
			t.Fatalf("bob %+v", d)
		}
		a.do(http.MethodGet, "/v1/suppressions/nobody@example.net", "", http.StatusNotFound, nil)
	})

	t.Run("add makes a manual record once per topic", func(t *testing.T) {
		var s Suppression
		a.do(http.MethodPost, "/v1/suppressions", `{"recipient":"Dave@Example.NET","topic":"*","note":"asked by phone"}`, http.StatusCreated, &s)
		if s.Recipient != "Dave@example.net" || s.Reason != SuppressionReasonManual || store.Deref(s.Evidence) != "asked by phone" {
			t.Fatalf("added %+v", s)
		}
		a.do(http.MethodPost, "/v1/suppressions", `{"recipient":"Dave@example.net","topic":"*"}`, http.StatusConflict, nil)
		a.do(http.MethodPost, "/v1/suppressions", `{"recipient":"Dave@example.net","topic":"events"}`, http.StatusCreated, nil)
		a.do(http.MethodPost, "/v1/suppressions", `{"recipient":"not an address","topic":"*"}`, http.StatusBadRequest, nil)
	})

	t.Run("remove revokes the records of the topic and keeps them as evidence", func(t *testing.T) {
		a.do(http.MethodDelete, "/v1/suppressions/bob@example.net?topic=*", "", http.StatusNoContent, nil)
		a.do(http.MethodDelete, "/v1/suppressions/bob@example.net?topic=*", "", http.StatusNotFound, nil)
		var d SuppressionDetail
		a.do(http.MethodGet, "/v1/suppressions/bob@example.net", "", http.StatusOK, &d)
		if len(d.Records) != 0 || d.Transactional != SuppressionDetailTransactionalNotSuppressed {
			t.Fatalf("bob after removal %+v", d)
		}
		recs, err := list.Records(t.Context(), suppressions.Tenant, "bob@example.net")
		if err != nil || len(recs) != 1 || recs[0].RevokedAt.IsZero() {
			t.Fatalf("kept %+v, %v", recs, err)
		}
	})
}
