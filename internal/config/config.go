// Package config loads the instance configuration from AFLUEM_* environment
// variables. The Config struct is the single source of the variable names,
// defaults and descriptions: the loader, the validation, the docs page and
// .env.example are all derived from its tags.
package config

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/secrets"
)

// Config is the configuration of one afluem process.
type Config struct {
	Modes               []string      `env:"AFLUEM_MODES" default:"api" doc:"Comma-separated roles this process runs. Available: api (the public API and the console), worker (reads the events of every provider connection into the database and sends the outbox through the connections in send mode), submission (takes mail over SMTP on AFLUEM_SUBMISSION_ADDR and asynchronous bounces on AFLUEM_INBOUND_ADDR, with an ACME certificate for AFLUEM_HOSTNAME; needs AFLUEM_HOSTNAME and AFLUEM_SECRET_KEY)."`
	HTTPAddr            string        `env:"AFLUEM_HTTP_ADDR" default:":8080" doc:"Address of the public server: the API under /v1 and the console."`
	AdminAddr           string        `env:"AFLUEM_ADMIN_ADDR" default:":9090" doc:"Address of the admin server: /livez, /readyz and /metrics. Do not expose it publicly."`
	PublicURL           string        `env:"AFLUEM_PUBLIC_URL" default:"http://localhost:8080" doc:"URL where users reach this instance, used in links the instance generates."`
	DatabaseURL         string        `env:"AFLUEM_DATABASE_URL" required:"true" secret:"true" doc:"PostgreSQL connection URL, such as postgres://afluem:secret@db:5432/afluem."`
	Migrate             bool          `env:"AFLUEM_MIGRATE" default:"true" doc:"Apply pending database migrations at boot. Set false when a separate job runs afluem migrate."`
	LogLevel            string        `env:"AFLUEM_LOG_LEVEL" default:"info" doc:"Minimum log level: debug, info, warn or error."`
	LogFormat           string        `env:"AFLUEM_LOG_FORMAT" default:"json" doc:"Log format: json or text."`
	OTelEndpoint        string        `env:"AFLUEM_OTEL_ENDPOINT" doc:"OTLP/HTTP endpoint for traces, such as http://otel-collector:4318. Empty disables tracing."`
	ShutdownTimeout     time.Duration `env:"AFLUEM_SHUTDOWN_TIMEOUT" default:"30s" doc:"How long to wait for in-flight requests when stopping."`
	Hostname            string        `env:"AFLUEM_HOSTNAME" doc:"The instance's fully qualified name, such as mail.example.com: the name in HELO and EHLO, the name under which the instance keeps the SPF record every domain includes (_spf.mail.example.com), and the target of each domain's bounce CNAME. Each sending address is named under it (o1.mail.example.com), and that name is its reverse DNS and its HELO."`
	EC2Interface        string        `env:"AFLUEM_EC2_NETWORK_INTERFACE" doc:"The Amazon EC2 network interface Add IP gives sending addresses to, such as eni-0123456789abcdef0. Empty reads the instance's primary interface from the instance metadata."`
	SecretKey           string        `env:"AFLUEM_SECRET_KEY" secret:"true" doc:"32 random bytes in base64, such as the output of openssl rand -base64 32. The instance seals DKIM private keys with it before storing them, so a copy of the database alone does not reveal them; adding a domain needs it. Keep it apart from database backups: losing it loses every domain's signing key."`
	SubmissionAddr      string        `env:"AFLUEM_SUBMISSION_ADDR" default:":587" doc:"Address of the SMTP submission listener of the submission mode. Clients send STARTTLS, then AUTH PLAIN or LOGIN with any username and an API key as the password."`
	InboundAddr         string        `env:"AFLUEM_INBOUND_ADDR" default:":25" doc:"Address of the inbound SMTP listener of the submission mode. It takes the bounces that receiving servers send later to the return path of a message the instance sent, under bounce.DOMAIN, the DMARC aggregate reports sent to dmarc at AFLUEM_HOSTNAME, and the feedback loop complaints sent to fbl at AFLUEM_HOSTNAME or to the return path, so port 25 of AFLUEM_HOSTNAME must be reachable from the internet."`
	ACMEHTTPAddr        string        `env:"AFLUEM_ACME_HTTP_ADDR" default:":80" doc:"Address where the submission mode answers ACME HTTP-01 challenges. The CA connects to port 80 of AFLUEM_HOSTNAME, so it must reach this address, unless it reaches AFLUEM_HTTPS_ADDR on port 443 for TLS-ALPN-01."`
	HTTPSAddr           string        `env:"AFLUEM_HTTPS_ADDR" default:":443" doc:"Address of the HTTPS listener of the submission mode. It serves the MTA-STS policy of the instance's inbound at mta-sts.AFLUEM_HOSTNAME, with an ACME certificate issued once that name resolves to an address of AFLUEM_HOSTNAME, and answers ACME TLS-ALPN-01 challenges; senders fetch the policy on port 443."`
	ACMEEmail           string        `env:"AFLUEM_ACME_EMAIL" doc:"Email address of the ACME account, for the CA's notices. Empty registers the account without one."`
	ACMEDirectory       string        `env:"AFLUEM_ACME_DIRECTORY" default:"https://acme-v02.api.letsencrypt.org/directory" doc:"Directory URL of the ACME CA. The default is Let's Encrypt; its staging directory is https://acme-staging-v02.api.letsencrypt.org/directory."`
	TLSReportFrom       string        `env:"AFLUEM_TLSRPT_FROM" doc:"Address that SMTP TLS reports (RFC 8460) come from, such as tlsrpt@example.com, on a sending domain. When set, the worker counts the TLS result of every session to an MX and, after each UTC day, sends the day's report to each recipient domain whose _smtp._tls record names a mailto or https rua. Empty sends no reports."`
	WebhookAllowPrivate bool          `env:"AFLUEM_WEBHOOK_ALLOW_PRIVATE" default:"false" doc:"Let webhook endpoints be private addresses (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7), after DNS resolution, for endpoints on the instance's own network. Loopback, link-local and multicast addresses stay refused."`
	SpamhausDQSKey      string        `env:"AFLUEM_SPAMHAUS_DQS_KEY" doc:"Key of the Spamhaus Data Query Service. Spamhaus answers no data to queries from Amazon's resolvers, so without the key sending addresses are checked against SpamCop, Barracuda and PSBL only."`
	GitHubClientID      string        `env:"AFLUEM_GITHUB_CLIENT_ID" doc:"Client ID of the GitHub OAuth app that signs people in to the console. Its callback URL is AFLUEM_PUBLIC_URL followed by /v1/auth/github/callback. Empty hides Continue with GitHub."`
	GitHubClientSecret  string        `env:"AFLUEM_GITHUB_CLIENT_SECRET" secret:"true" doc:"Client secret of the GitHub OAuth app."`
	GoogleClientID      string        `env:"AFLUEM_GOOGLE_CLIENT_ID" doc:"Client ID of the Google OAuth client, of type web application, that signs people in to the console. Its authorized redirect URI is AFLUEM_PUBLIC_URL followed by /v1/auth/google/callback. Empty hides Continue with Google."`
	GoogleClientSecret  string        `env:"AFLUEM_GOOGLE_CLIENT_SECRET" secret:"true" doc:"Client secret of the Google OAuth client."`
	AWSPrincipalARN     string        `env:"AFLUEM_AWS_PRINCIPAL_ARN" doc:"ARN of the IAM role or user whose credentials the instance uses to assume the roles of provider connections, as their trust policies name it, such as arn:aws:iam::111122223333:role/afluem. Empty asks sts:GetCallerIdentity once and turns an assumed-role session into its role, which drops a role path."`

	SendBatchSize          int           `env:"AFLUEM_SEND_BATCH_SIZE" default:"50" doc:"Outbox messages a worker claims for one connection at a time, and queued messages it delivers to MX hosts at once."`
	SendPollInterval       time.Duration `env:"AFLUEM_SEND_POLL_INTERVAL" default:"1s" doc:"How often a worker looks for outbox and queued messages that are due."`
	SendConcurrency        int           `env:"AFLUEM_SEND_CONCURRENCY" default:"4" doc:"Messages a worker sends at once through one connection, and the SMTP sessions it keeps open to one relay."`
	SendRate               float64       `env:"AFLUEM_SEND_RATE" default:"10" doc:"Messages per second through one connection, shared by every worker, when the connection sets no rate of its own. Through Amazon SES it stays at or below 80% of the account's max send rate when that is known."`
	SendMXRate             int           `env:"AFLUEM_SEND_MX_RATE" default:"100" doc:"Messages per second the instance delivers to MX hosts, over every worker; 0 sets no limit."`
	SendDomainRate         float64       `env:"AFLUEM_SEND_DOMAIN_RATE" default:"5" doc:"Messages per second from one worker to one recipient domain through one connection."`
	SendRetryBase          time.Duration `env:"AFLUEM_SEND_RETRY_BASE" default:"1m" doc:"Wait before the first retry of a message the provider or the receiving server deferred; each retry doubles it, with jitter."`
	SendRetryMax           time.Duration `env:"AFLUEM_SEND_RETRY_MAX" default:"1h" doc:"Longest wait between two tries of one message."`
	SendGiveUpAfter        time.Duration `env:"AFLUEM_SEND_GIVE_UP_AFTER" default:"72h" doc:"Age at which a message that keeps being deferred fails instead of being retried; the instance's own delivery records it as an expired bounce (4.4.7)."`
	SendSendingTimeout     time.Duration `env:"AFLUEM_SEND_SENDING_TIMEOUT" default:"10m" doc:"How long a message may stay claimed by a worker, in the outbox or the delivery queue, before another worker retries it, as after a crash."`
	SendPauseWindow        time.Duration `env:"AFLUEM_SEND_PAUSE_WINDOW" default:"24h" doc:"Rolling window over which the bounce and complaint rates of a connection are computed."`
	SendPauseMinSent       int           `env:"AFLUEM_SEND_PAUSE_MIN_SENT" default:"200" doc:"Messages a connection must have sent in the window before its rates can pause it."`
	SendPauseBounceRate    float64       `env:"AFLUEM_SEND_PAUSE_BOUNCE_RATE" default:"0.05" doc:"Bounce rate, as a fraction, above which a connection stops sending until a person resumes it. Amazon SES reviews an account at 0.05."`
	SendPauseComplaintRate float64       `env:"AFLUEM_SEND_PAUSE_COMPLAINT_RATE" default:"0.001" doc:"Complaint rate, as a fraction, above which a connection stops sending until a person resumes it. Amazon SES reviews an account at 0.001."`
	ReportsRetention       time.Duration `env:"AFLUEM_REPORTS_RETENTION" default:"9504h" doc:"How long the hourly delivery, reply and IP counters behind reports stay, 396 days (13 months) by default; the 5-minute counters stay 15 days, then become hourly."`
	WarmupSchedule         []int         `env:"AFLUEM_WARMUP_SCHEDULE" default:"50,100,500,1000,5000,10000,20000,40000,70000,100000,150000,250000,400000,600000,1000000,2000000,4000000" doc:"Comma-separated most messages a new sending address may send on each UTC day of its warm-up, from the day it starts; after the last day it sends without a limit. The default is the generic schedule of Twilio SendGrid."`
}

// Modes a process can run.
const (
	ModeAPI        = "api"
	ModeWorker     = "worker"
	ModeSubmission = "submission"
)

var knownModes = []string{ModeAPI, ModeWorker, ModeSubmission}

var hostnamePattern = regexp.MustCompile(`^(?i)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

var principalARN = regexp.MustCompile(`^arn:aws[a-z-]*:iam::[0-9]{12}:(role|user)/[\w+=,.@/-]{1,512}$`)

// ErrInvalid wraps every configuration error.
var ErrInvalid = errors.New("invalid configuration")

// Var describes one environment variable.
type Var struct {
	Name     string
	Default  string
	Required bool
	Secret   bool
	Doc      string
}

// Vars returns the variables Config reads, in declaration order.
func Vars() []Var {
	t := reflect.TypeFor[Config]()
	vars := make([]Var, 0, t.NumField())
	for f := range t.Fields() {
		vars = append(vars, Var{
			Name:     f.Tag.Get("env"),
			Default:  f.Tag.Get("default"),
			Required: f.Tag.Get("required") == "true",
			Secret:   f.Tag.Get("secret") == "true",
			Doc:      f.Tag.Get("doc"),
		})
	}
	return vars
}

// Load reads the configuration with lookup, which is os.LookupEnv in
// production. A secret variable can instead name a file in NAME_FILE, as
// Docker and Kubernetes secrets do. Every problem is reported at once.
func Load(lookup func(string) (string, bool)) (Config, error) {
	var cfg Config
	var errs []error
	v := reflect.ValueOf(&cfg).Elem()
	for i, f := range slices.Collect(v.Type().Fields()) {
		name := f.Tag.Get("env")
		raw, ok := lookup(name)
		if (!ok || raw == "") && f.Tag.Get("secret") == "true" {
			if path, has := lookup(name + "_FILE"); has {
				b, err := os.ReadFile(path) //nolint:gosec // G304: the path is the operator's own *_FILE variable
				if err != nil {
					errs = append(errs, fmt.Errorf("%s_FILE: %w", name, err))
					continue
				}
				raw, ok = strings.TrimSpace(string(b)), true
			}
		}
		if !ok || raw == "" {
			if f.Tag.Get("required") == "true" {
				errs = append(errs, fmt.Errorf("%s is required", name))
				continue
			}
			raw = f.Tag.Get("default")
		}
		if err := set(v.Field(i), raw); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	errs = append(errs, cfg.validate()...)
	if len(errs) > 0 {
		return Config{}, fmt.Errorf("%w: %w", ErrInvalid, errors.Join(errs...))
	}
	return cfg, nil
}

func set(field reflect.Value, raw string) error {
	switch field.Interface().(type) {
	case string:
		field.SetString(raw)
	case bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("%q is not true or false", raw)
		}
		field.SetBool(b)
	case int:
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return fmt.Errorf("%q is not a whole number above 0", raw)
		}
		field.SetInt(int64(n))
	case float64:
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
			return fmt.Errorf("%q is not a number above 0", raw)
		}
		field.SetFloat(f)
	case time.Duration:
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			return fmt.Errorf("%q is not a duration such as 30s", raw)
		}
		field.SetInt(int64(d))
	case []int:
		var items []int
		for item := range strings.SplitSeq(raw, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(item))
			if err != nil || n <= 0 {
				return fmt.Errorf("%q is not a comma-separated list of whole numbers above 0", raw)
			}
			items = append(items, n)
		}
		field.Set(reflect.ValueOf(items))
	case []string:
		var items []string
		for item := range strings.SplitSeq(raw, ",") {
			if item = strings.TrimSpace(item); item != "" {
				items = append(items, item)
			}
		}
		field.Set(reflect.ValueOf(items))
	default:
		return fmt.Errorf("unsupported field type %s", field.Type())
	}
	return nil
}

func (c Config) validate() []error {
	var errs []error
	if len(c.Modes) == 0 {
		errs = append(errs, errors.New("AFLUEM_MODES names no mode"))
	}
	for _, m := range c.Modes {
		if !slices.Contains(knownModes, m) {
			errs = append(errs, fmt.Errorf("AFLUEM_MODES: unknown mode %q; available: %s", m, strings.Join(knownModes, ", ")))
		}
	}
	if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs = append(errs, fmt.Errorf("AFLUEM_PUBLIC_URL: %q is not an http or https URL", c.PublicURL))
	}
	if c.DatabaseURL != "" {
		if u, err := url.Parse(c.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
			errs = append(errs, errors.New("AFLUEM_DATABASE_URL is not a postgres:// URL"))
		}
	}
	if !slices.Contains([]string{"debug", "info", "warn", "error"}, c.LogLevel) {
		errs = append(errs, fmt.Errorf("AFLUEM_LOG_LEVEL: %q is not debug, info, warn or error", c.LogLevel))
	}
	if c.LogFormat != "json" && c.LogFormat != "text" {
		errs = append(errs, fmt.Errorf("AFLUEM_LOG_FORMAT: %q is not json or text", c.LogFormat))
	}
	if c.SendPauseBounceRate > 1 {
		errs = append(errs, errors.New("AFLUEM_SEND_PAUSE_BOUNCE_RATE is a fraction and must be at most 1"))
	}
	if c.SendPauseComplaintRate > 1 {
		errs = append(errs, errors.New("AFLUEM_SEND_PAUSE_COMPLAINT_RATE is a fraction and must be at most 1"))
	}
	if c.SendPollInterval == 0 || c.SendRetryBase == 0 || c.SendSendingTimeout == 0 || c.SendPauseWindow == 0 {
		errs = append(errs, errors.New("AFLUEM_SEND_POLL_INTERVAL, AFLUEM_SEND_RETRY_BASE, AFLUEM_SEND_SENDING_TIMEOUT and AFLUEM_SEND_PAUSE_WINDOW must be above 0"))
	}
	if c.ReportsRetention < rollups.Recent {
		errs = append(errs, errors.New("AFLUEM_REPORTS_RETENTION must be at least 360h, the 15 days of 5-minute counters"))
	}
	if c.SendMXRate < 0 {
		errs = append(errs, errors.New("AFLUEM_SEND_MX_RATE must be 0 or more"))
	}
	if c.SendRetryMax < c.SendRetryBase {
		errs = append(errs, errors.New("AFLUEM_SEND_RETRY_MAX must be at least AFLUEM_SEND_RETRY_BASE"))
	}
	if c.Hostname != "" && (len(c.Hostname) > 253 || !hostnamePattern.MatchString(c.Hostname)) {
		errs = append(errs, errors.New("AFLUEM_HOSTNAME is not a fully qualified name, such as mail.example.com"))
	}
	if (c.GitHubClientID == "") != (c.GitHubClientSecret == "") {
		errs = append(errs, errors.New("AFLUEM_GITHUB_CLIENT_ID and AFLUEM_GITHUB_CLIENT_SECRET go together"))
	}
	if (c.GoogleClientID == "") != (c.GoogleClientSecret == "") {
		errs = append(errs, errors.New("AFLUEM_GOOGLE_CLIENT_ID and AFLUEM_GOOGLE_CLIENT_SECRET go together"))
	}
	if c.SecretKey != "" {
		if _, err := secrets.ParseKey(c.SecretKey); err != nil {
			errs = append(errs, errors.New("AFLUEM_SECRET_KEY must be 32 bytes in base64, such as the output of openssl rand -base64 32"))
		}
	}
	if c.Has(ModeSubmission) && (c.Hostname == "" || c.SecretKey == "") {
		errs = append(errs, errors.New("the submission mode needs AFLUEM_HOSTNAME, the name of its certificate, and AFLUEM_SECRET_KEY, which seals it"))
	}
	if c.ACMEDirectory != "" {
		if u, err := url.Parse(c.ACMEDirectory); err != nil || u.Scheme != "https" || u.Host == "" {
			errs = append(errs, fmt.Errorf("AFLUEM_ACME_DIRECTORY: %q is not an https URL", c.ACMEDirectory))
		}
	}
	if c.AWSPrincipalARN != "" && !principalARN.MatchString(c.AWSPrincipalARN) {
		errs = append(errs, errors.New("AFLUEM_AWS_PRINCIPAL_ARN is not an IAM role or user ARN, such as arn:aws:iam::111122223333:role/afluem"))
	}
	if c.OTelEndpoint != "" {
		if u, err := url.Parse(c.OTelEndpoint); err != nil || u.Host == "" {
			errs = append(errs, fmt.Errorf("AFLUEM_OTEL_ENDPOINT: %q is not a URL", c.OTelEndpoint))
		}
	}
	return errs
}

// Has reports whether the process runs mode.
func (c Config) Has(mode string) bool { return slices.Contains(c.Modes, mode) }

// Markdown renders the variable reference for the docs.
func Markdown() string {
	var b strings.Builder
	b.WriteString("| Variable | Default | Description |\n|---|---|---|\n")
	for _, v := range Vars() {
		def := "`" + v.Default + "`"
		switch {
		case v.Required:
			def = "required"
		case v.Default == "":
			def = "empty"
		}
		desc := v.Doc
		if v.Secret {
			desc += " Can be read from a file named in `" + v.Name + "_FILE`."
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", v.Name, def, desc)
	}
	return b.String()
}

// EnvExample renders a .env.example with every variable.
func EnvExample() string {
	var b strings.Builder
	b.WriteString("# Generated by `afluem config env`; edit internal/config, not this file.\n")
	for _, v := range Vars() {
		fmt.Fprintf(&b, "\n# %s\n", v.Doc)
		switch {
		case v.Required:
			fmt.Fprintf(&b, "%s=\n", v.Name)
		default:
			fmt.Fprintf(&b, "# %s=%s\n", v.Name, v.Default)
		}
	}
	return b.String()
}
