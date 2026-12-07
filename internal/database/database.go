// Package database opens the PostgreSQL pool and applies migrations.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/afluem/afluem/db"
	"github.com/afluem/afluem/internal/store"
)

// ErrUnknownMigrations means the database was migrated by a newer afluem.
var ErrUnknownMigrations = errors.New("the database has migrations this afluem version does not know")

// connectTimeout bounds each new connection and the check in Open, so an
// unreachable host fails the boot instead of hanging it.
const connectTimeout = 10 * time.Second

// migrateConns is how many connections a migration run opens: the one
// goose holds for the run and one for its lock table's heartbeat.
const migrateConns = 2

// Migration timeouts: the session settings of the connections that apply
// migrations. A statement waits at most MigrationLockTimeout for a lock,
// so a migration queued behind a long transaction fails, and the boot
// with it, instead of holding every query behind its own lock request;
// the next start retries it. MigrationStatementTimeout bounds one
// statement, such as an index built CONCURRENTLY on a large table.
const (
	MigrationLockTimeout      = 5 * time.Second
	MigrationStatementTimeout = 30 * time.Minute
)

// Open connects to PostgreSQL with a pool of at most maxConns
// connections, pgx's default when maxConns is below 1, and checks the
// connection.
func Open(ctx context.Context, url string, maxConns int) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if cfg.ConnConfig.ConnectTimeout == 0 || cfg.ConnConfig.ConnectTimeout > connectTimeout {
		cfg.ConnConfig.ConnectTimeout = connectTimeout
	}
	if maxConns > 0 {
		cfg.MaxConns = int32(min(maxConns, math.MaxInt32)) //nolint:gosec // G115: clamped to int32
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
// closing it leaves the pool open. A locked provider opens its own
// connections with the pool's settings instead of borrowing the pool's:
// goose holds one connection for the whole run and its lock table needs
// another, so runs sharing a pool of N connections each held one and
// waited forever for a second once N ran at once. Those connections set
// MigrationLockTimeout and MigrationStatementTimeout.
func provider(pool *pgxpool.Pool, locked bool) (*goose.Provider, error) {
	migrations, err := fs.Sub(db.Migrations, "migrations")
	if err != nil {
		return nil, err
	}
	if !locked {
		return goose.NewProvider(goose.DialectPostgres, stdlib.OpenDBFromPool(pool), migrations)
	}
	locker, err := lock.NewPostgresTableLocker()
	if err != nil {
		return nil, err
	}
	conns := migrationDB(pool)
	p, err := goose.NewProvider(goose.DialectPostgres, conns, migrations, goose.WithLocker(locker))
	if err != nil {
		_ = conns.Close()
		return nil, err
	}
	return p, nil
}

// migrationDB opens the connections that apply migrations, with the
// pool's settings plus MigrationLockTimeout and MigrationStatementTimeout.
func migrationDB(pool *pgxpool.Pool) *sql.DB {
	cc := pool.Config().ConnConfig.Copy()
	if cc.RuntimeParams == nil {
		cc.RuntimeParams = map[string]string{}
	}
	cc.RuntimeParams["lock_timeout"] = strconv.FormatInt(MigrationLockTimeout.Milliseconds(), 10)
	cc.RuntimeParams["statement_timeout"] = strconv.FormatInt(MigrationStatementTimeout.Milliseconds(), 10)
	conns := stdlib.OpenDB(*cc)
	conns.SetMaxOpenConns(migrateConns)
	return conns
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

// Size answers the name of the database and its size in bytes.
func Size(ctx context.Context, db store.DBTX) (string, int64, error) {
	row, err := store.New(db).DatabaseSize(ctx)
	if err != nil {
		return "", 0, fmt.Errorf("database: size: %w", err)
	}
	return row.Name, row.SizeBytes, nil
}
