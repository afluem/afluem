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

func TestLoadSendSettings(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SendBatchSize != 50 || cfg.SendMXRate != 100 ||
		cfg.SendRetryBase != time.Minute || cfg.SendGiveUpAfter != 72*time.Hour {
		t.Fatalf("send defaults: %+v", cfg)
	}
	cfg, err = Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_SEND_MX_RATE": "25", "AFLUEM_SEND_BATCH_SIZE": "10"}))
	if err != nil || cfg.SendMXRate != 25 || cfg.SendBatchSize != 10 {
		t.Fatalf("mx rate %v, batch %d, err %v", cfg.SendMXRate, cfg.SendBatchSize, err)
	}
	if cfg, err = Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_SEND_MX_RATE": "0"})); err != nil || cfg.SendMXRate != 0 {
		t.Fatalf("mx rate 0, no limit: %v, %v", cfg.SendMXRate, err)
	}
	_, err = Load(env(map[string]string{
		"AFLUEM_DATABASE_URL":    "postgres://u:p@db/afluem",
		"AFLUEM_SEND_BATCH_SIZE": "0",
		"AFLUEM_SEND_MX_RATE":    "-1",
		"AFLUEM_SEND_RETRY_MAX":  "1s",
	}))
	for _, want := range []string{"AFLUEM_SEND_BATCH_SIZE", "AFLUEM_SEND_MX_RATE", "AFLUEM_SEND_RETRY_MAX"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q: %v", want, err)
		}
	}
}

func TestAWSPrincipalARN(t *testing.T) {
	for v, ok := range map[string]bool{
		"":                                      true,
		"arn:aws:iam::111122223333:role/afluem": true,
		"arn:aws:iam::111122223333:role/ops/afluem":         true,
		"arn:aws:iam::111122223333:user/afluem":             true,
		"arn:aws:sts::111122223333:assumed-role/afluem/i-1": false,
		"afluem": false,
	} {
		_, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_AWS_PRINCIPAL_ARN": v}))
		if (err == nil) != ok {
			t.Errorf("%q: err = %v", v, err)
		}
	}
}

func TestHostname(t *testing.T) {
	for v, ok := range map[string]bool{
		"":                   true,
		"mail.example.com":   true,
		"MX1.Example.co.uk":  true,
		"localhost":          false,
		"mail_1.example.com": false,
		"-mail.example.com":  false,
		"mail.example.com.":  false,
		"203.0.113.25":       false,
	} {
		_, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_HOSTNAME": v}))
		if (err == nil) != ok {
			t.Errorf("%q: err = %v", v, err)
		}
	}
}

func TestWarmupSchedule(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"}))
	if err != nil || len(cfg.WarmupSchedule) != 17 || cfg.WarmupSchedule[0] != 50 || cfg.WarmupSchedule[16] != 4_000_000 {
		t.Fatalf("default schedule %v, %v", cfg.WarmupSchedule, err)
	}
	cfg, err = Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_WARMUP_SCHEDULE": "20, 40,80"}))
	if err != nil || len(cfg.WarmupSchedule) != 3 || cfg.WarmupSchedule[1] != 40 {
		t.Fatalf("schedule %v, %v", cfg.WarmupSchedule, err)
	}
	for _, bad := range []string{"20,,40", "20,0", "fast"} {
		if _, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_WARMUP_SCHEDULE": bad})); err == nil || !strings.Contains(err.Error(), "AFLUEM_WARMUP_SCHEDULE") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestOAuthAppsNeedIDAndSecret(t *testing.T) {
	for _, c := range []struct {
		vars map[string]string
		ok   bool
	}{
		{map[string]string{}, true},
		{map[string]string{"AFLUEM_GITHUB_CLIENT_ID": "Iv1.a", "AFLUEM_GITHUB_CLIENT_SECRET": "s"}, true},
		{map[string]string{"AFLUEM_GITHUB_CLIENT_ID": "Iv1.a"}, false},
		{map[string]string{"AFLUEM_GOOGLE_CLIENT_SECRET": "s"}, false},
		{map[string]string{"AFLUEM_GOOGLE_CLIENT_ID": "1.apps.googleusercontent.com", "AFLUEM_GOOGLE_CLIENT_SECRET": "s"}, true},
	} {
		c.vars["AFLUEM_DATABASE_URL"] = "postgres://u:p@db/afluem"
		cfg, err := Load(env(c.vars))
		if (err == nil) != c.ok {
			t.Errorf("%v: err = %v", c.vars, err)
		}
		if err == nil && cfg.GitHubClientSecret != c.vars["AFLUEM_GITHUB_CLIENT_SECRET"] {
			t.Errorf("%v: secret %q", c.vars, cfg.GitHubClientSecret)
		}
	}
}

func TestSubmissionMode(t *testing.T) {
	key := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	base := func(extra map[string]string) map[string]string {
		m := map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_MODES": "submission"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	cfg, err := Load(env(base(map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key})))
	if err != nil || !cfg.Has(ModeSubmission) || cfg.Has(ModeAPI) {
		t.Fatalf("submission: %v %v", cfg.Modes, err)
	}
	if cfg.SubmissionAddr != ":587" || cfg.ACMEHTTPAddr != ":80" || cfg.ACMEDirectory != "https://acme-v02.api.letsencrypt.org/directory" || cfg.ACMEEmail != "" {
		t.Fatalf("defaults %+v", cfg)
	}
	for name, extra := range map[string]map[string]string{
		"no hostname":    {"AFLUEM_SECRET_KEY": key},
		"no secret key":  {"AFLUEM_HOSTNAME": "mail.example.com"},
		"http directory": {"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key, "AFLUEM_ACME_DIRECTORY": "http://ca.example.com/dir"},
	} {
		if _, err := Load(env(base(extra))); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	if _, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"})); err != nil {
		t.Errorf("api without a hostname: %v", err)
	}
}

func TestReportsRetentionCoversTheFiveMinuteCounters(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"}))
	if err != nil || cfg.ReportsRetention != 396*24*time.Hour {
		t.Fatalf("default retention %v, %v; want 396 days", cfg.ReportsRetention, err)
	}
	if _, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_REPORTS_RETENTION": "359h"})); err == nil || !strings.Contains(err.Error(), "AFLUEM_REPORTS_RETENTION") {
		t.Errorf("a retention shorter than the 5-minute counters: %v", err)
	}
	if _, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_REPORTS_RETENTION": "2160h"})); err != nil {
		t.Errorf("90 days: %v", err)
	}
}

func TestRequestLogBodyLimitIsBetweenZeroAndOneMebibyte(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"}))
	if err != nil || cfg.RequestLogBodyLimit != 16384 {
		t.Fatalf("default limit %d, %v; want 16384", cfg.RequestLogBodyLimit, err)
	}
	for v, ok := range map[string]bool{"0": true, "1048576": true, "-1": false, "1048577": false} {
		_, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_REQUEST_LOG_BODY_LIMIT": v}))
		if (err == nil) != ok || (err != nil && !strings.Contains(err.Error(), "AFLUEM_REQUEST_LOG_BODY_LIMIT")) {
			t.Errorf("limit %s: %v", v, err)
		}
	}
}
