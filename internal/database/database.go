// Package database opens the PostgreSQL pool and applies migrations.
package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/afluem/afluem/db"
)

// ErrUnknownMigrations means the database was migrated by a newer afluem.
var ErrUnknownMigrations = errors.New("the database has migrations this afluem version does not know")

// connectTimeout bounds each new connection and the check in Open, so an
// unreachable host fails the boot instead of hanging it.
const connectTimeout = 10 * time.Second

// Open connects to PostgreSQL and checks the connection.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if cfg.ConnConfig.ConnectTimeout == 0 || cfg.ConnConfig.ConnectTimeout > connectTimeout {
		cfg.ConnConfig.ConnectTimeout = connectTimeout
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	return pool, nil
}

// provider returns a goose provider over pool. Close it when done: it
// owns a database/sql handle whose goroutine outlives it otherwise;
// closing it leaves the pool open.
func provider(pool *pgxpool.Pool, locked bool) (*goose.Provider, error) {
	migrations, err := fs.Sub(db.Migrations, "migrations")
	if err != nil {
		return nil, err
	}
	var opts []goose.ProviderOption
	if locked {
		locker, err := lock.NewPostgresTableLocker()
		if err != nil {
			return nil, err
		}
		opts = append(opts, goose.WithLocker(locker))
	}
	return goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), migrations, opts...)
}

// Status reports the database migration version and the newest one this
// binary carries.
func Status(ctx context.Context, pool *pgxpool.Pool) (current, latest int64, err error) {
	p, err := provider(pool, false)
	if err != nil {
		return 0, 0, err
	}
	defer p.Close()
	sources := p.ListSources()
	if len(sources) > 0 {
		latest = sources[len(sources)-1].Version
	}
	current, err = p.GetDBVersion(ctx)
	return current, latest, err
}

// CheckKnown returns ErrUnknownMigrations when a newer afluem has migrated
// the database. Migrations are forward-only, so going back to an older
// version means restoring a backup.
func CheckKnown(ctx context.Context, pool *pgxpool.Pool) error {
	current, latest, err := Status(ctx, pool)
	if err != nil {
		return fmt.Errorf("migration status: %w", err)
	}
	if current > latest {
		return fmt.Errorf("%w: database at %d, this binary knows up to %d", ErrUnknownMigrations, current, latest)
	}
	return nil
}

// Migrate applies pending migrations under a lock table, so concurrent
// processes migrate once. It refuses a database migrated past this binary.
func Migrate(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	current, latest, err := Status(ctx, pool)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if current > latest {
		return fmt.Errorf("migrate: %w: database at %d, this binary knows up to %d", ErrUnknownMigrations, current, latest)
	}
	p, err := provider(pool, true)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	defer p.Close()
	results, err := p.Up(ctx)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	for _, r := range results {
		log.InfoContext(ctx, "migration applied", "version", r.Source.Version, "file", r.Source.Path, "duration", r.Duration)
	}
	log.InfoContext(ctx, "database schema current", "version", latest)
	return nil
}
