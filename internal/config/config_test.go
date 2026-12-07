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
	if !cfg.Has(ModeEdge) || !cfg.Has(ModeJobs) || cfg.Has(ModeDelivery) || cfg.Has(ModeTrack) || cfg.Submission() ||
		cfg.HTTPAddr != ":8080" || cfg.AdminAddr != ":9090" || cfg.TrackAddr != ":8081" || cfg.TrackTLSAddr != "" || !cfg.Migrate ||
		cfg.ShutdownTimeout != 30*time.Second || cfg.LogFormat != "json" {
		t.Fatalf("defaults: %+v", cfg)
	}
}

func TestLoadModes(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_MODES": "edge, jobs"}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Has(ModeEdge) || !cfg.Has(ModeJobs) {
		t.Fatalf("modes %v", cfg.Modes)
	}
	cfg, err = Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_MODES": "jobs"}))
	if err != nil || cfg.Has(ModeEdge) || !cfg.Has(ModeJobs) {
		t.Fatalf("jobs only: %v, %v", cfg.Modes, err)
	}
	for _, old := range []string{"api", "worker", "submission"} {
		_, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_MODES": old}))
		if err == nil || !strings.Contains(err.Error(), `unknown role "`+old+`"; available: edge, jobs, delivery, track`) {
			t.Errorf("the removed mode %s: %v", old, err)
		}
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := Load(env(map[string]string{
		"AFLUEM_MODES":            "edge,smtp",
		"AFLUEM_MIGRATE":          "maybe",
		"AFLUEM_SHUTDOWN_TIMEOUT": "soon",
		"AFLUEM_PUBLIC_URL":       "ftp://x",
		"AFLUEM_LOG_LEVEL":        "loud",
	}))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{"AFLUEM_DATABASE_URL is required", `unknown role "smtp"`, "AFLUEM_MIGRATE", "AFLUEM_SHUTDOWN_TIMEOUT", "AFLUEM_PUBLIC_URL", "AFLUEM_LOG_LEVEL"} {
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
	if cfg.SendBatchSize != 100 || cfg.SendMXRate != 300 ||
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

func TestRoleRequirements(t *testing.T) {
	key := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	load := func(modes string, extra map[string]string) (Config, error) {
		m := map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_MODES": modes}
		for k, v := range extra {
			m[k] = v
		}
		return Load(env(m))
	}
	hostName = func() (string, error) { return "ip-10-0-0-5", nil }
	t.Cleanup(func() { hostName = os.Hostname })

	cfg, err := load("delivery", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key})
	if err != nil || !cfg.Has(ModeDelivery) || cfg.Has(ModeEdge) || cfg.NodeID != "ip-10-0-0-5" {
		t.Fatalf("delivery: %v %q %v", cfg.Modes, cfg.NodeID, err)
	}
	if cfg.InboundAddr != ":25" || cfg.ACMEHTTPAddr != ":80" || cfg.HTTPSAddr != ":443" || cfg.ACMEDirectory != "https://acme-v02.api.letsencrypt.org/directory" || cfg.ACMEEmail != "" {
		t.Fatalf("defaults %+v", cfg)
	}
	cfg, err = load("delivery", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key, "AFLUEM_NODE_ID": "mta-1"})
	if err != nil || cfg.NodeID != "mta-1" {
		t.Fatalf("named node: %q %v", cfg.NodeID, err)
	}

	cfg, err = load("edge", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key})
	if err != nil || !cfg.Submission() || cfg.SubmissionHostname != "mail.example.com" || cfg.SubmissionAddr != ":587" {
		t.Fatalf("edge on a single host: %v %q %v", cfg.Submission(), cfg.SubmissionHostname, err)
	}
	cfg, err = load("edge", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SUBMISSION_HOSTNAME": "smtp.example.com", "AFLUEM_SECRET_KEY": key})
	if err != nil || cfg.SubmissionHostname != "smtp.example.com" {
		t.Fatalf("edge with its own name: %q %v", cfg.SubmissionHostname, err)
	}
	cfg, err = load("edge", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com"})
	if err != nil || cfg.Submission() {
		t.Fatalf("edge with a hostname and no key runs submission: %v %v", cfg.Submission(), err)
	}
	if cfg, err := load("edge,jobs,delivery,track", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key}); err != nil || !cfg.Has(ModeTrack) {
		t.Fatalf("every role: %v", err)
	}

	for name, c := range map[string]struct {
		modes string
		extra map[string]string
		want  []string
	}{
		"delivery alone": {"delivery", nil, []string{
			"AFLUEM_HOSTNAME is required by the delivery role", "AFLUEM_SECRET_KEY is required by the delivery role",
		}},
		"edge with a submission name": {"edge", map[string]string{"AFLUEM_SUBMISSION_HOSTNAME": "smtp.example.com"}, []string{
			"AFLUEM_SECRET_KEY is required by the edge role",
		}},
		"track": {"track", nil, []string{"AFLUEM_SECRET_KEY is required by the track role"}},
		"bad node": {"delivery", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key, "AFLUEM_NODE_ID": "mta 1"}, []string{
			"AFLUEM_NODE_ID must be",
		}},
		"bad submission name": {"edge", map[string]string{"AFLUEM_SUBMISSION_HOSTNAME": "smtp", "AFLUEM_SECRET_KEY": key}, []string{
			"AFLUEM_SUBMISSION_HOSTNAME is not a fully qualified name",
		}},
		"http directory": {"delivery", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key, "AFLUEM_ACME_DIRECTORY": "http://ca.example.com/dir"}, []string{
			"AFLUEM_ACME_DIRECTORY",
		}},
	} {
		_, err := load(c.modes, c.extra)
		for _, w := range c.want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %v, want %q", name, err, w)
			}
		}
	}

	hostName = func() (string, error) { return "", errors.New("no host name") }
	if _, err := load("delivery", map[string]string{"AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": key}); err == nil ||
		!strings.Contains(err.Error(), "AFLUEM_NODE_ID is required by the delivery role") {
		t.Errorf("delivery without a host name: %v", err)
	}
	if _, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"})); err != nil {
		t.Errorf("the default roles need nothing but the database: %v", err)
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

func TestSendingTimeoutCoversAnAttempt(t *testing.T) {
	_, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_SEND_SENDING_TIMEOUT": "5m"}))
	if err == nil || !strings.Contains(err.Error(), "AFLUEM_SEND_SENDING_TIMEOUT must be at least 9m0s") {
		t.Fatalf("a lease shorter than an attempt: %v", err)
	}
	if cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_SEND_SENDING_TIMEOUT": "9m"})); err != nil || cfg.SendSendingTimeout != MinSendingTimeout {
		t.Fatalf("the shortest lease: %v, %v", cfg.SendSendingTimeout, err)
	}
}

func TestMessageRetention(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"}))
	if err != nil || cfg.MessageRetention != 30*24*time.Hour {
		t.Fatalf("default: %v, %v", cfg.MessageRetention, err)
	}
	for _, bad := range []map[string]string{
		{"AFLUEM_MESSAGE_RETENTION": "24h"},
		{"AFLUEM_MESSAGE_RETENTION": "168h", "AFLUEM_SEND_GIVE_UP_AFTER": "200h"},
	} {
		bad["AFLUEM_DATABASE_URL"] = "postgres://u:p@db/afluem"
		if _, err := Load(env(bad)); err == nil || !strings.Contains(err.Error(), "AFLUEM_MESSAGE_RETENTION must be at least 168h and longer than AFLUEM_SEND_GIVE_UP_AFTER") {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

func TestTrustedProxies(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_TRUSTED_PROXIES": "10.0.0.0/16, 192.0.2.7, 2001:db8::/32"}))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.0.0/16", "192.0.2.7/32", "2001:db8::/32"}
	if len(cfg.TrustedProxies) != len(want) {
		t.Fatalf("proxies %v", cfg.TrustedProxies)
	}
	for i, p := range cfg.TrustedProxies {
		if p.String() != want[i] {
			t.Errorf("proxy %d = %s, want %s", i, p, want[i])
		}
	}
	if _, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_TRUSTED_PROXIES": "lb.example.com"})); err == nil ||
		!strings.Contains(err.Error(), `AFLUEM_TRUSTED_PROXIES: "lb.example.com" is not an address or a CIDR range`) {
		t.Fatalf("a name: %v", err)
	}
}

func TestDatabaseConnsFollowTheRoles(t *testing.T) {
	for _, c := range []struct {
		vars map[string]string
		want int
	}{
		{map[string]string{}, 32},
		{map[string]string{"AFLUEM_MODES": "edge"}, 12},
		{map[string]string{"AFLUEM_MODES": "track", "AFLUEM_SECRET_KEY": testKey}, 6},
		{map[string]string{"AFLUEM_MODES": "edge,jobs,delivery,track", "AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": testKey, "AFLUEM_NODE_ID": "mta-1"}, 91},
		{map[string]string{"AFLUEM_MODES": "delivery", "AFLUEM_HOSTNAME": "mail.example.com", "AFLUEM_SECRET_KEY": testKey, "AFLUEM_NODE_ID": "mta-1", "AFLUEM_SEND_BATCH_SIZE": "200"}, 107},
		{map[string]string{"AFLUEM_DATABASE_MAX_CONNS": "8"}, 8},
	} {
		c.vars["AFLUEM_DATABASE_URL"] = "postgres://u:p@db/afluem"
		cfg, err := Load(env(c.vars))
		if err != nil {
			t.Fatalf("%v: %v", c.vars, err)
		}
		if got := cfg.DatabaseConns(); got != c.want {
			t.Errorf("%v: %d connections, want %d", c.vars, got, c.want)
		}
	}
}

func TestSMTPSessionLimits(t *testing.T) {
	cfg, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem"}))
	if err != nil || cfg.SMTPMaxSessionsPerIP != 20 {
		t.Fatalf("default %d: %v", cfg.SMTPMaxSessionsPerIP, err)
	}
	if _, err := Load(env(map[string]string{"AFLUEM_DATABASE_URL": "postgres://u:p@db/afluem", "AFLUEM_SMTP_MAX_SESSIONS_PER_IP": "1001"})); err == nil ||
		!strings.Contains(err.Error(), "AFLUEM_SMTP_MAX_SESSIONS_PER_IP must be from 1 to 1000") {
		t.Fatalf("per IP above the total: %v", err)
	}
}

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
