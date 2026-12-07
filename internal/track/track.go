// Package track is open and click tracking: the role that serves the open
// pixel and the redirects of tracked links on each customer's tracking
// subdomain, and the jobs loops that turn the stored events into counters
// and webhooks (Processor). The links and their tokens are
// signed by package links. A request reads only its token and memory
// (Hosts, certs.Store), so it answers while the database is down; events
// wait in a Buffer and reach the database in batches.
package track

import (
	"crypto/tls"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/clientip"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/track/links"
)

// pixel is a transparent 1x1 GIF.
var pixel = []byte{
	0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00,
	0xff, 0xff, 0xff, 0x21, 0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x00,
	0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44, 0x01, 0x00, 0x3b,
}

// AskPath answers 200 for a verified tracking host and 404 for any other
// name: the on-demand TLS check of a proxy that terminates TLS in front
// of the track role, such as Caddy's on_demand_tls ask.
const AskPath = "/.well-known/afluem/tracking-host"

// Server serves the tracking endpoints.
type Server struct {
	Keys *links.Keys
	// Record takes each event the server sees, such as Buffer.Record;
	// nil drops them.
	Record func(Event) bool
	// Certificates holds the certificate of each tracking host for the
	// HTTPS listener; nil is proxy mode, where a proxy in front
	// terminates TLS and asks AskPath before it orders a certificate.
	Certificates *certs.Store
	// Challenges answers the ACME HTTP-01 challenges of the tracking
	// hosts; nil answers none.
	Challenges http.Handler
	// Hosts tells the verified tracking hosts of the domains with
	// tracking on.
	Hosts interface {
		Allowed(host string) (ok, known bool)
	}
	// Proxies are the trusted proxies whose X-Forwarded-For names the
	// client and whose X-Forwarded-Proto https marks a request they
	// received over TLS.
	Proxies clientip.Trusted
	Now     func() time.Time
}

func (s *Server) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

// Handler serves the pixel at /o/<token> and the redirects at /c/<token>
// on the HTTPS listener; anything else is 404.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /o/{token}", s.open)
	mux.HandleFunc("GET /c/{token}", s.click)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "This host carries tracked links and opens.", http.StatusNotFound)
	})
	return s.Proxies.Handler(mux)
}

// HTTPHandler serves the HTTP listener: the ACME HTTP-01 challenges of
// the tracking hosts, the on-demand TLS check at AskPath, the tracking
// endpoints for a request a trusted proxy received over TLS, and a
// redirect to https for the rest.
func (s *Server) HTTPHandler() http.Handler {
	tracking := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, certs.ChallengePrefix) && s.Challenges != nil:
			s.Challenges.ServeHTTP(w, r)
		case r.URL.Path == AskPath:
			s.ask(w, r)
		case r.Header.Get("X-Forwarded-Proto") == "https" && s.fromProxy(r):
			tracking.ServeHTTP(w, r)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			host, _, _ := strings.Cut(r.Host, ":")
			if !s.mayRedirect(host) {
				http.Error(w, "Not a tracking host of this instance.", http.StatusNotFound)
				return
			}
			http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect) //nolint:gosec // G710: only to a tracking host, see mayRedirect
		default:
			http.Error(w, "Use HTTPS.", http.StatusBadRequest)
		}
	})
}

func (s *Server) ask(w http.ResponseWriter, r *http.Request) {
	host := strings.ToLower(strings.TrimSuffix(r.URL.Query().Get("domain"), "."))
	if host == "" || s.Hosts == nil {
		http.NotFound(w, r)
		return
	}
	ok, known := s.Hosts.Allowed(host)
	switch {
	case !known:
		http.Error(w, "The tracking hosts are not read yet.", http.StatusServiceUnavailable)
	case !ok:
		http.NotFound(w, r)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

// TLSConfig is the configuration of the HTTPS listener: the certificate
// of each tracking host, from memory.
func (s *Server) TLSConfig() *tls.Config {
	if s.Certificates == nil {
		return (&certs.Store{}).TLSConfig()
	}
	return s.Certificates.TLSConfig()
}

func noStore(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	h.Set("Pragma", "no-cache")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
}

// open answers the pixel whatever the token holds, so a mail client never
// shows a broken image, and records an open only for a signed token.
func (s *Server) open(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.Header().Set("Content-Type", "image/gif")
	if id, err := s.Keys.ParseOpen(r.PathValue("token")); err == nil {
		s.record(r, Event{QueueID: id, Type: Opened, Link: -1})
	}
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(pixel)
}

// click redirects to the target its token signs, and answers 404 to any
// other token: the server never redirects to an address it did not sign.
func (s *Server) click(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	c, err := s.Keys.ParseClick(r.PathValue("token"))
	if err != nil {
		http.Error(w, "This link is not valid. Open the original email again.", http.StatusNotFound)
		return
	}
	s.record(r, Event{QueueID: c.QueueID, Type: Clicked, Link: c.Link, URL: c.URL})
	http.Redirect(w, r, c.URL, http.StatusFound)
}

func (s *Server) record(r *http.Request, e Event) {
	ip := clientip.Addr(r)
	e.At = s.now().UTC()
	e.UserAgent = r.UserAgent()
	if ip.IsValid() {
		e.IP = ip.String()
	}
	e.Machine = MachineOf(r, e.Type, ip)
	if r.Method == http.MethodHead && e.Machine == "" {
		e.Machine = MachineScanner
	}
	metrics.TrackingEvents.WithLabelValues(e.Type, e.Machine).Inc()
	if s.Record != nil {
		s.Record(e)
	}
}

// fromProxy reports whether r came straight from a trusted proxy.
func (s *Server) fromProxy(r *http.Request) bool {
	peer := clientip.Addr(r)
	return peer.IsValid() && slices.ContainsFunc(s.Proxies, func(p netip.Prefix) bool { return p.Contains(peer) })
}

// mayRedirect reports whether the HTTP listener sends a request for host
// on to https: a verified tracking host, or any host before the first
// read of the hosts, so tracked links keep working while the database is
// down at start.
func (s *Server) mayRedirect(host string) bool {
	if s.Hosts == nil {
		return false
	}
	ok, known := s.Hosts.Allowed(strings.ToLower(strings.TrimSuffix(host, ".")))
	return ok || !known
}
