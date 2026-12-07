package dbstate_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/metrics/dbstate"
)

func TestStateReportsTheDatabase(t *testing.T) {
	pool := connectiontest.Database(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx, `INSERT INTO ips (pool_id, public_address, network_interface_id, state, warmup_started_at)
		SELECT id, '198.51.100.7', 'eni-0123456789abcdef0', 'warming', $1 FROM ip_pools WHERE name = 'default'`, now.Add(-49*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ip_blocklists (ip_id, zone, listed, checked_at) SELECT id, 'bl.spamcop.net', true, now() FROM ips`); err != nil {
		t.Fatal(err)
	}
	expiry := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	stop := dbstate.Watch(&dbstate.State{
		Pool: pool, Warmup: ips.Warmup{50, 100, 500}, Now: func() time.Time { return now },
		Certificates: func(context.Context) (map[string]time.Time, error) {
			return map[string]time.Time{"mail.example.com": expiry}, nil
		},
	})
	defer stop()
	want := `
# HELP afluem_ip_warmup_day Day of the warm-up of each sending address in its warm-up, from 1.
# TYPE afluem_ip_warmup_day gauge
afluem_ip_warmup_day{ip="198.51.100.7"} 3
# HELP afluem_ip_warmup_daily_limit_messages Most messages a sending address in its warm-up may send today.
# TYPE afluem_ip_warmup_daily_limit_messages gauge
afluem_ip_warmup_daily_limit_messages{ip="198.51.100.7"} 500
# HELP afluem_ip_blocklisted 1 when the last check found the sending address on the blocklist zone, else 0.
# TYPE afluem_ip_blocklisted gauge
afluem_ip_blocklisted{ip="198.51.100.7",zone="bl.spamcop.net"} 1
# HELP afluem_certificate_expiry_timestamp_seconds Expiry of each ACME certificate the instance keeps, in Unix seconds.
# TYPE afluem_certificate_expiry_timestamp_seconds gauge
afluem_certificate_expiry_timestamp_seconds{hostname="mail.example.com"} 1.8038592e+09
# HELP afluem_queue_messages Messages in the delivery queue, by state: sending counted, queued estimated from the table's live rows in PostgreSQL's statistics, so a scrape reads no queued row.
# TYPE afluem_queue_messages gauge
afluem_queue_messages{state="queued"} 0
afluem_queue_messages{state="sending"} 0
`
	if err := testutil.GatherAndCompare(prometheus.DefaultGatherer, strings.NewReader(want),
		"afluem_ip_warmup_day", "afluem_ip_warmup_daily_limit_messages", "afluem_ip_blocklisted",
		"afluem_certificate_expiry_timestamp_seconds", "afluem_queue_messages"); err != nil {
		t.Fatal(err)
	}
}
