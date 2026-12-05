package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/afluem/afluem/internal/config"
	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/httpapi"
)

func TestDatabaseLifecycle(t *testing.T) {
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
	defer pool.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	if err := databaseReady(pool)(ctx); err == nil {
		t.Fatal("ready before migrating")
	}

	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { errs[i] = database.Migrate(ctx, pool, log) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("concurrent migrations: %v", err)
	}
	if err := databaseReady(pool)(ctx); err != nil {
		t.Fatalf("not ready after migrating: %v", err)
	}

	before := runtime.NumGoroutine()
	for range 200 {
		if err := databaseReady(pool)(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if after := runtime.NumGoroutine(); after > before+5 {
		t.Fatalf("readiness checks leak goroutines: %d before, %d after 200 checks", before, after)
	}

	if _, err := pool.Exec(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)"); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(ctx, pool, log); !errors.Is(err, database.ErrUnknownMigrations) {
		t.Fatalf("newer database: %v, want ErrUnknownMigrations", err)
	}
	if err := database.CheckKnown(ctx, pool); !errors.Is(err, database.ErrUnknownMigrations) {
		t.Fatalf("boot without migrating on a newer database: %v, want ErrUnknownMigrations", err)
	}
	if err := databaseReady(pool)(ctx); err != nil {
		t.Fatalf("a running pod must stay ready while a newer version migrates: %v", err)
	}
}

func TestServeRunsWorkersUntilShutdown(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	worker := func(ctx context.Context) error {
		<-ctx.Done()
		close(stopped)
		return nil
	}
	done := make(chan error)
	go func() { done <- serve(ctx, time.Second, log, nil, []func(context.Context) error{worker}) }()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("serve returned before its worker stopped")
	}

	failing := func(context.Context) error { return errors.New("worker failed") }
	if err := serve(context.Background(), time.Second, log, nil, []func(context.Context) error{failing}); err == nil || err.Error() != "worker failed" {
		t.Fatalf("serve = %v, want the worker's error", err)
	}
}

func TestPublicHandlerServesMCP(t *testing.T) {
	h := publicHandler(config.Config{PublicURL: "http://localhost:8080"}, httpapi.Deps{PublicURL: "http://localhost:8080"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)))
	metadata := "http://localhost:8080/.well-known/oauth-protected-resource/mcp"
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), `resource_metadata="`+metadata+`"`) {
		t.Fatalf("POST /mcp without a key: %d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"http://localhost:8080"`) {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	for _, path := range []string{"/oauth/token", "/oauth/revoke", "/oauth/register"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, path, nil))
		if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("OPTIONS %s: %d %v", path, rec.Code, rec.Header())
		}
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"redirect_uris":["javascript:alert(1)"]}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_redirect_uri"`) {
		t.Fatalf("POST /oauth/register: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPublicHandlerServesDocs(t *testing.T) {
	h := publicHandler(config.Config{PublicURL: "http://localhost:8080"}, httpapi.Deps{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/docs/" {
		t.Fatalf("GET /docs: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") || strings.Contains(rec.Body.String(), "window.__AFLUEM__") {
		t.Fatalf("GET /docs/: %d %v", rec.Code, rec.Header())
	}
}
