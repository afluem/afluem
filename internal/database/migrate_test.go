package database

import (
	"context"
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
