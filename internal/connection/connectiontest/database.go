package connectiontest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/afluem/afluem/internal/database"
)

// MaxClockSkew is how far the database's clock may be from the test's
// before Database fails: the code under test passes its own time to
// queries, while fixtures and column defaults use the database's now().
const MaxClockSkew = 2 * time.Second

// Database starts PostgreSQL in Docker, migrates it and returns its pool,
// closed and removed when t ends. It skips t under -short, and fails t
// when the container's clock is more than MaxClockSkew from the host's.
func Database(t testing.TB) *pgxpool.Pool {
	t.Helper()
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
	pool, err := database.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	before := time.Now()
	var dbNow time.Time
	if err := pool.QueryRow(ctx, `SELECT now()`).Scan(&dbNow); err != nil {
		t.Fatal(err)
	}
	if err := checkClock(dbNow, before, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, pool, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	return pool
}

func checkClock(dbNow, before, after time.Time) error {
	skew := dbNow.Sub(before.Add(after.Sub(before) / 2))
	if skew.Abs() <= MaxClockSkew {
		return nil
	}
	return fmt.Errorf("the database clock is %s off the host clock (more than %s), so tests that compare the two fail; "+
		"Docker Desktop's VM clock drifts after the host sleeps: restart Docker Desktop", skew.Round(time.Second), MaxClockSkew)
}
