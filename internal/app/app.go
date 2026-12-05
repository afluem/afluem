// Package app wires one afluem process: configuration, logs, tracing, the
// database, migrations, and the servers and workers of the configured
// modes.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"golang.org/x/crypto/acme"
	"golang.org/x/sync/errgroup"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/config"
	"github.com/afluem/afluem/internal/connection"
	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/docsite"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/health"
	"github.com/afluem/afluem/internal/httpapi"
	"github.com/afluem/afluem/internal/inbound"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/oauth"
	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/send"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/submission"
	"github.com/afluem/afluem/internal/telemetry"
	"github.com/afluem/afluem/internal/tlsrpt"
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

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if cfg.Migrate {
		if err := database.Migrate(ctx, pool, log); err != nil {
			return err
		}
	} else if err := database.CheckKnown(ctx, pool); err != nil {
		return err
	}

	awsClients := connection.SES{AWS: ses.NewAWS()}
	cloud := &ips.EC2{Interface: cfg.EC2Interface}
	box, err := secrets.New(cfg.SecretKey)
	if err != nil {
		return err
	}
	principal := &connection.Principal{ARN: cfg.AWSPrincipalARN, AWS: awsClients}
	deliverer := &mta.Deliverer{
		Pool: pool, Resolver: net.DefaultResolver, Hostname: cfg.Hostname, Port: 25, Log: log,
		Interval: cfg.SendPollInterval, Batch: cfg.SendBatchSize, RetryBase: cfg.SendRetryBase, RetryMax: cfg.SendRetryMax,
		GiveUpAfter: cfg.SendGiveUpAfter, Lease: cfg.SendSendingTimeout, Warmup: ips.Warmup(cfg.WarmupSchedule), Now: time.Now,
		Rate:       cfg.SendMXRate,
		Policies:   &mtasts.Policies{Pool: pool, Resolver: net.DefaultResolver, Client: webhooks.SafeClient(false), Now: time.Now},
		TLSReports: cfg.TLSReportFrom != "",
	}
	var enqueuer *mta.Enqueuer
	if box != nil {
		enqueuer = &mta.Enqueuer{Pool: pool, Secrets: box, Now: time.Now, Log: log}
	}

	servers := []*http.Server{{
		Addr:              cfg.AdminAddr,
		Handler:           health.Handler(map[string]health.Check{"database": databaseReady(pool)}),
		ReadHeaderTimeout: 5 * time.Second,
	}}
	if cfg.Has(config.ModeAPI) {
		servers = append(servers, &http.Server{
			Addr: cfg.HTTPAddr,
			Handler: otelhttp.NewHandler(publicHandler(cfg, httpapi.Deps{
				Pool: pool, AWS: awsClients, Principal: principal, Log: log, Hostname: cfg.Hostname, StartedAt: started, IPs: cloud, Secrets: box, WebhookAllowPrivate: cfg.WebhookAllowPrivate,
				GiveUpAfter: cfg.SendGiveUpAfter, ReportsRetention: cfg.ReportsRetention, RetryBase: cfg.SendRetryBase, RetryMax: cfg.SendRetryMax,
				Enqueuer: enqueuer, Deliverer: deliverer, Warmup: ips.Warmup(cfg.WarmupSchedule), PublicURL: cfg.PublicURL,
				OAuth: oauthProviders(cfg),
			}), "afluem",
				otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method })),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       120 * time.Second,
		})
	}
	clock, err := database.NewClockWatch(prometheus.DefaultRegisterer, pool, log, time.Minute)
	if err != nil {
		return err
	}
	workers := []func(context.Context) error{clock.Run}
	if cfg.Has(config.ModeWorker) {
		metrics, err := ingest.NewMetrics(prometheus.DefaultRegisterer)
		if err != nil {
			return err
		}
		workers = append(workers, worker.New(pool, log, metrics).Run)
		sendMetrics, err := send.NewMetrics(prometheus.DefaultRegisterer)
		if err != nil {
			return err
		}
		workers = append(workers, worker.NewDispatcher(pool, log, sendConfig(cfg), sendMetrics).Run)
		checker := &connection.Checker{Pool: pool, AWS: awsClients, Principal: principal, Log: log, Interval: time.Minute}
		workers = append(workers, checker.Run)
		provisioner := &ips.Provisioner{
			Pool: pool, Cloud: cloud, Resolver: net.DefaultResolver, Hostname: cfg.Hostname, Zones: ips.Zones(cfg.SpamhausDQSKey), Log: log,
			Interval: 30 * time.Second, Retry: time.Minute, Warmup: ips.Warmup(cfg.WarmupSchedule), Now: time.Now,
		}
		workers = append(workers, provisioner.Run)
		reconciler := &ips.Reconciler{Pool: pool, Cloud: cloud, Log: log, Interval: 5 * time.Minute, Now: time.Now}
		workers = append(workers, reconciler.Run)
		domainChecker := &domains.Checker{Pool: pool, Resolver: net.DefaultResolver, Hostname: cfg.Hostname, Log: log, Interval: 15 * time.Minute, Now: time.Now}
		workers = append(workers, domainChecker.Run)
		namer := &dmarc.Namer{
			Pool: pool, Resolver: net.DefaultResolver, Log: log, Interval: time.Minute, Refresh: 7 * 24 * time.Hour,
			Retry: time.Hour, Timeout: 5 * time.Second, Batch: 100, Now: time.Now,
		}
		workers = append(workers, namer.Run)
		compactor := &rollups.Compactor{Pool: pool, Log: log, Interval: 10 * time.Minute, Retention: cfg.ReportsRetention, Now: time.Now}
		workers = append(workers, compactor.Run)
		workers = append(workers, deliverer.Run)
		hooks := &webhooks.Sender{Pool: pool, Secrets: box, Log: log, AllowPrivate: cfg.WebhookAllowPrivate, Interval: time.Second, Batch: 50, Concurrency: 8, Lease: 2 * time.Minute, Now: time.Now}
		workers = append(workers, hooks.Run)
		if cfg.TLSReportFrom != "" {
			reporter := &tlsrpt.Reporter{
				Pool: pool, Resolver: net.DefaultResolver, Client: webhooks.SafeClient(false), Hostname: cfg.Hostname, From: cfg.TLSReportFrom,
				Interval: time.Minute, Batch: 100, Now: time.Now, Log: log,
			}
			if enqueuer != nil {
				reporter.Enqueuer = enqueuer
			}
			workers = append(workers, reporter.Run)
		}
	}
	if cfg.Has(config.ModeSubmission) {
		policy := &mtasts.Server{Hostname: cfg.Hostname, Mode: mtasts.StoredMode(pool), Known: domains.Known(pool)}
		manager := certs.New(certs.Cache{Pool: pool, Box: box}, cfg.Hostname, cfg.ACMEEmail, &acme.Client{DirectoryURL: cfg.ACMEDirectory}, certs.PointingHere(net.DefaultResolver, cfg.Hostname, policy.Allowed))
		servers = append(servers, &http.Server{Addr: cfg.ACMEHTTPAddr, Handler: manager.HTTPHandler(http.NotFoundHandler()), ReadHeaderTimeout: 5 * time.Second})
		listener := &submission.Server{
			Pool: pool, Enqueuer: enqueuer, Hostname: cfg.Hostname, Certificate: manager.GetCertificate,
			Log: log, Now: time.Now, Heartbeat: 30 * time.Second,
		}
		inboundServer := &inbound.Server{
			Pool: pool, Hostname: cfg.Hostname, Certificate: manager.GetCertificate,
			Log: log, Now: time.Now, Heartbeat: 30 * time.Second,
		}
		workers = append(workers, func(ctx context.Context) error {
			l, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.SubmissionAddr)
			if err != nil {
				return fmt.Errorf("submission: %w", err)
			}
			log.InfoContext(ctx, "listening", "addr", l.Addr().String(), "protocol", "smtp submission")
			return listener.Serve(ctx, l)
		}, func(ctx context.Context) error {
			l, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.InboundAddr)
			if err != nil {
				return fmt.Errorf("inbound: %w", err)
			}
			log.InfoContext(ctx, "listening", "addr", l.Addr().String(), "protocol", "smtp inbound")
			return inboundServer.Serve(ctx, l)
		}, func(ctx context.Context) error {
			l, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.HTTPSAddr)
			if err != nil {
				return fmt.Errorf("https: %w", err)
			}
			log.InfoContext(ctx, "listening", "addr", l.Addr().String(), "protocol", "https mta-sts")
			return policy.Serve(ctx, l, manager.TLSConfig())
		}, func(ctx context.Context) error {
			go func() {
				if _, err := manager.GetCertificate(certs.Hello(cfg.Hostname)); err != nil {
					log.ErrorContext(ctx, "certificate", "hostname", cfg.Hostname, "error", err)
				}
			}()
			return nil
		})
	}
	return serve(ctx, cfg.ShutdownTimeout, log, servers, workers)
}

func sendConfig(cfg config.Config) send.Config {
	return send.Config{
		BatchSize:          cfg.SendBatchSize,
		PollInterval:       cfg.SendPollInterval,
		Concurrency:        cfg.SendConcurrency,
		Rate:               cfg.SendRate,
		DomainRate:         cfg.SendDomainRate,
		RetryBase:          cfg.SendRetryBase,
		RetryMax:           cfg.SendRetryMax,
		GiveUpAfter:        cfg.SendGiveUpAfter,
		SendingTimeout:     cfg.SendSendingTimeout,
		PauseWindow:        cfg.SendPauseWindow,
		PauseMinSent:       cfg.SendPauseMinSent,
		PauseBounceRate:    cfg.SendPauseBounceRate,
		PauseComplaintRate: cfg.SendPauseComplaintRate,
	}
}

func publicHandler(cfg config.Config, deps httpapi.Deps) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/v1/", httpapi.New(deps))
	mux.Handle("/mcp", httpapi.MCP(deps))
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
			if err := s.Serve(listeners[i]); !errors.Is(err, http.ErrServerClosed) {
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
