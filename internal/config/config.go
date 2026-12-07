// Package config loads the instance configuration from AFLUEM_* environment
// variables. The Config struct is the single source of the variable names,
// defaults and descriptions: the loader, the validation, the docs page and
// .env.example are all derived from its tags.
package config

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/carrier"

	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/secrets"
)

// Config is the configuration of one afluem process.
type Config struct {
	Modes               []string       `env:"AFLUEM_MODES" default:"edge,jobs" doc:"Comma-separated roles this process runs; a single host runs all four, edge,jobs,delivery,track. edge: the API under /v1, the console, the docs, MCP and OAuth on AFLUEM_HTTP_ADDR, and SMTP submission on AFLUEM_SUBMISSION_ADDR once it has a name (AFLUEM_SUBMISSION_HOSTNAME, or AFLUEM_HOSTNAME with AFLUEM_SECRET_KEY); stateless, any number of replicas. jobs: the background work (provider events, checks, address provisioning, DNS checks, rollups, webhooks, TLS reports, retention, and, with AFLUEM_SECRET_KEY, the ACME orders of every certificate the instance serves); any number of replicas, one runs each loop at a time. delivery: the MTA of the sending addresses this node owns, on the host network, with inbound SMTP on AFLUEM_INBOUND_ADDR, ACME on AFLUEM_ACME_HTTP_ADDR and the MTA-STS policy on AFLUEM_HTTPS_ADDR; needs AFLUEM_HOSTNAME and AFLUEM_SECRET_KEY. track: open and click tracking on AFLUEM_TRACK_ADDR, and on AFLUEM_TRACK_TLS_ADDR when set; needs AFLUEM_SECRET_KEY. The default, edge,jobs, needs nothing but the database."`
	HTTPAddr            string         `env:"AFLUEM_HTTP_ADDR" default:":8080" doc:"Address of the public server of the edge role: the API under /v1, the console, the docs, MCP, OAuth, and the ACME HTTP-01 challenges of AFLUEM_SUBMISSION_HOSTNAME, so the load balancer forwards port 80 of that name here."`
	AdminAddr           string         `env:"AFLUEM_ADMIN_ADDR" default:":9090" doc:"Address of the admin server of every role: /healthz, /readyz and /metrics. Do not expose it publicly."`
	PublicURL           string         `env:"AFLUEM_PUBLIC_URL" default:"http://localhost:8080" doc:"URL where users reach this instance, used in links the instance generates."`
	DatabaseURL         string         `env:"AFLUEM_DATABASE_URL" required:"true" secret:"true" doc:"PostgreSQL connection URL, such as postgres://afluem:secret@db:5432/afluem."`
	DatabaseMaxConns    int            `env:"AFLUEM_DATABASE_MAX_CONNS" default:"0" doc:"Most connections this process opens to PostgreSQL. 0 adds up what its roles need: 2 for health checks, edge 10, jobs 20, delivery 5 plus half of AFLUEM_SEND_BATCH_SIZE, track 4, so 91 for a single host with the defaults. Keep the sum over every process under the server's max_connections, 100 by default, less its reserved connections."`
	TrustedProxies      []netip.Prefix `env:"AFLUEM_TRUSTED_PROXIES" doc:"Comma-separated addresses or CIDR ranges of the load balancers and proxies in front of the edge role, such as 10.0.0.0/16. A request from one of them takes its client address from X-Forwarded-For, read from the right past every trusted hop, for the rate limits and the request log. Empty trusts no proxy and uses the connection's address."`
	Migrate             bool           `env:"AFLUEM_MIGRATE" default:"true" doc:"Apply pending database migrations at boot. Set false when a separate job runs afluem migrate."`
	LogLevel            string         `env:"AFLUEM_LOG_LEVEL" default:"info" doc:"Minimum log level: debug, info, warn or error."`
	LogFormat           string         `env:"AFLUEM_LOG_FORMAT" default:"json" doc:"Log format: json or text."`
	OTelEndpoint        string         `env:"AFLUEM_OTEL_ENDPOINT" doc:"OTLP/HTTP endpoint for traces, such as http://otel-collector:4318. Empty disables tracing."`
	ShutdownTimeout     time.Duration  `env:"AFLUEM_SHUTDOWN_TIMEOUT" default:"30s" doc:"How long to wait for in-flight requests when stopping."`
	Hostname            string         `env:"AFLUEM_HOSTNAME" doc:"The instance's fully qualified name, such as mail.example.com: the name the inbound listener greets with, the name under which the instance keeps the SPF record every domain includes (_spf.mail.example.com), the target of each domain's bounce CNAME, and the MX of the delivery nodes' inbound. Each sending address is named under it (o1.mail.example.com), and that name is its reverse DNS and its HELO. Required by the delivery role."`
	SubmissionHostname  string         `env:"AFLUEM_SUBMISSION_HOSTNAME" doc:"Name that SMTP clients connect to on the edge role, such as smtp.example.com, and the name of its certificate, issued by ACME HTTP-01 through AFLUEM_HTTP_ADDR. Empty takes AFLUEM_HOSTNAME when AFLUEM_SECRET_KEY is set, as on a single host; otherwise the edge runs no SMTP submission."`
	NodeID              string         `env:"AFLUEM_NODE_ID" doc:"Name of this delivery node, unique in the instance: the node claims only messages it can send from a sending address it owns. Empty takes the host name. Keep it stable across restarts of the same host. A process refuses to start while another live process holds the name; a node that stopped without a clean shutdown frees it after 90 seconds."`
	EC2Interface        string         `env:"AFLUEM_EC2_NETWORK_INTERFACE" doc:"The Amazon EC2 network interface whose sending addresses this delivery node owns, and that Add IP gives new addresses to, such as eni-0123456789abcdef0. Empty reads the instance's primary interface from the instance metadata."`
	SecretKey           string         `env:"AFLUEM_SECRET_KEY" secret:"true" doc:"32 random bytes in base64, such as the output of openssl rand -base64 32. The instance seals DKIM private keys, webhook secrets and certificates with it before storing them, so a copy of the database alone does not reveal them, and signs tracked links with a key derived from it; adding a domain needs it. To rotate, put the new key first and the old ones after it, separated by commas: the first key seals and signs, every key opens and verifies, and the jobs role seals each stored value again under the first key. Keep it apart from database backups: losing it loses every domain's signing key."`
	SubmissionAddr      string         `env:"AFLUEM_SUBMISSION_ADDR" default:":587" doc:"Address of the SMTP submission listener of the edge role. Clients send STARTTLS, then AUTH PLAIN or LOGIN with any username and an API key as the password."`
	InboundAddr         string         `env:"AFLUEM_INBOUND_ADDR" default:":25" doc:"Address of the inbound SMTP listener of the delivery role. It takes the bounces that receiving servers send later to the return path of a message the instance sent, under bounce.DOMAIN, the DMARC aggregate reports sent to dmarc at AFLUEM_HOSTNAME, and the feedback loop complaints sent to fbl at AFLUEM_HOSTNAME or to the return path, so port 25 of AFLUEM_HOSTNAME must be reachable from the internet."`
	ACMEHTTPAddr        string         `env:"AFLUEM_ACME_HTTP_ADDR" default:":80" doc:"Address where the delivery role answers ACME HTTP-01 challenges with the tokens the jobs role stores. The CA connects to port 80 of AFLUEM_HOSTNAME and of the MTA-STS policy hosts, so it must reach this address."`
	HTTPSAddr           string         `env:"AFLUEM_HTTPS_ADDR" default:":443" doc:"Address of the HTTPS listener of the delivery role. It serves the MTA-STS policy of the instance's inbound at mta-sts.AFLUEM_HOSTNAME, with the certificate the jobs role orders once that name resolves to an address of AFLUEM_HOSTNAME; senders fetch the policy on port 443."`
	ACMEEmail           string         `env:"AFLUEM_ACME_EMAIL" doc:"Email address of the ACME account, for the CA's notices. Empty registers the account without one."`
	TrackAddr           string         `env:"AFLUEM_TRACK_ADDR" default:":8081" doc:"Address of the HTTP listener of the track role: open pixels and click redirects, and the on-demand TLS check of a proxy in front at /.well-known/afluem/tracking-host. With AFLUEM_TRACK_TLS_ADDR set, it answers the ACME HTTP-01 challenges of the tracking subdomains and redirects the rest to https, so port 80 of each tracking subdomain reaches it."`
	TrackTLSAddr        string         `env:"AFLUEM_TRACK_TLS_ADDR" doc:"Address of the HTTPS listener of the track role, with one ACME certificate per verified tracking subdomain, so port 443 of each tracking subdomain reaches it. Set it on the jobs role too: the jobs role orders the tracking subdomains' certificates only when it is set. Empty: a proxy in front terminates TLS and the track role serves only AFLUEM_TRACK_ADDR."`
	ACMEDirectory       string         `env:"AFLUEM_ACME_DIRECTORY" default:"https://acme-v02.api.letsencrypt.org/directory" doc:"Directory URL of the ACME CA. The default is Let's Encrypt; its staging directory is https://acme-staging-v02.api.letsencrypt.org/directory."`
	TLSReportFrom       string         `env:"AFLUEM_TLSRPT_FROM" doc:"Address that SMTP TLS reports (RFC 8460) come from, such as tlsrpt@example.com, on a sending domain. When set, the delivery role counts the TLS result of every session to an MX and, after each UTC day, sends the day's report to each recipient domain whose _smtp._tls record names a mailto or https rua. Empty sends no reports."`
	WebhookAllowPrivate bool           `env:"AFLUEM_WEBHOOK_ALLOW_PRIVATE" default:"false" doc:"Let webhook endpoints be private addresses (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7), after DNS resolution, for endpoints on the instance's own network. Loopback, link-local and multicast addresses stay refused."`
	SpamhausDQSKey      string         `env:"AFLUEM_SPAMHAUS_DQS_KEY" doc:"Key of the Spamhaus Data Query Service. Spamhaus answers no data to queries from Amazon's resolvers, so without the key sending addresses are checked against SpamCop, Barracuda and PSBL only."`
	GitHubClientID      string         `env:"AFLUEM_GITHUB_CLIENT_ID" doc:"Client ID of the GitHub OAuth app that signs people in to the console. Its callback URL is AFLUEM_PUBLIC_URL followed by /v1/auth/github/callback. Empty hides Continue with GitHub."`
	GitHubClientSecret  string         `env:"AFLUEM_GITHUB_CLIENT_SECRET" secret:"true" doc:"Client secret of the GitHub OAuth app."`
	GoogleClientID      string         `env:"AFLUEM_GOOGLE_CLIENT_ID" doc:"Client ID of the Google OAuth client, of type web application, that signs people in to the console. Its authorized redirect URI is AFLUEM_PUBLIC_URL followed by /v1/auth/google/callback. Empty hides Continue with Google."`
	GoogleClientSecret  string         `env:"AFLUEM_GOOGLE_CLIENT_SECRET" secret:"true" doc:"Client secret of the Google OAuth client."`
	AWSPrincipalARN     string         `env:"AFLUEM_AWS_PRINCIPAL_ARN" doc:"ARN of the IAM role or user whose credentials the instance uses to assume the roles of provider connections, as their trust policies name it, such as arn:aws:iam::111122223333:role/afluem. Empty asks sts:GetCallerIdentity once and turns an assumed-role session into its role, which drops a role path."`

	SendBatchSize        int           `env:"AFLUEM_SEND_BATCH_SIZE" default:"100" doc:"Queued messages a delivery node delivers to MX hosts at once. At about a second per MX transaction, 100 delivers about 100 messages a second per node: 5 million a day averages 58 a second, so one node carries it with room for a peak of 1.7 times, and each node more adds 100 a second."`
	SendPollInterval     time.Duration `env:"AFLUEM_SEND_POLL_INTERVAL" default:"1s" doc:"How often a delivery node looks for queued messages that are due; a test send waits up to this long for its node."`
	SendMXRate           int           `env:"AFLUEM_SEND_MX_RATE" default:"300" doc:"Messages per second the instance delivers to MX hosts, over every delivery node; 0 sets no limit. 300 is about 5 times the 58 a second that 5 million messages a day average, so the backlog of a busy hour drains while the limit still stops a runaway sender; three nodes at the default batch reach it."`
	SendRetryBase        time.Duration `env:"AFLUEM_SEND_RETRY_BASE" default:"1m" doc:"Wait before the first retry of a message the receiving server deferred; each retry doubles it, with jitter."`
	SendRetryMax         time.Duration `env:"AFLUEM_SEND_RETRY_MAX" default:"1h" doc:"Longest wait between two tries of one message."`
	SendGiveUpAfter      time.Duration `env:"AFLUEM_SEND_GIVE_UP_AFTER" default:"72h" doc:"Age at which a message that keeps being deferred fails instead of being retried; the instance's own delivery records it as an expired bounce (4.4.7)."`
	SendSendingTimeout   time.Duration `env:"AFLUEM_SEND_SENDING_TIMEOUT" default:"10m" doc:"How long a message may stay claimed by a delivery node before a node that owns an address of its pool retries it, as after a crash. At least 9m: an attempt may wait 5m for a session, then take 4m for the transaction, and a shorter lease would hand a message to a second node while the first still sends it."`
	MessageRetention     time.Duration `env:"AFLUEM_MESSAGE_RETENTION" default:"720h" doc:"How long each message stays, 30 days by default, with its delivery events and SMTP sessions, at least 168h and longer than AFLUEM_SEND_GIVE_UP_AFTER. The jobs role deletes older ones in batches; the counters behind stats and reports keep their totals for AFLUEM_REPORTS_RETENTION. A message a suppression names as its evidence stays."`
	ReportsRetention     time.Duration `env:"AFLUEM_REPORTS_RETENTION" default:"9504h" doc:"How long the hourly delivery, reply and IP counters behind reports stay, 396 days (13 months) by default, and the DMARC aggregate reports with them; the 5-minute counters stay 15 days, then become hourly."`
	RequestLogRetention  time.Duration `env:"AFLUEM_REQUEST_LOG_RETENTION" default:"504h" doc:"How long the request log keeps each request to /v1, MCP and SMTP submission, 21 days by default, at least 24h. The log is kept in one partition per UTC day, dropped once the whole day is older, so a request stays up to a day longer."`
	RequestLogBodyLimit  int           `env:"AFLUEM_REQUEST_LOG_BODY_LIMIT" default:"16384" doc:"Most bytes of each request and response body the request log keeps, 16 KiB by default, at most 1048576; 0 keeps headers and metadata only. A longer body is cut and marked as cut."`
	RequestLogSendBodies bool          `env:"AFLUEM_REQUEST_LOG_SEND_BODIES" default:"false" doc:"Keep the message a send carries (the body of POST /v1/emails and the DATA of an SMTP submission) in the request log, up to AFLUEM_REQUEST_LOG_BODY_LIMIT. Off by default: a send keeps its headers, envelope, response and metadata, and its body shows as cut."`
	SMTPMaxSessionsPerIP int           `env:"AFLUEM_SMTP_MAX_SESSIONS_PER_IP" default:"20" doc:"Most SMTP sessions open at once from one client address on each SMTP listener, at most 1000 (the sessions a listener holds in all); a client past it gets 421 and can retry later. Raise it when many senders submit through one NAT address."`
	WarmupSchedule       []int         `env:"AFLUEM_WARMUP_SCHEDULE" default:"50,100,500,1000,5000,10000,20000,40000,70000,100000,150000,250000,400000,600000,1000000,2000000,4000000" doc:"Comma-separated most messages a new sending address may send on each UTC day of its warm-up, from the day it starts; after the last day it sends without a limit. The default is the generic schedule of Twilio SendGrid."`
}

// Roles a process can run, named in AFLUEM_MODES.
const (
	// ModeEdge serves the public HTTP API, the console, the docs, MCP,
	// OAuth and SMTP submission. It never connects to an MX.
	ModeEdge = "edge"
	// ModeJobs runs the background loops, each safe with several
	// replicas.
	ModeJobs = "jobs"
	// ModeDelivery is an MTA node: it delivers the queue from the sending
	// addresses it owns and takes inbound SMTP, ACME and MTA-STS.
	ModeDelivery = "delivery"
	// ModeTrack serves open and click tracking on the customers'
	// tracking subdomains.
	ModeTrack = "track"
)

// SMTPMaxSessions is the most sessions each SMTP listener of a process
// holds at once, submission on the edge role and inbound on the delivery
// role: about 1000 goroutines and their buffers.
const SMTPMaxSessions = 1000

// MinSendingTimeout is the shortest AFLUEM_SEND_SENDING_TIMEOUT: the
// carrier's wait for a session, then one transaction, the message data
// and four commands, on its default timeouts.
const MinSendingTimeout = carrier.DefaultAttemptTimeout + carrier.DefaultDataTimeout + 4*carrier.DefaultCommandTimeout

var knownModes = []string{ModeEdge, ModeJobs, ModeDelivery, ModeTrack}

var nodeIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var hostName = os.Hostname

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
	if cfg.SubmissionHostname == "" && cfg.SecretKey != "" {
		cfg.SubmissionHostname = cfg.Hostname
	}
	if cfg.NodeID == "" && cfg.Has(ModeDelivery) {
		if h, err := hostName(); err == nil {
			cfg.NodeID = h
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
		if err != nil || n < 0 {
			return fmt.Errorf("%q is not a whole number", raw)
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
	case []netip.Prefix:
		var items []netip.Prefix
		for item := range strings.SplitSeq(raw, ",") {
			if item = strings.TrimSpace(item); item == "" {
				continue
			}
			p, err := netip.ParsePrefix(item)
			if err != nil {
				a, aerr := netip.ParseAddr(item)
				if aerr != nil {
					return fmt.Errorf("%q is not an address or a CIDR range, such as 10.0.0.0/16", item)
				}
				p = netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())
			}
			items = append(items, p.Masked())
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
			errs = append(errs, fmt.Errorf("AFLUEM_MODES: unknown role %q; available: %s", m, strings.Join(knownModes, ", ")))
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
	if c.SendPollInterval == 0 || c.SendRetryBase == 0 || c.SendSendingTimeout == 0 {
		errs = append(errs, errors.New("AFLUEM_SEND_POLL_INTERVAL, AFLUEM_SEND_RETRY_BASE and AFLUEM_SEND_SENDING_TIMEOUT must be above 0"))
	}
	if c.RequestLogRetention < 24*time.Hour {
		errs = append(errs, errors.New("AFLUEM_REQUEST_LOG_RETENTION must be at least 24h"))
	}
	if c.RequestLogBodyLimit < 0 || c.RequestLogBodyLimit > requestlog.MaxBodyLimit {
		errs = append(errs, errors.New("AFLUEM_REQUEST_LOG_BODY_LIMIT must be between 0 and 1048576"))
	}
	if c.ReportsRetention < rollups.Recent {
		errs = append(errs, errors.New("AFLUEM_REPORTS_RETENTION must be at least 360h, the 15 days of 5-minute counters"))
	}
	if c.SendBatchSize == 0 {
		errs = append(errs, errors.New("AFLUEM_SEND_BATCH_SIZE must be above 0"))
	}
	if c.SendMXRate < 0 {
		errs = append(errs, errors.New("AFLUEM_SEND_MX_RATE must be 0 or more"))
	}
	if c.SendSendingTimeout > 0 && c.SendSendingTimeout < MinSendingTimeout {
		errs = append(errs, fmt.Errorf("AFLUEM_SEND_SENDING_TIMEOUT must be at least %s: an attempt waits up to %s for a session, then its transaction takes up to %s, and a shorter lease lets a second node send the message again", MinSendingTimeout, carrier.DefaultAttemptTimeout, MinSendingTimeout-carrier.DefaultAttemptTimeout))
	}
	if c.MessageRetention < 7*24*time.Hour || c.MessageRetention <= c.SendGiveUpAfter {
		errs = append(errs, errors.New("AFLUEM_MESSAGE_RETENTION must be at least 168h and longer than AFLUEM_SEND_GIVE_UP_AFTER, so a message stays while it can still be retried"))
	}
	if c.SMTPMaxSessionsPerIP <= 0 || c.SMTPMaxSessionsPerIP > SMTPMaxSessions {
		errs = append(errs, fmt.Errorf("AFLUEM_SMTP_MAX_SESSIONS_PER_IP must be from 1 to %d", SMTPMaxSessions))
	}
	if c.SendRetryMax < c.SendRetryBase {
		errs = append(errs, errors.New("AFLUEM_SEND_RETRY_MAX must be at least AFLUEM_SEND_RETRY_BASE"))
	}
	if c.Hostname != "" && !fqdn(c.Hostname) {
		errs = append(errs, errors.New("AFLUEM_HOSTNAME is not a fully qualified name, such as mail.example.com"))
	}
	if c.SubmissionHostname != "" && !fqdn(c.SubmissionHostname) {
		errs = append(errs, errors.New("AFLUEM_SUBMISSION_HOSTNAME is not a fully qualified name, such as smtp.example.com"))
	}
	if (c.GitHubClientID == "") != (c.GitHubClientSecret == "") {
		errs = append(errs, errors.New("AFLUEM_GITHUB_CLIENT_ID and AFLUEM_GITHUB_CLIENT_SECRET go together"))
	}
	if (c.GoogleClientID == "") != (c.GoogleClientSecret == "") {
		errs = append(errs, errors.New("AFLUEM_GOOGLE_CLIENT_ID and AFLUEM_GOOGLE_CLIENT_SECRET go together"))
	}
	if c.SecretKey != "" {
		if _, err := secrets.ParseRing(c.SecretKey); err != nil {
			errs = append(errs, fmt.Errorf("AFLUEM_SECRET_KEY must be one or more keys of 32 bytes in base64, separated by commas, such as the output of openssl rand -base64 32: %w", err))
		}
	}
	errs = append(errs, c.roleErrors()...)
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

// roleErrors names each variable a role of the process needs and lacks.
func (c Config) roleErrors() []error {
	var errs []error
	need := func(role, name, why string) {
		errs = append(errs, fmt.Errorf("%s is required by the %s role: %s", name, role, why))
	}
	if c.Has(ModeDelivery) {
		if c.Hostname == "" {
			need(ModeDelivery, "AFLUEM_HOSTNAME", "it names each sending address (its PTR and HELO), it is the MX of the inbound and the name of the certificate on ports 25 and 443; set it to a name such as mail.example.com")
		}
		if c.SecretKey == "" {
			need(ModeDelivery, "AFLUEM_SECRET_KEY", "it opens the domains' DKIM keys and seals the certificate; generate one with openssl rand -base64 32")
		}
		if c.NodeID == "" {
			need(ModeDelivery, "AFLUEM_NODE_ID", "the host name could not be read to name this node; set a name unique in the instance, such as mta-1")
		}
	}
	if c.NodeID != "" && !nodeIDPattern.MatchString(c.NodeID) {
		errs = append(errs, errors.New("AFLUEM_NODE_ID must be 1 to 128 letters, digits, dots, hyphens or underscores, starting with a letter or digit"))
	}
	if c.Has(ModeEdge) && c.SubmissionHostname != "" && c.SecretKey == "" {
		need(ModeEdge, "AFLUEM_SECRET_KEY", "AFLUEM_SUBMISSION_HOSTNAME turns SMTP submission on, and the key seals its certificate; generate one with openssl rand -base64 32")
	}
	if c.Has(ModeTrack) && c.SecretKey == "" {
		need(ModeTrack, "AFLUEM_SECRET_KEY", "the tracking links are signed with a key derived from it; generate one with openssl rand -base64 32")
	}
	return errs
}

func fqdn(name string) bool { return len(name) <= 253 && hostnamePattern.MatchString(name) }

// Submission reports whether the edge role of the process runs SMTP
// submission: it does once it has a name to get a certificate for.
func (c Config) Submission() bool { return c.Has(ModeEdge) && c.SubmissionHostname != "" }

// DatabaseConns is the most connections the process opens to PostgreSQL:
// AFLUEM_DATABASE_MAX_CONNS, or the sum of what its roles need.
func (c Config) DatabaseConns() int {
	if c.DatabaseMaxConns > 0 {
		return c.DatabaseMaxConns
	}
	n := 2
	if c.Has(ModeEdge) {
		n += 10
	}
	if c.Has(ModeJobs) {
		n += 20
	}
	if c.Has(ModeDelivery) {
		n += 5 + c.SendBatchSize/2
	}
	if c.Has(ModeTrack) {
		n += 4
	}
	return n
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
