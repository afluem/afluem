package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Has(ModeAPI) || cfg.HTTPAddr != ":8080" || cfg.AdminAddr != ":9090" || !cfg.Migrate ||
		cfg.ShutdownTimeout != 30*time.Second || cfg.LogFormat != "json" {
		t.Fatalf("defaults: %+v", cfg)
	}
}

func TestLoadModes(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_MODES": "api, worker"}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Has(ModeAPI) || !cfg.Has(ModeWorker) {
		t.Fatalf("modes %v", cfg.Modes)
	}
	cfg, err = Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_MODES": "worker"}))
	if err != nil || cfg.Has(ModeAPI) || !cfg.Has(ModeWorker) {
		t.Fatalf("worker only: %v, %v", cfg.Modes, err)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := Load(env(map[string]string{
		"AFLUEM_MODES":            "api,smtp",
		"AFLUEM_MIGRATE":          "maybe",
		"AFLUEM_SHUTDOWN_TIMEOUT": "soon",
		"AFLUEM_PUBLIC_URL":       "ftp://x",
		"AFLUEM_LOG_LEVEL":        "loud",
	}))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"AFLUEM_DATABASE_URL is required", `unknown mode "smtp"`, "AFLUEM_MIGRATE", "AFLUEM_SHUTDOWN_TIMEOUT", "AFLUEM_PUBLIC_URL", "AFLUEM_LOG_LEVEL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q:\n%v", want, err)
		}
	}
}

func TestSecretFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(path, []byte("postgres://u:p@db/afluem\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL_FILE": path}))
	if err != nil || cfg.DatabaseURL != "postgres://u:p@db/afluem" {
		t.Fatalf("cfg %q, err %v", cfg.DatabaseURL, err)
	}
}

func TestEmptyVariableFallsBackToFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(path, []byte("postgres://u:p@db/afluem"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "", "AFLUEM_DATABASE_URL_FILE": path}))
	if err != nil || cfg.DatabaseURL != "postgres://u:p@db/afluem" {
		t.Fatalf("cfg %q, err %v", cfg.DatabaseURL, err)
	}
}

func TestDatabaseURLNotEchoed(t *testing.T) {
	_, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "mysql://user:hunter2@db/x"}))
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err = %v", err)
	}
}

func TestEveryFieldIsDocumented(t *testing.T) {
	for _, v := range Vars() {
		if !strings.HasPrefix(v.Name, "AFLUEM_") || v.Doc == "" {
			t.Errorf("variable %+v needs an AFLUEM_ name and a doc tag", v)
		}
	}
	if md := Markdown(); !strings.Contains(md, "`AFLUEM_DATABASE_URL` | required") {
		t.Errorf("markdown:\n%s", md)
	}
}
