package partitions_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/partitions"
)

func TestUUIDv7(t *testing.T) {
	at := time.Date(2026, 12, 5, 21, 30, 0, 123e6, time.UTC)
	u := partitions.NewUUIDv7(at)
	if u.Version() != 7 || u.Variant().String() != "RFC4122" {
		t.Fatalf("%s is not a UUIDv7", u)
	}
	sec, nsec := u.Time().UnixTime()
	if got := time.Unix(sec, nsec).UTC(); !got.Equal(at) {
		t.Fatalf("time %v, want %v", got, at)
	}
	if partitions.NewUUIDv7(at) == u {
		t.Fatal("two ids of one millisecond are equal")
	}
	bound, err := uuid.Parse(partitions.Messages.Bound(at))
	if err != nil {
		t.Fatal(err)
	}
	var ms int64
	for _, b := range bound[:6] {
		ms = ms<<8 | int64(b)
	}
	if !time.UnixMilli(ms).UTC().Equal(at.Truncate(partitions.Day)) || bound.String() > u.String() {
		t.Fatalf("bound %s of %s", bound, u)
	}
}

func TestEnsureAndDrop(t *testing.T) {
	pool := connectiontest.Database(t)
	ctx := t.Context()
	now := time.Date(2027, 3, 10, 21, 0, 0, 0, time.UTC)
	names := func(parent string) []string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
JOIN pg_class p ON p.oid = i.inhparent WHERE p.relname = $1 ORDER BY 1`, parent)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var n string
			_ = rows.Scan(&n)
			out = append(out, n)
		}
		return out
	}
	if err := partitions.Ensure(ctx, pool, now, partitions.Messages, partitions.RequestLogs); err != nil {
		t.Fatal(err)
	}
	if err := partitions.Ensure(ctx, pool, now, partitions.Messages); err != nil {
		t.Fatalf("a second pass: %v", err)
	}
	for _, parent := range []string{"messages", "request_logs"} {
		got := names(parent)
		for _, day := range []string{"20270309", "20270310", "20270317"} {
			if !slices.Contains(got, parent+"_"+day) {
				t.Fatalf("%s partitions %v lack %s", parent, got, day)
			}
		}
		if slices.Contains(got, parent+"_20270318") {
			t.Fatalf("%s partitions %v go past %d days ahead", parent, got, partitions.Ahead)
		}
	}
	id := partitions.NewUUIDv7(now)
	var conn string
	if err := pool.QueryRow(ctx, `INSERT INTO provider_connections (provider) VALUES ('afluem') ON CONFLICT (provider) WHERE provider = 'afluem' DO UPDATE SET provider = 'afluem' RETURNING id`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO messages (id, connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at)
		VALUES ($1, $2, 'p', 'a@example.org', 'accepted', false, $3, $3)`, id, conn, now); err != nil {
		t.Fatal(err)
	}
	var part string
	if err := pool.QueryRow(ctx, `SELECT tableoid::regclass::text FROM messages WHERE id = $1`, id).Scan(&part); err != nil || part != "messages_20270310" {
		t.Fatalf("the row went to %q, %v", part, err)
	}

	later := now.Add(3*24*time.Hour + time.Hour)
	n, err := partitions.Drop(ctx, pool, partitions.Messages, later, 2*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	got := names("messages")
	if n < 2 || slices.Contains(got, "messages_20270309") || slices.Contains(got, "messages_20270310") || !slices.Contains(got, "messages_20270311") {
		t.Fatalf("dropped %d, left %v; want the days ending before %s gone", n, got, later.Add(-48*time.Hour))
	}
	if n, err := partitions.Drop(ctx, pool, partitions.Messages, later, 2*24*time.Hour); err != nil || n != 0 {
		t.Fatalf("a second drop: %d, %v", n, err)
	}
}
