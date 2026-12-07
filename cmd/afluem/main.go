// Command afluem runs an Afluem instance.
//
//	afluem serve            run the processes named in AFLUEM_MODES
//	afluem migrate          apply pending database migrations and exit
//	afluem health           exit 0 when the local instance is ready
//	afluem config markdown  print the configuration reference
//	afluem config env       print a .env.example
//	afluem metrics names    print the name of every metric family
//	afluem version          print the version
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/afluem/afluem/internal/app"
	"github.com/afluem/afluem/internal/config"
	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/telemetry"
	"github.com/afluem/afluem/internal/version"
)

const usage = `usage: afluem <command>

commands:
  serve            run the processes named in AFLUEM_MODES
  migrate          apply pending database migrations and exit
  health           exit 0 when the local instance is ready (for container healthchecks)
  config markdown  print the configuration reference
  config env       print a .env.example
  metrics names    print the name of every metric family, one per line
  version          print the version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, version.String())
		return 0
	case "config":
		if len(args) == 2 && args[1] == "markdown" {
			fmt.Fprint(stdout, config.Markdown())
			return 0
		}
		if len(args) == 2 && args[1] == "env" {
			fmt.Fprint(stdout, config.EnvExample())
			return 0
		}
		fmt.Fprint(stderr, usage)
		return 2
	case "metrics":
		if len(args) != 2 || args[1] != "names" {
			fmt.Fprint(stderr, usage)
			return 2
		}
		names, err := app.MetricNames()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		for _, n := range names {
			fmt.Fprintln(stdout, n)
		}
		return 0
	case "serve", "migrate":
		cfg, err := config.Load(os.LookupEnv)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		log := telemetry.NewLogger(stderr, cfg.LogLevel, cfg.LogFormat)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		go func() {
			<-ctx.Done()
			stop()
		}()
		log.Info("afluem starting", "command", args[0], "version", version.String(), "modes", cfg.Modes)
		if args[0] == "migrate" {
			err = migrate(ctx, cfg)
		} else {
			err = app.Run(ctx, cfg, log)
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Error("afluem stopped", "error", err)
			return 1
		}
		return 0
	case "health":
		return health(stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "afluem: unknown command %q\n\n%s", args[0], usage)
	return 2
}

func health(stderr io.Writer) int {
	addr, ok := os.LookupEnv("AFLUEM_ADMIN_ADDR")
	if !ok || addr == "" {
		addr = ":9090"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintln(stderr, "AFLUEM_ADMIN_ADDR:", err)
		return 2
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", nil)
	if err != nil {
		fmt.Fprintln(stderr, "not ready:", err)
		return 1
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintln(stderr, "not ready:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		fmt.Fprintf(stderr, "not ready: %s %s\n", resp.Status, body)
		return 1
	}
	return 0
}

func migrate(ctx context.Context, cfg config.Config) error {
	pool, err := database.Open(ctx, cfg.DatabaseURL, 0)
	if err != nil {
		return err
	}
	defer pool.Close()
	return database.Migrate(ctx, pool, telemetry.NewLogger(os.Stderr, cfg.LogLevel, cfg.LogFormat))
}
