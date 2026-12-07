package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

func TestFindings(t *testing.T) {
	pool := connectiontest.Database(t)
	a := newAPI(t, pool)
	var empty FindingList
	a.do(http.MethodGet, "/v1/findings", "", http.StatusOK, &empty)
	if len(empty.Data) != 0 {
		t.Fatalf("a new instance has findings: %+v", empty.Data)
	}

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	const setup = "00000000-0000-0000-0000-0000000000c1"
	exec(`INSERT INTO provider_setups (id, provider, external_id, credentials, role_arn, account_id, regions, verified_at, queue_url)
		VALUES ($1, 'ses', 'afl-ext-f', 'role', 'arn:aws:iam::123456789012:role/r', '123456789012', '{us-east-1,eu-west-1}', now(), 'https://sqs.us-east-1.amazonaws.com/123456789012/q')`, setup)
	now := time.Now().UTC()
	for i, passed := range []bool{true, false, false} {
		exec(`INSERT INTO provider_check_runs (connection_id, ran_at, trigger, passed, checks) VALUES ($1, $2, 'schedule', $3, '[]')`,
			setup, now.Add(time.Duration(i-3)*time.Hour), passed)
	}
	exec(`INSERT INTO provider_region_health (connection_id, region, production, sending_enabled, enforcement_status, sent_last_24h, max_24h_send, max_send_rate, bounce_rate, complaint_rate, checked_at)
		VALUES ($1, 'us-east-1', false, true, 'PROBATION', 0, 200, 14, 0.045, 0.0001, now()),
		       ($1, 'eu-west-1', true, false, 'SHUTDOWN', 0, 50000, 14, 0.01, 0.002, now())`, setup)
	q := store.New(pool)
	add := func(mailbox string, sent, deferred int64) {
		k := rollups.Key{Bucket: now.Add(-20 * time.Minute).Truncate(rollups.Bucket), Mailbox: mailbox, SendingDomain: "example.com"}
		if err := rollups.Add(t.Context(), q, k, rollups.Counts{Sent: sent, Deferred: deferred}); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO ip_drift (kind, address, detail, since) VALUES ('missing', '203.0.113.9', 'gone', now())`)
	exec(`WITH b AS (INSERT INTO mta_bodies (id, raw) VALUES (gen_random_uuid(), 'x') RETURNING id)
		INSERT INTO mta_queue (recipient, recipient_domain, mailbox, destination, mail_from, sending_domain, pool_id, body_id)
		SELECT 'ana@example.org', 'example.org', 'other', 'example.org', 'b@bounce.example.com', 'example.com', p.id, b.id FROM ip_pools p, b WHERE p.name = 'default'`)
	add("gmail", 200, 30)
	add("yahoo", 50, 40)
	add("outlook", 300, 10)

	var l FindingList
	a.do(http.MethodGet, "/v1/findings", "", http.StatusOK, &l)
	codes := map[string]int{}
	for _, f := range l.Data {
		codes[f.Code]++
	}
	want := map[string]int{"connection_access_failed": 1, "account_sending_disabled": 1, "account_enforcement": 2,
		"account_rate_near_review": 2, "account_sandbox": 1, "mailbox_deferring": 1, "ip_missing": 1, "pool_without_sender": 1}
	for c, n := range want {
		if codes[c] != n {
			t.Errorf("%s: %d findings, want %d (all %v)", c, codes[c], n, codes)
		}
	}
	seen := map[string]bool{}
	failing := true
	for _, f := range l.Data {
		if seen[f.Id] {
			t.Errorf("id %s twice", f.Id)
		}
		seen[f.Id] = true
		if f.Severity == FindingSeverityWarn {
			failing = false
		} else if !failing {
			t.Errorf("a failing finding after a warning: %+v", f)
		}
		switch f.Code {
		case "connection_access_failed":
			if f.Subject.Type != "connection" || f.Subject.Id != setup || !f.FirstSeenAt.Before(now.Add(-90*time.Minute)) {
				t.Errorf("access finding %+v", f)
			}
		case "mailbox_deferring":
			if f.Subject.Type != "mailbox" || f.Subject.Id != "gmail" || f.Title != "Gmail deferred 15% of the last hour's mail" {
				t.Errorf("deferring finding %+v", f)
			}
		case "ip_missing":
			if f.Severity != FindingSeverityFail || f.Subject.Type != "ip" || f.Subject.Name != "203.0.113.9" {
				t.Errorf("drift finding %+v", f)
			}
		case "pool_without_sender":
			if f.Severity != FindingSeverityFail || f.Subject.Type != "pool" || f.Subject.Name != "default" {
				t.Errorf("pool finding %+v", f)
			}
		}
	}
}
