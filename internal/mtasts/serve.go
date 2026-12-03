package mtasts

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// PolicyPath is where a policy file is served (RFC 8461 section 3.2).
const PolicyPath = "/.well-known/mta-sts.txt"

// ServedMaxAge is the max_age of the policy the instance serves: one
// week, long enough to cover an outage of the policy host, short enough
// to undo enforce within days.
const ServedMaxAge = 7 * 24 * time.Hour

// DefaultMode is the mode of the policy the instance serves until an
// admin changes it.
const DefaultMode = ModeTesting

// StoredMode reads the mode of the policy the instance serves.
func StoredMode(pool *pgxpool.Pool) func(context.Context) (Mode, error) {
	return func(ctx context.Context) (Mode, error) {
		m, err := store.New(pool).GetServedMTASTSMode(ctx)
		if err != nil {
			return "", fmt.Errorf("mtasts: mode: %w", err)
		}
		return Mode(m), nil
	}
}

// SetMode stores the mode of the policy the instance serves.
func SetMode(ctx context.Context, pool *pgxpool.Pool, mode Mode, now time.Time) error {
	if mode != ModeTesting && mode != ModeEnforce {
		return fmt.Errorf("mtasts: mode %q", mode)
	}
	if err := store.New(pool).SetServedMTASTSMode(ctx, store.SetServedMTASTSModeParams{Mode: string(mode), At: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
		return fmt.Errorf("mtasts: set mode: %w", err)
	}
	return nil
}

// Record is a DNS record to publish in the zone of the hostname.
type Record struct {
	Type, Host, Value string
}

// Records are what the zone of hostname needs for senders to find the
// policy of mode: an MX of the hostname to itself, since RFC 8461 checks
// MX hosts only, the policy host pointing at the instance, and the
// _mta-sts record with the policy's id, and the _smtp._tls record that
// sends the senders' TLS reports (RFC 8460) to tlsrpt@<hostname>.
func Records(mode Mode, hostname string) []Record {
	h := lowerASCII(strings.TrimSuffix(hostname, "."))
	return []Record{
		{"MX", h, "10 " + h},
		{"CNAME", "mta-sts." + h, h},
		{"TXT", "_mta-sts." + h, "v=STSv1; id=" + PolicyID(PolicyText(mode, h))},
		{"TXT", "_smtp._tls." + h, "v=TLSRPTv1; rua=mailto:tlsrpt@" + h},
	}
}

// PolicyText is the policy file of the instance's own inbound: mode, and
// hostname as its one MX.
func PolicyText(mode Mode, hostname string) string {
	return fmt.Sprintf("version: STSv1\r\nmode: %s\r\nmx: %s\r\nmax_age: %d\r\n", mode, lowerASCII(hostname), int64(ServedMaxAge/time.Second))
}

// PolicyID is the id of text for the _mta-sts TXT record: it changes
// whenever the policy does, as RFC 8461 section 3.1 asks.
func PolicyID(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:10])
}

// Server serves the instance's policy file at mta-sts.<Hostname> and at
// mta-sts.bounce.<domain> for each domain Known reports.
type Server struct {
	Hostname string
	// Mode reads the mode of the policy at each request.
	Mode func(ctx context.Context) (Mode, error)
	// Known reports whether the policy covers bounce.<domain>; nil covers
	// none.
	Known func(ctx context.Context, domain string) (bool, error)
}

// Allowed reports whether host is a name the server answers for, so a
// certificate may be requested for it.
func (s *Server) Allowed(ctx context.Context, host string) (bool, error) {
	host = lowerASCII(strings.TrimSuffix(host, "."))
	name, ok := strings.CutPrefix(host, "mta-sts.")
	switch {
	case !ok:
		return false, nil
	case name == lowerASCII(s.Hostname):
		return true, nil
	}
	domain, ok := strings.CutPrefix(name, "bounce.")
	if !ok || domain == "" || s.Known == nil {
		return false, nil
	}
	return s.Known(ctx, domain)
}

// ServeHTTP answers GET and HEAD of PolicyPath on an allowed host with
// the policy, and anything else with 404.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if r.URL.Path != PolicyPath || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	ok, err := s.Allowed(r.Context(), host)
	if err != nil {
		http.Error(w, "policy unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	mode, err := s.Mode(r.Context())
	if err != nil {
		http.Error(w, "policy unavailable", http.StatusServiceUnavailable)
		return
	}
	text := PolicyText(mode, s.Hostname)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(text)))
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(text))
}

// Serve answers HTTPS on l with tc, at least TLS 1.2, until ctx ends.
func (s *Server) Serve(ctx context.Context, l net.Listener, tc *tls.Config) error {
	tc = tc.Clone()
	tc.MinVersion = max(tc.MinVersion, tls.VersionTLS12)
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	if err := srv.Serve(tls.NewListener(l, tc)); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("mtasts: %w", err)
	}
	return nil
}
