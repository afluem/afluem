package database

import (
	"context"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

func TestProviderChecksMigrationKeepsTheConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:18.7-trixie@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328", postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, pg)
	if err != nil {
		t.Fatal(err)
	}
	url, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	p, err := provider(pool, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.UpTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO provider_connections (provider, account_id, region, role_arn, external_id, queue_url)
		VALUES ('ses', '123456789012', 'eu-west-1', 'arn:aws:iam::123456789012:role/afluem-observe', 'afl-ext-1',
		'https://sqs.eu-west-1.amazonaws.com/123456789012/afluem-ses-events') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}

	var credentials, account, queue string
	var regions []string
	var verified bool
	if err := pool.QueryRow(ctx, `SELECT credentials, account_id, regions, queue_url, verified_at IS NOT NULL
		FROM provider_setups WHERE id = $1`, id).Scan(&credentials, &account, &regions, &queue, &verified); err != nil {
		t.Fatalf("the connection was not carried over: %v", err)
	}
	if credentials != "role" || account != "123456789012" || len(regions) != 1 || regions[0] != "eu-west-1" || !verified {
		t.Errorf("carried over as %s %s %v %v", credentials, account, regions, verified)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO delivery_events (connection_id, key, source, type, provider_message_id, recipient, occurred_at)
		VALUES ($1, 'k', 'ses', 'accepted', 'm', 'a@example.org', now())`, id); err != nil {
		t.Errorf("an insert of the previous version fails: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
		VALUES ('ses', '123456789013', 'us-east-1', 'afl-ext-2', 'https://sqs.us-east-1.amazonaws.com/123456789013/q')`); err != nil {
		t.Errorf("a connection insert of the previous version fails: %v", err)
	}
}

func TestSuppressionRecordsMigrationCarriesTheSuppressions(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:18.7-trixie@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328", postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, pg)
	if err != nil {
		t.Fatal(err)
	}
	url, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	p, err := provider(pool, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO suppressions (address, reason, evidence, created_at, lifted_at) VALUES
		('bob@example.net', 'bounced', 'dsn:5.1.1', '2026-11-20T10:00:00.123456Z', NULL),
		('carol@example.net', 'complained', 'fbl:abuse', '2026-11-20T11:00:00Z', NULL),
		('dan@example.net', 'manual', 'manual', '2026-11-20T12:00:00Z', '2026-11-21T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}

	rows, err := pool.Query(ctx, `SELECT recipient || ' ' || topic || ' ' || reason || ' ' || source || ' ' || (revoked_at IS NOT NULL) || ' ' || (occurred_at = created_at)
		FROM suppression_records WHERE tenant = 'default' ORDER BY recipient`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		got = append(got, line)
	}
	want := []string{
		"bob@example.net * hard_bounce dsn:5.1.1 false true",
		"carol@example.net * complaint fbl:abuse false true",
		"dan@example.net * manual manual true true",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("carried over:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if _, err := pool.Exec(ctx, `INSERT INTO suppressions (address, reason, evidence) VALUES ('eve@example.net', 'bounced', 'dsn:5.1.1')`); err != nil {
		t.Errorf("an insert of the previous version fails: %v", err)
	}
}

func TestMessageColumnsMigrationBackfills(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}
	ctx := context.Background()
	pg, err := postgres.Run(ctx, "postgres:18.7-trixie@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328", postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, pg)
	if err != nil {
		t.Fatal(err)
	}
	url, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	p, err := provider(pool, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	var conn string
	if err := pool.QueryRow(ctx, `INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
		VALUES ('ses', '123456789012', 'us-east-1', 'afl-ext-m', 'https://sqs.us-east-1.amazonaws.com/123456789012/q') RETURNING id`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO messages (connection_id, provider_message_id, recipient, state, external, first_event_at, last_event_at, identity, subject)
		VALUES ($1, 'm1', 'Ana@GMail.com', 'bounced', true, now(), now(), 'News@Mail.Example.com', 'Ola')`, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO delivery_events (connection_id, key, source, type, provider_message_id, recipient, occurred_at, reply_code, reply_enhanced, category)
		VALUES ($1, 'k1', 'ses', 'deferred', 'm1', 'Ana@GMail.com', now() - interval '1 hour', 451, '4.2.2', 'mailbox_full'),
		       ($1, 'k2', 'ses', 'bounced', 'm1', 'Ana@GMail.com', now(), 550, '5.1.1', 'recipient_unknown')`, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	var mailbox, domain, search, category string
	var code int
	if err := pool.QueryRow(ctx, `SELECT mailbox, sending_domain, search_text, last_reply_code, last_reply_category FROM messages`).
		Scan(&mailbox, &domain, &search, &code, &category); err != nil {
		t.Fatal(err)
	}
	if mailbox != "gmail" || domain != "mail.example.com" || code != 550 || category != "recipient_unknown" || !strings.Contains(search, "ana@gmail.com ola m1") {
		t.Errorf("backfilled %s %s %d %s %q", mailbox, domain, code, category, search)
	}
}
