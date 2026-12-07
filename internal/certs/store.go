package certs

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/afluem/afluem/internal/jobs"
	"github.com/afluem/afluem/internal/store"
)

// ErrNoCertificate means the Store holds no certificate for the name a
// client asked for.
var ErrNoCertificate = errors.New("certs: no certificate for this name yet")

// Store holds the stored certificates in memory for the TLS listeners of
// a process. Refresh reads the ones that changed; a handshake reads only
// memory, so it answers while the database is down.
type Store struct {
	Cache Cache
	Log   *slog.Logger

	mu      sync.RWMutex
	certs   map[string]*tls.Certificate
	version map[string]time.Time
}

// Refresh reads every certificate stored or renewed since the last
// Refresh.
func (s *Store) Refresh(ctx context.Context) error {
	rows, err := store.New(s.Cache.Pool).ListACMECertificates(ctx)
	if err != nil {
		return fmt.Errorf("certs: list: %w", err)
	}
	var errs []error
	for _, r := range rows {
		s.mu.RLock()
		seen, ok := s.version[r.Key]
		s.mu.RUnlock()
		if ok && seen.Equal(r.UpdatedAt.Time) {
			continue
		}
		data, err := s.Cache.Get(ctx, r.Key)
		if errors.Is(err, autocert.ErrCacheMiss) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		c, err := tls.X509KeyPair(data, data)
		if err != nil {
			errs = append(errs, fmt.Errorf("certs: %s: %w", r.Key, err))
			continue
		}
		s.mu.Lock()
		if s.certs == nil {
			s.certs, s.version = map[string]*tls.Certificate{}, map[string]time.Time{}
		}
		s.certs[r.Key], s.version[r.Key] = &c, r.UpdatedAt.Time
		s.mu.Unlock()
	}
	return errors.Join(errs...)
}

// Run refreshes the store at once and then every interval until ctx
// ends; a failed refresh keeps the certificates already read.
func (s *Store) Run(ctx context.Context, interval time.Duration) error {
	return jobs.Every(ctx, interval, s.Log, "certificates not read", s.Refresh)
}

// For returns a GetCertificate that answers a client without SNI with
// the certificate of name.
func (s *Store) For(name string) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		sni := strings.ToLower(strings.TrimSuffix(hello.ServerName, "."))
		if sni == "" {
			sni = name
		}
		s.mu.RLock()
		c := s.certs[sni]
		s.mu.RUnlock()
		if c == nil {
			return nil, fmt.Errorf("%w: %q", ErrNoCertificate, sni)
		}
		return c, nil
	}
}

// TLSConfig serves the certificate of the name a client asks for, at
// least TLS 1.2.
func (s *Store) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: s.For("")}
}

// ChallengePrefix is the path of the ACME HTTP-01 challenges.
const ChallengePrefix = "/.well-known/acme-challenge/"

// Challenges answers the ACME HTTP-01 challenges the Orderer stored, so
// the CA may reach any role on port 80 of a name.
func Challenges(c Cache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.URL.Path, ChallengePrefix)
		if !ok || token == "" || strings.Contains(token, "/") || strings.Contains(token, "+") {
			http.NotFound(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		data, err := c.Get(ctx, token+"+http-01")
		switch {
		case errors.Is(err, autocert.ErrCacheMiss):
			http.NotFound(w, r)
		case err != nil:
			http.Error(w, "The challenge could not be read.", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(data) //nolint:gosec // G705: the key authorization the orderer stored, served as plain text
		}
	})
}
