package rollups_test

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/rollups"
)

func TestCompactionMovesOldBucketsIntoHoursAndDropsExpiredRows(t *testing.T) {
	pool := connectiontest.Database(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c := &rollups.Compactor{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Retention: 30 * 24 * time.Hour, Now: func() time.Time { return now }}
	start := now
	old := now.Add(-20 * 24 * time.Hour)
	recent := now.Add(-24 * time.Hour)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	delivery := `INSERT INTO delivery_rollups (bucket, mailbox, sending_domain, source_type, source_id, ip_pool, shard, sent, delivered, delivered_tls, attempts_1, lat_2)
		VALUES ($1, 'gmail', 'example.com', 'api_key', 'key_1', 'pool_1', $2, $3, $3, $3, $3, $3)`
	exec(delivery, old, 0, 3)
	exec(delivery, old, 1, 4)
	exec(delivery, old.Add(10*time.Minute), 0, 5)
	exec(delivery, old.Add(time.Hour), 0, 1)
	exec(delivery, recent, 0, 7)
	reply := `INSERT INTO reply_rollups (bucket, mailbox, sending_domain, code, enhanced, category, shard, attempts, deferred_first, last_seen_at)
		VALUES ($1, 'gmail', 'example.com', 421, '4.7.0', 'rate_limited', $2, $3, 1, $1)`
	exec(reply, old, 0, 2)
	exec(reply, old.Add(5*time.Minute), 3, 6)
	exec(`INSERT INTO source_rollups (bucket, source_type, source_id, shard, sent) VALUES ($1, 'api_key', 'key_1', 0, 1), ($2, 'api_key', 'key_1', 0, 1)`, old, recent)
	exec(`INSERT INTO delivery_rollups_hourly (hour, mailbox, sending_domain, source_type, source_id, ip_pool, sent) VALUES ($1, 'gmail', 'example.com', '', '', '', 9)`, now.Add(-40*24*time.Hour))

	if _, err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	hourly := func() map[time.Time][4]int64 {
		t.Helper()
		rows, err := pool.Query(t.Context(), `SELECT hour, sent, delivered_tls, attempts_1, lat_2 FROM delivery_rollups_hourly ORDER BY hour`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[time.Time][4]int64{}
		for rows.Next() {
			var h time.Time
			var v [4]int64
			if err := rows.Scan(&h, &v[0], &v[1], &v[2], &v[3]); err != nil {
				t.Fatal(err)
			}
			out[h.UTC()] = v
		}
		return out
	}
	want := map[time.Time][4]int64{old: {12, 12, 12, 12}, old.Add(time.Hour): {1, 1, 1, 1}, recent: {7, 7, 7, 7}}
	if got := hourly(); len(got) != len(want) || got[old] != want[old] || got[old.Add(time.Hour)] != want[old.Add(time.Hour)] || got[recent] != want[recent] {
		t.Fatalf("hourly rows %v, want %v (the 40-day row past retention dropped, the recent hour copied)", got, want)
	}
	count := func(sql string) int64 {
		t.Helper()
		var n int64
		if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM delivery_rollups`); n != 1 {
		t.Errorf("%d 5-minute rows left, want the recent one", n)
	}
	if n := count(`SELECT attempts * 100 + deferred_first FROM reply_rollups_hourly`); n != 802 {
		t.Errorf("reply hour attempts*100+deferred_first = %d, want 8 attempts and 2 deferred first", n)
	}
	if n := count(`SELECT count(*) FROM reply_rollups`); n != 0 {
		t.Errorf("%d old reply rows left", n)
	}
	if n := count(`SELECT count(*) FROM source_rollups`); n != 1 {
		t.Errorf("%d source rows left, want the recent one", n)
	}

	exec(delivery, old.Add(20*time.Minute), 2, 2)
	if _, err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hourly()[old]; got != [4]int64{14, 14, 14, 14} {
		t.Errorf("a late write to a moved hour: %v, want it added", got)
	}

	exec(delivery, recent.Add(5*time.Minute), 3, 2)
	if _, err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hourly()[recent]; got != [4]int64{9, 9, 9, 9} {
		t.Errorf("a write to a copied hour within Refresh: %v, want the copy refreshed to 9", got)
	}
	now = start.Add(15 * 24 * time.Hour)
	if _, err := c.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hourly()[recent]; got != [4]int64{9, 9, 9, 9} {
		t.Errorf("a copied hour once moved: %v, want 9, not the copy and the rows added", got)
	}
	if n := count(`SELECT count(*) FROM delivery_rollups_hourly WHERE NOT final AND hour < now() - interval '1 day'`); n != 0 {
		t.Errorf("%d moved hours not marked final", n)
	}
}
