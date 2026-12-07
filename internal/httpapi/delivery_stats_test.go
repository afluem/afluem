package httpapi

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
)

func TestDeliveryAndSourceStats(t *testing.T) {
	s := newSender(t, true)
	_, out := s.send(s.bearer(), "", `{"from":"billing@example.com","to":["a@example.org","b@example.org","c@example.org"],"subject":"Hi","text":"Hi."}`, http.StatusAccepted)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	e := &queue.Enqueuer{Pool: s.pool, Secrets: box, Now: time.Now}
	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: []byte("From: postmaster@example.com\r\nTo: d@example.org\r\nSubject: Test\r\n\r\nHi.\r\n"), To: []string{"d@example.org"}, Origin: queue.Origin{Type: "test", ID: "test"}}); err != nil {
		t.Fatal(err)
	}
	var conn string
	if err := s.pool.QueryRow(t.Context(), `SELECT id::text FROM provider_connections WHERE provider = 'afluem'`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	event := func(key, message, rcpt string, typ delivery.Type) {
		t.Helper()
		var id string
		if err := s.pool.QueryRow(t.Context(), `SELECT provider_message_id FROM messages WHERE id = $1`, message).Scan(&id); err != nil {
			t.Fatal(err)
		}
		err := pgx.BeginFunc(t.Context(), s.pool, func(tx pgx.Tx) error {
			_, err := ingest.StoreIn(t.Context(), tx, delivery.Event{
				Key: key, Source: queue.Source, ConnectionID: conn, At: time.Now(), ProviderMessageID: id, MessageID: id, Recipient: rcpt, Type: typ,
				Reply: delivery.Reply{Code: map[delivery.Type]int{delivery.TypeDelivered: 250, delivery.TypeDeferred: 451, delivery.TypeBounced: 550}[typ]},
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	event("d1", out.Data[0].Id, out.Data[0].To, delivery.TypeDelivered)
	event("f1", out.Data[1].Id, out.Data[1].To, delivery.TypeDeferred)
	event("f2", out.Data[1].Id, out.Data[1].To, delivery.TypeDeferred)
	event("b1", out.Data[2].Id, out.Data[2].To, delivery.TypeBounced)

	var d DeliveryStats
	s.do(http.MethodGet, "/v1/stats/delivery?window=1h", "", http.StatusOK, &d)
	if d.Window != StatsWindowN1h || d.BucketSeconds != 300 || len(d.Buckets) != 12 || d.To.Sub(d.From) != time.Hour || !d.Buckets[0].Start.Equal(d.From) {
		t.Fatalf("window %+v", d)
	}
	if d.Totals != (OutcomeCounts{Sent: 4, Delivered: 1, Deferred: 2, Returned: 1}) || d.Previous != (OutcomeCounts{}) {
		t.Fatalf("totals %+v previous %+v", d.Totals, d.Previous)
	}
	var sum DeliveryBucket
	for _, b := range d.Buckets {
		sum.Sent, sum.Delivered, sum.Deferred, sum.Returned = sum.Sent+b.Sent, sum.Delivered+b.Delivered, sum.Deferred+b.Deferred, sum.Returned+b.Returned
	}
	if sum.Sent != 4 || sum.Delivered != 1 || sum.Deferred != 2 || sum.Returned != 1 {
		t.Fatalf("buckets add up to %+v", sum)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, sent, delivered) VALUES ($1, 'other', 'example.com', 7, 5), ($2, 'other', 'example.com', 100, 100)`,
		d.From.Add(-30*time.Minute), d.From.Add(-90*time.Minute)); err != nil {
		t.Fatal(err)
	}
	s.do(http.MethodGet, "/v1/stats/delivery?window=1h", "", http.StatusOK, &d)
	if d.Previous != (OutcomeCounts{Sent: 7, Delivered: 5}) || d.Totals.Sent != 4 {
		t.Fatalf("previous %+v", d.Previous)
	}

	var src SourceStatsList
	s.do(http.MethodGet, "/v1/stats/sources?window=24h", "", http.StatusOK, &src)
	if len(src.Data) != 2 || src.Window != StatsWindowN24h {
		t.Fatalf("sources %+v", src)
	}
	key, test := src.Data[0], src.Data[1]
	if key.Source != (Source{Type: SourceTypeApiKey, Id: s.key.Id, Name: "billing"}) || key.Sent != 3 || key.Delivered != 1 || key.Deferred != 2 || key.Returned != 1 {
		t.Fatalf("key %+v", key)
	}
	if test.Source != (Source{Type: SourceTypeTest, Id: "test", Name: "Send test"}) || test.Sent != 1 || test.Delivered != 0 {
		t.Fatalf("test %+v", test)
	}
	src = SourceStatsList{}
	s.do(http.MethodGet, "/v1/stats/sources?window=24h&limit=1", "", http.StatusOK, &src)
	if len(src.Data) != 1 || src.Data[0].Source.Id != s.key.Id {
		t.Fatalf("limit 1 %+v", src)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE delivery_rollups SET bucket = bucket - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	src = SourceStatsList{}
	s.do(http.MethodGet, "/v1/stats/sources?window=24h", "", http.StatusOK, &src)
	if len(src.Data) != 0 {
		t.Fatalf("old buckets count: %+v", src.Data)
	}
}
