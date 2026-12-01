// Package config loads the instance configuration from AFLUEM_* environment
// variables. The Config struct is the single source of the variable names,
// defaults and descriptions: the loader, the validation, the docs page and
// .env.example are all derived from its tags.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config is the configuration of one afluem process.
type Config struct {
	Modes           []string      `env:"AFLUEM_MODES" default:"api" doc:"Comma-separated roles this process runs. Available: api (the public API and the console), worker (reads the events of every provider connection into the database."`
	HTTPAddr        string        `env:"AFLUEM_HTTP_ADDR" default:":8080" doc:"Address of the public server: the API under /v1 and the console."`
	AdminAddr       string        `env:"AFLUEM_ADMIN_ADDR" default:":9090" doc:"Address of the admin server: /livez, /readyz and /metrics. Do not expose it publicly."`
	PublicURL       string        `env:"AFLUEM_PUBLIC_URL" default:"http://localhost:8080" doc:"URL where users reach this instance, used in links the instance generates."`
	DatabaseURL     string        `env:"AFLUEM_DATABASE_URL" required:"true" secret:"true" doc:"PostgreSQL connection URL, such as postgres://afluem:secret@db:5432/afluem."`
	Migrate         bool          `env:"AFLUEM_MIGRATE" default:"true" doc:"Apply pending database migrations at boot. Set false when a separate job runs afluem migrate."`
	LogLevel        string        `env:"AFLUEM_LOG_LEVEL" default:"info" doc:"Minimum log level: debug, info, warn or error."`
	LogFormat       string        `env:"AFLUEM_LOG_FORMAT" default:"json" doc:"Log format: json or text."`
	OTelEndpoint    string        `env:"AFLUEM_OTEL_ENDPOINT" doc:"OTLP/HTTP endpoint for traces, such as http://otel-collector:4318. Empty disables tracing."`
	ShutdownTimeout time.Duration `env:"AFLUEM_SHUTDOWN_TIMEOUT" default:"30s" doc:"How long to wait for in-flight requests when stopping."`
}

// Modes a process can run.
const (
	ModeAPI    = "api"
	ModeWorker = "worker"
)

var knownModes = []string{ModeAPI, ModeWorker}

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
	case time.Duration:
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			return fmt.Errorf("%q is not a duration such as 30s", raw)
		}
		field.SetInt(int64(d))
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
