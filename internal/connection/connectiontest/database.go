package connectiontest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/pgtest"
)

// MaxClockSkew is how far the database container's clock may be from the
// host's: tests compare times the code takes from the host's clock with
// the database's now().
const MaxClockSkew = 2 * time.Second

// Database starts PostgreSQL in Docker, migrates it and returns its pool,
// closed and removed when t ends. It skips t under -short, and fails t
// when the container's clock is more than MaxClockSkew from the host's.
func Database(t testing.TB) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := database.Open(ctx, pgtest.URL(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	skew, err := clockSkew(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkClock(skew); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, pool, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	return pool
}

// clockSkew returns how far the database's clock is ahead of this
// process's (negative when behind), measured against the middle of the
// round trip.
func clockSkew(ctx context.Context, pool *pgxpool.Pool) (time.Duration, error) {
	before := time.Now()
	var db time.Time
	if err := pool.QueryRow(ctx, `SELECT now()`).Scan(&db); err != nil {
		return 0, fmt.Errorf("database clock: %w", err)
	}
	return skewOf(db, before, time.Now()), nil
}

func skewOf(db, before, after time.Time) time.Duration {
	return db.Sub(before.Add(after.Sub(before) / 2))
}

func checkClock(skew time.Duration) error {
	if skew.Abs() <= MaxClockSkew {
		return nil
	}
	return fmt.Errorf("the database clock is %s off the host clock (more than %s), so tests that compare the two fail; "+
		"Docker Desktop's VM clock drifts after the host sleeps: restart Docker Desktop", skew.Round(time.Second), MaxClockSkew)
}
