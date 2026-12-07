package database

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/pgtest"
)

func TestMigrationsGiveUpOnABusyLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	url := pgtest.URL(t)
	pool, err := Open(ctx, url, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if got := pool.Config().MaxConns; got != 3 {
		t.Fatalf("max connections %d, want 3", got)
	}
	conns := migrationDB(pool)
	defer conns.Close()
	var lockTimeout, statementTimeout string
	if err := conns.QueryRowContext(ctx, "SELECT current_setting('lock_timeout'), current_setting('statement_timeout')").Scan(&lockTimeout, &statementTimeout); err != nil {
		t.Fatal(err)
	}
	if lockTimeout != "5s" || statementTimeout != "30min" {
		t.Fatalf("lock_timeout %s, statement_timeout %s", lockTimeout, statementTimeout)
	}
	p, err := provider(pool, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	sources := p.ListSources()
	before := sources[len(sources)-2].Version
	if _, err := p.UpTo(ctx, before); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DO $$
DECLARE t text;
BEGIN
	FOR t IN SELECT quote_ident(tablename) FROM pg_tables WHERE schemaname = 'public' AND tablename NOT LIKE 'goose%' LOOP
		EXECUTE 'LOCK TABLE ' || t || ' IN ACCESS SHARE MODE';
	END LOOP;
END $$`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err = Migrate(ctx, pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "55P03") || !strings.Contains(err.Error(), "lock timeout") {
		t.Fatalf("the last migration behind an open transaction: %v", err)
	}
	if took := time.Since(start); took > MigrationLockTimeout+10*time.Second {
		t.Fatalf("gave up after %s, want about %s", took, MigrationLockTimeout)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := p.GetDBVersion(ctx)
	if err != nil || current != before {
		t.Fatalf("version %d after the failed migration, want %d: %v", current, before, err)
	}
}
