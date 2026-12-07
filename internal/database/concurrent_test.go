package database

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/pgtest"
)

func TestConcurrentMigrationsShareASmallPool(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	url := pgtest.URL(t) + "&pool_max_conns=2"
	pool, err := Open(ctx, url, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { errs[i] = Migrate(ctx, pool, log) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("four migrations on a pool of two connections: %v", err)
	}
	current, latest, err := Status(ctx, pool)
	if err != nil || current != latest {
		t.Fatalf("schema at %d of %d: %v", current, latest, err)
	}
}
