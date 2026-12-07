// Package app wires one afluem process: configuration, logs, tracing, the
// database, migrations, and the servers and workers of the roles named in
// AFLUEM_MODES: edge, jobs, delivery and track.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"golang.org/x/crypto/acme"
	"golang.org/x/sync/errgroup"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/clientip"
	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/compat/all"
	"github.com/afluem/afluem/internal/config"
	"github.com/afluem/afluem/internal/connection"
	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/docsite"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/handoff"
	"github.com/afluem/afluem/internal/health"
	"github.com/afluem/afluem/internal/httpapi"
	"github.com/afluem/afluem/internal/inbound"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/jobs"
	"github.com/afluem/afluem/internal/listeners"
	"github.com/afluem/afluem/internal/listeners/beat"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/metrics/dbstate"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/oauth"
	"github.com/afluem/afluem/internal/partitions"
	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/rekey"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/retention"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/submission"
	"github.com/afluem/afluem/internal/telemetry"
	"github.com/afluem/afluem/internal/tlsrpt"
	"github.com/afluem/afluem/internal/track"
	"github.com/afluem/afluem/internal/track/links"
	"github.com/afluem/afluem/internal/version"
	"github.com/afluem/afluem/internal/web"
	"github.com/afluem/afluem/internal/webhooks"
	"github.com/afluem/afluem/internal/worker"
)

// Run serves until ctx is done, then drains in-flight requests for up to
// cfg.ShutdownTimeout and stops the workers. Listeners are opened before Run
// returns an error for a busy address.
func Run(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	started := time.Now()
	stopTracing, err := telemetry.StartTracing(ctx, cfg.OTelEndpoint, version.String())
	if err != nil {
		return fmt.Errorf("tracing: %w", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = stopTracing(sctx)
	}()

	pool, err := database.Open(ctx, cfg.DatabaseURL, cfg.DatabaseConns())
	if err != nil {
		return err
	}
	defer pool.Close()
	defer dbstate.WatchPool(pool)()

	if cfg.Migrate {
		if err := database.Migrate(ctx, pool, log); err != nil {
			return err
		}
	} else if err := database.CheckKnown(ctx, pool); err != nil {
		return err
	}

	box, err := secrets.New(cfg.SecretKey)
	if err != nil {
		return err
	}
	p := &process{cfg: cfg, pool: pool, log: log, box: box, started: started, cloud: &ips.EC2{Interface: cfg.EC2Interface}}
	if err := partitions.Ensure(ctx, pool, time.Now(), partitions.All...); err != nil {
		log.WarnContext(ctx, "daily partitions not created", "error", err)
	}
	p.servers = []*http.Server{{
		Addr:              cfg.AdminAddr,
		Handler:           health.Handler(map[string]health.Check{"database": databaseReady(pool)}),
		ReadHeaderTimeout: 5 * time.Second,
	}}
	if box != nil {
		keys, err := links.NewKeys(cfg.SecretKey)
		if err != nil {
			return err
		}
		p.keys = keys
		p.enqueuer = &queue.Enqueuer{Pool: pool, Secrets: box, Tracking: keys, Now: time.Now, Log: log}
		p.acme = certs.Cache{Pool: pool, Box: box}
	}
	if cfg.Submission() || cfg.Has(config.ModeDelivery) || (cfg.Has(config.ModeTrack) && cfg.TrackTLSAddr != "") {
		p.certificates(ctx)
	}
	if cfg.Has(config.ModeEdge) {
		if err := p.edge(ctx); err != nil {
			return err
		}
	}
	if cfg.Has(config.ModeJobs) {
		if err := p.jobs(); err != nil {
			return err
		}
		defer dbstate.Watch(&dbstate.State{
			Pool: pool, Log: log, Warmup: ips.Warmup(cfg.WarmupSchedule), Certificates: p.certificateExpiry, Now: time.Now,
		})()
	}
	if cfg.Has(config.ModeDelivery) {
		if err := p.delivery(ctx); err != nil {
			return err
		}
	}
	if cfg.Has(config.ModeTrack) {
		p.track(ctx)
	}
	return serve(ctx, cfg.ShutdownTimeout, log, p.servers, p.workers)
}

// process collects the servers and workers of the roles of one process.
type process struct {
	cfg      config.Config
	pool     *pgxpool.Pool
	log      *slog.Logger
	box      *secrets.Box
	started  time.Time
	cloud    *ips.EC2
	enqueuer *queue.Enqueuer
	// acme is where the jobs role's orderer keeps the certificates and the
	// challenge tokens.
	acme certs.Cache
	// certs holds in memory the certificates the process's TLS listeners
	// present.
	certs   *certs.Store
	keys    *links.Keys
	servers []*http.Server
	workers []func(context.Context) error
}

func (p *process) listen(protocol, addr string, serve func(ctx context.Context, l net.Listener) error) {
	p.workers = append(p.workers, func(ctx context.Context) error {
		l, err := new(net.ListenConfig).Listen(ctx, "tcp", addr)
		if err != nil {
			return fmt.Errorf("%s: %w", protocol, err)
		}
		p.log.InfoContext(ctx, "listening", "addr", l.Addr().String(), "protocol", protocol)
		return serve(ctx, l)
	})
}

// limitSMTP caps the sessions of an SMTP listener at
// config.SMTPMaxSessions, and AFLUEM_SMTP_MAX_SESSIONS_PER_IP per client.
func (p *process) limitSMTP(name string, serve func(context.Context, net.Listener) error) func(context.Context, net.Listener) error {
	return func(ctx context.Context, l net.Listener) error {
		return serve(ctx, listeners.Limit(l, name, config.SMTPMaxSessions, p.cfg.SMTPMaxSessionsPerIP))
	}
}

// certificateExpiry is the expiry of each certificate the instance keeps
// for its own names, for afluem_certificate_expiry_timestamp_seconds.
func (p *process) certificateExpiry(ctx context.Context) (map[string]time.Time, error) {
	if p.box == nil {
		return nil, nil
	}
	out := map[string]time.Time{}
	for _, name := range []string{p.cfg.Hostname, p.cfg.SubmissionHostname, "mta-sts." + p.cfg.Hostname} {
		if name == "" || name == "mta-sts." {
			continue
		}
		leaf, err := certs.Current(ctx, certs.Cache{Pool: p.pool, Box: p.box}, name)
		if err != nil {
			return nil, err
		}
		if leaf != nil {
			out[name] = leaf.NotAfter
		}
	}
	return out, nil
}

// certificates reads the stored certificates for the process's TLS
// listeners, and every minute again for the renewals; the jobs role's
// orderer stores them.
func (p *process) certificates(ctx context.Context) {
	p.certs = &certs.Store{Cache: p.acme, Log: p.log}
	if err := p.certs.Refresh(ctx); err != nil {
		p.log.WarnContext(ctx, "certificates not read", "error", err)
	}
	p.workers = append(p.workers, func(ctx context.Context) error { return p.certs.Run(ctx, time.Minute) })
}

// policy is the MTA-STS policy the delivery role serves for the
// instance's inbound.
func (p *process) policy() *mtasts.Server {
	return &mtasts.Server{Hostname: p.cfg.Hostname, Mode: mtasts.StoredMode(p.pool), Known: domains.Known(p.pool)}
}

// settings are the delivery settings of this process's node.
func (p *process) settings() port.Settings {
	return port.Settings{Batch: p.cfg.SendBatchSize, Rate: p.cfg.SendMXRate}
}

// orderer gets and renews the certificates of the instance's names:
// AFLUEM_HOSTNAME, the submission name, the MTA-STS policy hosts once
// their DNS points at the instance, and the tracking hosts when the track
// role serves TLS itself (AFLUEM_TRACK_TLS_ADDR).
func (p *process) orderer() *certs.Orderer {
	cfg := p.cfg
	policy := p.policy()
	pointing := certs.PointingHere(net.DefaultResolver, cfg.Hostname, policy.Allowed)
	return &certs.Orderer{
		Cache: p.acme, Client: &acme.Client{DirectoryURL: cfg.ACMEDirectory}, Email: cfg.ACMEEmail, Retry: time.Hour, Log: p.log, Now: time.Now,
		Names: func(ctx context.Context) ([]string, error) {
			var names []string
			if cfg.Hostname != "" {
				names = append(names, cfg.Hostname, "mta-sts."+cfg.Hostname)
				list, err := store.New(p.pool).ListDomains(ctx)
				if err != nil {
					return nil, err
				}
				for _, d := range list {
					names = append(names, "mta-sts.bounce."+d.Name)
				}
			}
			if cfg.SubmissionHostname != "" && cfg.SubmissionHostname != cfg.Hostname {
				names = append(names, cfg.SubmissionHostname)
			}
			if cfg.TrackTLSAddr != "" {
				hosts, err := store.New(p.pool).ListTrackingHosts(ctx)
				if err != nil {
					return nil, err
				}
				names = append(names, hosts...)
			}
			return names, nil
		},
		Ready: func(ctx context.Context, name string) (bool, error) {
			if strings.HasPrefix(name, "mta-sts.") {
				return pointing(ctx, name)
			}
			return true, nil
		},
	}
}

// edge serves the public HTTP API, the console, the docs, MCP and OAuth,
// and SMTP submission once it has a name. It never connects to an MX.
func (p *process) edge(ctx context.Context) error {
	cfg := p.cfg
	requests := requestlog.NewRecorder(p.pool, p.log, 4096)
	requests.BodyLimit = cfg.RequestLogBodyLimit
	requests.SendBodies = cfg.RequestLogSendBodies
	p.workers = append(p.workers, requests.Run)
	awsClients := connection.SES{AWS: ses.NewAWS()}
	var challenges http.Handler
	if p.box != nil {
		challenges = certs.Challenges(p.acme)
	}
	p.servers = append(p.servers, &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: otelhttp.NewHandler(edgeHandler(cfg, challenges, httpapi.Deps{
			Pool: p.pool, Requests: requests, AWS: awsClients, Principal: &connection.Principal{ARN: cfg.AWSPrincipalARN, AWS: awsClients},
			Log: p.log, Hostname: cfg.Hostname, StartedAt: p.started, IPs: ips.Fleet{Cloud: p.cloud, Pool: p.pool}, Secrets: p.box,
			WebhookAllowPrivate: cfg.WebhookAllowPrivate,
			GiveUpAfter:         cfg.SendGiveUpAfter, ReportsRetention: cfg.ReportsRetention, RetryBase: cfg.SendRetryBase, RetryMax: cfg.SendRetryMax,
			Enqueuer: p.enqueuer, Warmup: ips.Warmup(cfg.WarmupSchedule), PublicURL: cfg.PublicURL,
			OAuth: oauthProviders(cfg),
		}), "afluem",
			otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method })),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	})
	if !cfg.Submission() {
		if cfg.Hostname != "" {
			p.log.WarnContext(ctx, "SMTP submission is off: set AFLUEM_SECRET_KEY to seal its certificate, or AFLUEM_SUBMISSION_HOSTNAME to name it")
		}
		return nil
	}
	listener := &submission.Server{
		Pool: p.pool, Enqueuer: p.enqueuer, Hostname: cfg.SubmissionHostname, Certificate: p.certs.For(cfg.SubmissionHostname),
		Log: p.log, Now: time.Now, Heartbeat: 30 * time.Second, Requests: requests,
	}
	p.listen("smtp submission", cfg.SubmissionAddr, p.limitSMTP("submission", listener.Serve))
	return nil
}

// jobs runs the background loops. Each is safe with several replicas: the
// ones that claim rows do so with FOR UPDATE SKIP LOCKED or leases, and
// the others run one pass at a time over every replica (jobs.Runner).
func (p *process) jobs() error {
	cfg, pool, log := p.cfg, p.pool, p.log
	metrics, err := ingest.NewMetrics(prometheus.DefaultRegisterer)
	if err != nil {
		return err
	}
	awsClients := connection.SES{AWS: ses.NewAWS()}
	principal := &connection.Principal{ARN: cfg.AWSPrincipalARN, AWS: awsClients}
	fleet := ips.Fleet{Cloud: p.cloud, Pool: pool}
	checker := &connection.Checker{Pool: pool, AWS: awsClients, Principal: principal, Log: log, Interval: time.Minute}
	hooks := &webhooks.Sender{Pool: pool, Secrets: p.box, Log: log, AllowPrivate: cfg.WebhookAllowPrivate, Interval: time.Second, PerEndpoint: 32, Concurrency: 128, Lease: 2 * time.Minute, Now: time.Now}
	p.workers = append(p.workers, worker.New(pool, log, metrics).Run, checker.Run, hooks.Run)

	provisioner := &ips.Provisioner{
		Pool: pool, Cloud: fleet, Resolver: net.DefaultResolver, Hostname: cfg.Hostname, Zones: ips.Zones(cfg.SpamhausDQSKey), Log: log,
		Retry: time.Minute, Warmup: ips.Warmup(cfg.WarmupSchedule), Now: time.Now,
	}
	reconciler := &ips.Reconciler{Pool: pool, Cloud: fleet, Log: log, Now: time.Now}
	domainChecker := &domains.Checker{Pool: pool, Resolver: net.DefaultResolver, Hostname: cfg.Hostname, Log: log, Interval: 15 * time.Minute, Now: time.Now}
	namer := &dmarc.Namer{
		Pool: pool, Resolver: net.DefaultResolver, Log: log, Refresh: 7 * 24 * time.Hour,
		Retry: time.Hour, Timeout: 5 * time.Second, Batch: 100, Now: time.Now,
	}
	compactor := &rollups.Compactor{Pool: pool, Log: log, Now: time.Now}
	keep := &retention.Retention{Pool: pool, Log: log, Messages: cfg.MessageRetention, Reports: cfg.ReportsRetention, RequestLogs: cfg.RequestLogRetention, Now: time.Now}
	engagement := &track.Processor{Pool: pool, Log: log, Batch: 1000, Now: time.Now}
	expiry := &queue.Expiry{Pool: pool, Log: log, GiveUpAfter: cfg.SendGiveUpAfter, Now: time.Now}
	runner := jobs.Runner{Pool: pool, Log: log}
	for _, l := range []jobs.Loop{
		{Name: "ips.provisioner", Interval: 30 * time.Second, Once: provisioner.Drain},
		{Name: "ips.reconciler", Interval: 5 * time.Minute, Once: reconciler.Once},
		{Name: "domains.checker", Interval: time.Minute, Once: func(ctx context.Context) error {
			if domainChecker.Hostname == "" {
				return nil
			}
			return domainChecker.Once(ctx)
		}},
		{Name: "dmarc.namer", Interval: time.Minute, Once: func(ctx context.Context) error {
			_, err := namer.Once(ctx)
			return err
		}},
		{Name: "rollups.compactor", Interval: 10 * time.Minute, Once: func(ctx context.Context) error {
			_, err := compactor.Once(ctx)
			return err
		}},
		{Name: "retention", Interval: 10 * time.Minute, Once: func(ctx context.Context) error {
			_, err := keep.Once(ctx)
			return err
		}},
		{Name: "track.processor", Interval: 2 * time.Second, Once: func(ctx context.Context) error {
			_, err := engagement.Once(ctx)
			return err
		}},
		{Name: "queue.expiry", Interval: time.Minute, Once: func(ctx context.Context) error {
			for {
				n, err := expiry.Expire(ctx, 500)
				if err != nil || n < 500 {
					return err
				}
			}
		}},
	} {
		p.workers = append(p.workers, func(ctx context.Context) error { return runner.Run(ctx, l) })
	}
	if p.box != nil {
		orderer := p.orderer()
		p.workers = append(p.workers, func(ctx context.Context) error {
			return runner.Run(ctx, jobs.Loop{Name: "certs.orderer", Interval: time.Minute, Once: orderer.Once})
		})
		keys := &rekey.Rekey{Pool: pool, Box: p.box, Log: log}
		p.workers = append(p.workers, func(ctx context.Context) error {
			return runner.Run(ctx, jobs.Loop{Name: "secrets.rekey", Interval: time.Hour, Once: func(ctx context.Context) error {
				_, err := keys.Once(ctx)
				return err
			}})
		})
	}
	if cfg.TLSReportFrom != "" {
		reporter := &tlsrpt.Reporter{
			Pool: pool, Resolver: net.DefaultResolver, Client: webhooks.SafeClient(false), Hostname: cfg.Hostname, From: cfg.TLSReportFrom,
			Interval: time.Minute, Batch: 100, Now: time.Now, Log: log,
		}
		if p.enqueuer != nil {
			reporter.Enqueuer = p.enqueuer
		}
		p.workers = append(p.workers, reporter.Run)
	}
	return nil
}

// delivery runs this MTA node: it records itself with its settings
// under a token of this boot, refusing to start while another live
// process holds its id or its interface, owns the addresses on its
// network interface (off EC2, the host's addresses no live node owns),
// delivers the rows it can send from them, and listens on 25 (inbound),
// 80 (ACME HTTP-01) and 443 (MTA-STS). The engine and the inbound server
// reach the database only through the port (queue.Node, handoff.Store).
func (p *process) delivery(ctx context.Context) error {
	cfg := p.cfg
	settings := p.settings()
	node := port.Node{ID: cfg.NodeID, Instance: uuid.New(), Interface: p.networkInterface(ctx), Settings: settings}
	if node.Interface == "" {
		node.Addresses = hostAddresses()
	}
	api := &queue.Node{
		Pool: p.pool, Log: p.log, ID: cfg.NodeID, Hostname: cfg.Hostname, Settings: settings, Secrets: p.box, Tracking: p.keys,
		Lease: cfg.SendSendingTimeout, RetryBase: cfg.SendRetryBase, RetryMax: cfg.SendRetryMax, GiveUpAfter: cfg.SendGiveUpAfter,
		Warmup: ips.Warmup(cfg.WarmupSchedule), TLSReports: cfg.TLSReportFrom != "", Now: time.Now,
		Policies: &mtasts.Policies{Pool: p.pool, Resolver: net.DefaultResolver, Client: webhooks.SafeClient(false), Now: time.Now},
	}
	moved, err := api.See(ctx, node)
	if err != nil {
		return err
	}
	p.log.InfoContext(ctx, "delivery node", "node", node.ID, "interface", node.Interface, "adopted", moved)
	inboundServer := &inbound.Server{
		Port: &handoff.Store{Pool: p.pool, Hostname: cfg.Hostname, Now: time.Now}, Hostname: cfg.Hostname,
		Certificate: p.certs.For(cfg.Hostname), Log: p.log,
		Listening: func(ctx context.Context, l net.Listener) {
			beat.Beat(ctx, p.pool, l, inbound.Listener, 30*time.Second, time.Now, p.log)
		},
	}
	deliverer := &mta.Deliverer{
		Port: api, Resolver: net.DefaultResolver, Hostname: cfg.Hostname, MXPort: 25, Log: p.log,
		Interval: cfg.SendPollInterval, Settings: settings, Now: time.Now,
	}
	p.servers = append(p.servers, &http.Server{Addr: cfg.ACMEHTTPAddr, Handler: certs.Challenges(p.acme), ReadHeaderTimeout: 5 * time.Second})
	p.workers = append(p.workers,
		func(ctx context.Context) error { return mta.Beat(ctx, api, node, 30*time.Second, p.log) },
		deliverer.Run,
	)
	p.listen("smtp inbound", cfg.InboundAddr, p.limitSMTP("inbound", inboundServer.Serve))
	policy := p.policy()
	p.listen("https mta-sts", cfg.HTTPSAddr, func(ctx context.Context, l net.Listener) error {
		return policy.Serve(ctx, l, p.certs.TLSConfig())
	})
	return nil
}

// hostAddresses lists the addresses configured on the host's interfaces,
// other than loopback and link-local ones.
func hostAddresses() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, n.IP.String())
	}
	return out
}

// networkInterface is AFLUEM_EC2_NETWORK_INTERFACE, or the instance's
// primary interface from the instance metadata, or empty off EC2.
func (p *process) networkInterface(ctx context.Context) string {
	if p.cfg.EC2Interface != "" {
		return p.cfg.EC2Interface
	}
	mctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	eni, err := p.cloud.NetworkInterface(mctx)
	if err != nil {
		p.log.InfoContext(ctx, "delivery node without an EC2 network interface: it sends from the host's addresses no live node owns", "node", p.cfg.NodeID, "error", err)
		return ""
	}
	return eni
}

// track serves open and click tracking on the tracking subdomains. With
// AFLUEM_TRACK_TLS_ADDR it serves the pixel and the redirects over HTTPS
// with the certificate the jobs role's orderer stored for each verified
// tracking host, and the ACME HTTP-01 challenges and a redirect to https
// on AFLUEM_TRACK_ADDR. Without it, a proxy in front terminates TLS: the
// role serves only AFLUEM_TRACK_ADDR, with the on-demand TLS check at
// track.AskPath. The verified hosts and the certificates are read into
// memory by loops, and events wait in a buffer and reach tracking_events
// in batches, so no request waits for the database.
func (p *process) track(ctx context.Context) {
	cfg, pool, log := p.cfg, p.pool, p.log
	buffer := track.NewBuffer(track.PostgresSink{Pool: pool}.Write, log, 1<<16)
	hosts := &track.Hosts{Pool: pool, Log: log}
	if err := hosts.Refresh(ctx); err != nil {
		log.WarnContext(ctx, "tracking hosts not read", "error", err)
	}
	t := &track.Server{Keys: p.keys, Record: buffer.Record, Hosts: hosts, Proxies: clientip.Trusted(cfg.TrustedProxies), Now: time.Now}
	p.servers = append(p.servers, &http.Server{Addr: cfg.TrackAddr, Handler: t.HTTPHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second})
	if cfg.TrackTLSAddr != "" {
		t.Certificates, t.Challenges = p.certs, certs.Challenges(p.acme)
		p.servers = append(p.servers, &http.Server{Addr: cfg.TrackTLSAddr, Handler: t.Handler(), TLSConfig: t.TLSConfig(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second})
	}
	p.workers = append(p.workers, buffer.Run, func(ctx context.Context) error { return hosts.Run(ctx, 30*time.Second) })
}

// edgeHandler is publicHandler behind the client address of
// AFLUEM_TRUSTED_PROXIES and the HTTP metrics.
func edgeHandler(cfg config.Config, challenges http.Handler, deps httpapi.Deps) http.Handler {
	return clientip.Trusted(cfg.TrustedProxies).Handler(metrics.HTTP(publicHandler(cfg, challenges, deps)))
}

// publicHandler is the edge's HTTP handler; challenges, when set, answers
// the ACME HTTP-01 challenges of the submission hostname.
func publicHandler(cfg config.Config, challenges http.Handler, deps httpapi.Deps) http.Handler {
	mux := http.NewServeMux()
	if challenges != nil {
		mux.Handle("/.well-known/acme-challenge/", challenges)
	}
	mux.Handle("/v1/", httpapi.New(deps))
	mux.Handle(compat.Prefix, httpapi.Compat(deps, all.Providers...))
	mux.Handle("/mcp", httpapi.MCP(deps))
	mux.Handle("/.well-known/", httpapi.OAuthMetadata(cfg.PublicURL))
	mux.Handle("/oauth/", httpapi.OAuth(deps))
	docs := docsite.Handler()
	mux.Handle("/docs", docs)
	mux.Handle(docsite.Prefix, docs)
	mux.Handle("/", web.Handler(web.RuntimeConfig{Version: version.String(), PublicURL: cfg.PublicURL, API: "server"}))
	return mux
}

// databaseReady fails until the database answers and carries at least the
// migrations of this binary. A newer schema stays ready: during a rolling
// upgrade the new version migrates first while old pods keep serving, which
// is why every migration must stay compatible with the previous release.
func databaseReady(pool *pgxpool.Pool) health.Check {
	return func(ctx context.Context) error {
		if _, err := store.New(pool).GetInstance(ctx); err != nil {
			return errors.New("database unavailable or not migrated")
		}
		current, latest, err := database.Status(ctx, pool)
		if err != nil {
			return errors.New("migration status unavailable")
		}
		if current < latest {
			return fmt.Errorf("schema at version %d, this binary needs %d", current, latest)
		}
		return nil
	}
}

func serve(ctx context.Context, timeout time.Duration, log *slog.Logger, servers []*http.Server, workers []func(context.Context) error) error {
	listeners := make([]net.Listener, 0, len(servers))
	for _, s := range servers {
		ln, err := new(net.ListenConfig).Listen(ctx, "tcp", s.Addr)
		if err != nil {
			for _, l := range listeners {
				_ = l.Close()
			}
			return err
		}
		listeners = append(listeners, ln)
	}
	g, gctx := errgroup.WithContext(ctx)
	for i, s := range servers {
		log.InfoContext(ctx, "listening", "addr", listeners[i].Addr().String())
		g.Go(func() error {
			serve := s.Serve
			if s.TLSConfig != nil {
				serve = func(l net.Listener) error { return s.ServeTLS(l, "", "") }
			}
			if err := serve(listeners[i]); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		})
	}
	for _, w := range workers {
		g.Go(func() error { return w(gctx) })
	}
	g.Go(func() error {
		<-gctx.Done()
		log.Info("shutting down", "timeout", timeout)
		sctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var errs []error
		for _, s := range servers {
			errs = append(errs, s.Shutdown(sctx))
		}
		return errors.Join(errs...)
	})
	return g.Wait()
}

// oauthProviders are the sign-in providers whose app the operator configured.
func oauthProviders(cfg config.Config) map[string]oauth.Provider {
	out := map[string]oauth.Provider{}
	if cfg.GitHubClientID != "" {
		out[oauth.GitHub] = oauth.NewGitHub(cfg.GitHubClientID, cfg.GitHubClientSecret)
	}
	if cfg.GoogleClientID != "" {
		out[oauth.Google] = oauth.NewGoogle(cfg.GoogleClientID, cfg.GoogleClientSecret)
	}
	return out
}
