package rollups_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

// twoShards holds two connections whose backends write different shards.
func twoShards(t *testing.T, pool *pgxpool.Pool) (a, b *store.Queries) {
	t.Helper()
	var held []*pgxpool.Conn
	t.Cleanup(func() {
		for _, c := range held {
			c.Release()
		}
	})
	seen := map[int32]*store.Queries{}
	for range 16 {
		c, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
		var shard int32
		if err := c.QueryRow(t.Context(), `SELECT pg_backend_pid() % 16`).Scan(&shard); err != nil {
			t.Fatal(err)
		}
		if _, ok := seen[shard]; ok {
			continue
		}
		seen[shard] = store.New(c)
		if len(seen) == 2 {
			var out []*store.Queries
			for _, q := range seen {
				out = append(out, q)
			}
			return out[0], out[1]
		}
	}
	t.Skip("every connection landed in the same shard")
	return nil, nil
}

func TestShardedRollupsSum(t *testing.T) {
	pool := connectiontest.Database(t)
	a, b := twoShards(t, pool)
	at := time.Date(2026, 12, 2, 10, 1, 0, 0, time.UTC)
	k := rollups.KeyOf(at, "ana@gmail.com", "example.com", "")
	bucket := pgtype.Timestamptz{Time: k.Bucket, Valid: true}
	for _, q := range []*store.Queries{a, b, b} {
		if err := rollups.Add(t.Context(), q, k, rollups.Counts{Sent: 1, Delivered: 1}); err != nil {
			t.Fatal(err)
		}
		if err := rollups.AddSource(t.Context(), q, at, "api_key", "k1", rollups.Counts{Sent: 1}); err != nil {
			t.Fatal(err)
		}
		if err := rollups.AddReply(t.Context(), q, k, rollups.Reply{Code: 550, Enhanced: "5.1.1", Category: "recipient", At: at}); err != nil {
			t.Fatal(err)
		}
	}
	var rows, sourceRows, replyRows int
	_ = pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM delivery_rollups), (SELECT count(*) FROM source_rollups), (SELECT count(*) FROM reply_rollups)`).Scan(&rows, &sourceRows, &replyRows)
	if rows != 2 || sourceRows != 2 || replyRows != 2 {
		t.Errorf("rows %d %d %d, want each key in two shards", rows, sourceRows, replyRows)
	}

	if err := a.AddDeferredFirst(t.Context(), store.AddDeferredFirstParams{
		Bucket: bucket, Mailbox: k.Mailbox, SendingDomain: k.SendingDomain, Code: 550, Enhanced: "5.1.1", Category: "recipient",
		At: pgtype.Timestamptz{Time: at.Add(time.Minute), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}

	q := store.New(pool)
	span := store.ListRollupsParams{RangeFrom: bucket, RangeTo: pgtype.Timestamptz{Time: k.Bucket.Add(time.Hour), Valid: true}}
	list, err := q.ListRollups(t.Context(), span)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListRollups %d rows %v", len(list), err)
	}
	if _, c := rollups.Row(list[0]); c.Sent != 3 || c.Delivered != 3 {
		t.Errorf("summed counts %+v", c)
	}
	sources, err := q.SourceTotals(t.Context(), store.SourceTotalsParams{RangeFrom: span.RangeFrom, RangeTo: span.RangeTo, Max: 10})
	if err != nil || len(sources) != 1 || sources[0].Sent != 3 {
		t.Errorf("source totals %+v %v", sources, err)
	}
	replies, err := q.ReplyGroups(t.Context(), store.ReplyGroupsParams{RangeFrom: span.RangeFrom, RangeTo: span.RangeTo, CodeFrom: 500, CodeTo: 599, Mailboxes: []string{}, SendingDomains: []string{}})
	if err != nil || len(replies) != 1 || replies[0].Attempts != 3 || replies[0].DeferredFirst != 1 || !replies[0].LastSeenAt.Time.Equal(at.Add(time.Minute)) {
		t.Errorf("reply groups %+v %v", replies, err)
	}
}

func TestShardedIPCountsSum(t *testing.T) {
	pool := connectiontest.Database(t)
	var ip pgtype.UUID
	if err := pool.QueryRow(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address) SELECT id, 'eni-1', '203.0.113.10' FROM ip_pools WHERE name = 'default' RETURNING id`).Scan(&ip); err != nil {
		t.Fatal(err)
	}
	a, b := twoShards(t, pool)
	hour := pgtype.Timestamptz{Time: time.Now().UTC().Truncate(time.Hour), Valid: true}
	for _, q := range []*store.Queries{a, b, b} {
		if err := q.AddIPSend(t.Context(), store.AddIPSendParams{IpID: ip, Hour: hour}); err != nil {
			t.Fatal(err)
		}
		if err := q.AddIPOutcome(t.Context(), store.AddIPOutcomeParams{IpID: ip, Hour: hour, Mailbox: "gmail", Delivered: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.AddIPOutcome(t.Context(), store.AddIPOutcomeParams{IpID: ip, Hour: hour, Mailbox: "gmail", Deferred: 1}); err != nil {
		t.Fatal(err)
	}
	var sends, outcomes int
	_ = pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM ip_sends), (SELECT count(*) FROM ip_rollups)`).Scan(&sends, &outcomes)
	if sends != 2 || outcomes != 2 {
		t.Errorf("rows %d %d, want each key in two shards", sends, outcomes)
	}

	q := store.New(pool)
	since := pgtype.Timestamptz{Time: hour.Time.Add(-time.Hour), Valid: true}
	if sent, err := q.IPSentSince(t.Context(), store.IPSentSinceParams{IpID: ip, Since: since}); err != nil || sent != 3 {
		t.Errorf("IPSentSince %d %v", sent, err)
	}
	if all, err := q.ListIPSentSince(t.Context(), since); err != nil || len(all) != 1 || all[0].Sent != 3 {
		t.Errorf("ListIPSentSince %+v %v", all, err)
	}
	if days, err := q.ListIPDailySent(t.Context(), store.ListIPDailySentParams{IpID: ip, Since: since}); err != nil || len(days) != 1 || days[0].Sent != 3 {
		t.Errorf("ListIPDailySent %+v %v", days, err)
	}
	if out, err := q.ListIPOutcomesSince(t.Context(), since); err != nil || len(out) != 1 || out[0].Deferred != 1 || out[0].Attempts != 4 {
		t.Errorf("ListIPOutcomesSince %+v %v", out, err)
	}
	if p, err := q.ListIPProviders(t.Context(), store.ListIPProvidersParams{IpID: ip, Since: since}); err != nil || len(p) != 1 || p[0].Delivered != 3 || p[0].Deferred != 1 {
		t.Errorf("ListIPProviders %+v %v", p, err)
	}
}
