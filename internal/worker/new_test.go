package worker

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/store"
)

func TestNewReadsActiveConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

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
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := database.Migrate(ctx, pool, log); err != nil {
		t.Fatal(err)
	}

	q := store.New(pool)
	role := "arn:aws:iam::123456789012:role/afluem-observe"
	params := store.CreateProviderConnectionParams{
		Provider:   ses.Name,
		AccountID:  new("123456789012"),
		Region:     new("us-east-1"),
		RoleArn:    &role,
		ExternalID: new("afluem-ext-example"),
		QueueUrl:   new("https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events"),
	}
	active, err := q.CreateProviderConnection(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	gone, err := q.CreateProviderConnection(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.DisconnectProviderConnection(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	local, err := q.EnsureLocalConnection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := q.EnsureLocalConnection(ctx); err != nil || again != local {
		t.Fatalf("a second local connection: %v %v", again, err)
	}
	if active.Mode != "observe" {
		t.Errorf("mode %q, want observe", active.Mode)
	}

	metrics, err := ingest.NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	s := New(pool, log, metrics)
	conns, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := Connection{ID: active.ID.String(), Provider: ses.Name, Region: "us-east-1", QueueURL: *params.QueueUrl, RoleARN: role, ExternalID: "afluem-ext-example"}
	if len(conns) != 1 || conns[0] != want {
		t.Fatalf("connections %+v, want only %+v", conns, want)
	}

	src, err := s.NewSource(ctx, conns[0])
	if err != nil || src.Name() != ses.Name {
		t.Fatalf("source %v, err %v", src, err)
	}
	if _, err := s.NewSource(ctx, Connection{ID: "x", Provider: "smtp"}); err == nil {
		t.Error("built an event source for a provider without one")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url, mode) VALUES ('ses', '123456789012', 'us-east-1', 'x', 'q', 'relay')"); err == nil {
		t.Error("stored a connection in a mode other than observe or send")
	}
	if _, err := pool.Exec(ctx, "INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url, mode, smtp_host) VALUES ('smtp', '', '', '', '', 'send', 'relay.example.com')"); err != nil {
		t.Fatal(err)
	}
	if conns, err := s.List(ctx); err != nil || len(conns) != 1 {
		t.Errorf("connections %+v, %v; an SMTP relay has no event source", conns, err)
	}
}
