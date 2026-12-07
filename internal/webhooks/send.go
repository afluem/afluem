package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

const (
	requestTimeout = 15 * time.Second
	bodyLimit      = 4096
)

// Retention is how long a webhook delivery and its attempts stay; the
// retention job deletes older ones.
const Retention = 72 * time.Hour

// Errors of an attempt that got no response, as the API names them.
const (
	ErrorTimeout = "timeout"
	ErrorRefused = "connection_refused"
	ErrorTLS     = "tls"
)

// ErrBlockedAddress means the endpoint resolved to an address the instance
// does not send webhooks to: a loopback, link-local, unspecified or
// multicast address.
var ErrBlockedAddress = errors.New("webhooks: the endpoint resolves to a blocked address")

// SecretLabel binds the sealed signing secret of an endpoint to its id.
func SecretLabel(id string) string { return "webhook:" + id }

var sharedAddressSpace = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

// Blocked reports whether webhooks may not go to ip: a loopback,
// link-local, unspecified or multicast address always, and a private one
// (RFC 1918, 100.64.0.0/10, fc00::/7) unless allowPrivate.
func Blocked(ip net.IP, allowPrivate bool) bool {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	return !allowPrivate && (ip.IsPrivate() || sharedAddressSpace.Contains(ip))
}

// SafeClient sends webhooks: it connects only to addresses Blocked
// allows, after DNS resolution, follows no redirect and ignores proxies.
func SafeClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || Blocked(ip, allowPrivate) {
				return ErrBlockedAddress
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: requestTimeout,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       90 * time.Second,
			ForceAttemptHTTP2:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Sign is the webhook-signature value of a request under the Standard
// Webhooks scheme: v1, then the base64 HMAC-SHA256 of id.timestamp.body
// under the secret's key.
func Sign(secret, id string, timestamp int64, body []byte) (string, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return "", fmt.Errorf("webhooks: secret: %w", err)
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + strconv.FormatInt(timestamp, 10) + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Header is one header of a recorded request or response.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Sender delivers queued webhooks. Each enabled endpoint has its own
// loop, so a slow endpoint delays only its own deliveries: the loop claims
// up to PerEndpoint due deliveries of its endpoint, sends them at once,
// and claims again without waiting while the claim comes back full.
type Sender struct {
	Pool    *pgxpool.Pool
	Secrets *secrets.Box
	// Client sends the requests; nil uses SafeClient.
	Client *http.Client
	// AllowPrivate lets SafeClient reach private addresses.
	AllowPrivate bool
	Log          *slog.Logger
	// Interval is how often an endpoint with nothing due looks again, and
	// how often stalled and expired deliveries are settled.
	Interval time.Duration
	// PerEndpoint is the most deliveries of one endpoint a process sends
	// at once.
	PerEndpoint int
	// Concurrency is the most deliveries a process sends at once over all
	// its endpoints.
	Concurrency int
	Lease       time.Duration
	Now         func() time.Time

	slots chan struct{}
	ready sync.Once
}

func (s *Sender) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return SafeClient(s.AllowPrivate)
}

func (s *Sender) start() {
	s.ready.Do(func() {
		s.Client = s.client()
		s.slots = make(chan struct{}, max(s.Concurrency, 1))
	})
}

// Run sends due deliveries until ctx ends: every Interval it settles
// stalled and expired deliveries and starts or stops one loop per enabled
// endpoint.
func (s *Sender) Run(ctx context.Context) error {
	if s.Secrets == nil {
		s.Log.InfoContext(ctx, "webhooks are not sent: AFLUEM_SECRET_KEY is not set")
		<-ctx.Done()
		return nil
	}
	s.start()
	loops := map[pgtype.UUID]context.CancelFunc{}
	var wg sync.WaitGroup
	defer func() {
		for _, stop := range loops {
			stop()
		}
		wg.Wait()
	}()
	t := time.NewTicker(s.Interval)
	defer t.Stop()
	for {
		ids, err := s.settle(ctx)
		if err != nil && ctx.Err() == nil {
			s.Log.ErrorContext(ctx, "webhooks", "error", err)
		}
		if err == nil {
			enabled := map[pgtype.UUID]bool{}
			for _, id := range ids {
				enabled[id] = true
				if loops[id] == nil {
					lctx, stop := context.WithCancel(ctx)
					loops[id] = stop
					wg.Go(func() { s.endpoint(lctx, id) })
				}
			}
			for id, stop := range loops {
				if !enabled[id] {
					stop()
					delete(loops, id)
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// endpoint sends the deliveries of one endpoint until ctx ends.
func (s *Sender) endpoint(ctx context.Context, id pgtype.UUID) {
	for ctx.Err() == nil {
		n, err := s.wave(ctx, id)
		if err != nil && ctx.Err() == nil {
			s.Log.ErrorContext(ctx, "webhooks", "webhook", id.String(), "error", err)
		}
		if err == nil && n >= max(s.PerEndpoint, 1) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(s.Interval):
		}
	}
}

// settle reclaims stalled deliveries and fails expired ones, and returns
// the enabled endpoints.
func (s *Sender) settle(ctx context.Context) ([]pgtype.UUID, error) {
	q := store.New(s.Pool)
	if _, err := q.ReapWebhookDeliveries(ctx); err != nil {
		return nil, fmt.Errorf("webhooks: reap: %w", err)
	}
	if _, err := q.ExpireWebhookDeliveries(ctx, pgtype.Timestamptz{Time: s.Now(), Valid: true}); err != nil {
		return nil, fmt.Errorf("webhooks: expire: %w", err)
	}
	ids, err := q.ListDeliveringWebhooks(ctx)
	if err != nil {
		return nil, fmt.Errorf("webhooks: endpoints: %w", err)
	}
	return ids, nil
}

// wave claims up to PerEndpoint due deliveries of the endpoint id, sends
// them at once within Concurrency, and returns how many it claimed.
func (s *Sender) wave(ctx context.Context, id pgtype.UUID) (int, error) {
	due, err := store.New(s.Pool).ClaimWebhookDeliveries(ctx, store.ClaimWebhookDeliveriesParams{
		WebhookID: id, Now: pgtype.Timestamptz{Time: s.Now(), Valid: true}, LeaseSeconds: s.Lease.Seconds(),
		Max: int32(min(max(s.PerEndpoint, 1), 1<<16)), //nolint:gosec // G115: clamped
	})
	if err != nil {
		return 0, fmt.Errorf("webhooks: claim: %w", err)
	}
	var wg sync.WaitGroup
	for _, d := range due {
		s.slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-s.slots }()
			if _, err := s.Deliver(ctx, d, false); err != nil && ctx.Err() == nil {
				s.Log.ErrorContext(ctx, "webhook delivery", "delivery", d.ID.String(), "error", err)
			}
		})
	}
	wg.Wait()
	return len(due), nil
}

// Attempt is what one try of a delivery got.
type Attempt struct {
	Code       int
	Error      string
	Duration   time.Duration
	RetryAfter int
	Request    []Header
	Status     string
	Response   []Header
	Body       string
}

// Deliver tries d once and records the try. A scheduled try reschedules or
// fails d, and a delivery that runs out of tries disables its endpoint;
// a redelivery outside the schedule only delivers d when it succeeds.
func (s *Sender) Deliver(ctx context.Context, d store.WebhookDelivery, redelivered bool) (Attempt, error) {
	q := store.New(s.Pool)
	w, err := q.GetWebhookForDelivery(ctx, d.WebhookID)
	if err != nil {
		return Attempt{}, fmt.Errorf("webhooks: endpoint: %w", err)
	}
	secret, err := s.Secrets.Open(w.Secret, SecretLabel(w.ID.String()))
	if err != nil {
		return Attempt{}, fmt.Errorf("webhooks: open secret: %w", err)
	}
	started := s.Now()
	a, err := s.send(ctx, w, string(secret), d.ID.String(), d.Payload, started)
	if err != nil {
		return Attempt{}, err
	}
	return a, s.record(ctx, d, w, a, started, redelivered)
}

func (s *Sender) send(ctx context.Context, w store.Webhook, secret, id string, payload []byte, now time.Time) (Attempt, error) {
	f, ok := FormatOf(w.Format)
	if !ok {
		return Attempt{}, fmt.Errorf("webhooks: endpoint %s has the unknown format %q", w.ID.String(), w.Format)
	}
	e, err := ParseEvent(payload)
	if err != nil {
		return Attempt{}, err
	}
	var body []byte
	if signer, ok := f.(BodySigner); ok {
		body, err = signer.SignedBody(e, id, secret, now)
	} else {
		body, err = f.Body(e)
	}
	if err != nil {
		return Attempt{}, fmt.Errorf("webhooks: %s body: %w", f.Name(), err)
	}
	signed, err := f.Headers(id, secret, now, body)
	if err != nil {
		return Attempt{}, fmt.Errorf("webhooks: %s signature: %w", f.Name(), err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.Url, bytes.NewReader(body))
	if err != nil {
		return Attempt{}, fmt.Errorf("webhooks: request: %w", err)
	}
	a := Attempt{Request: append([]Header{{"content-type", "application/json"}, {"user-agent", "afluem-webhooks/1"}}, signed...)}
	for _, h := range a.Request {
		req.Header.Set(h.Name, h.Value)
	}
	start := time.Now()
	resp, err := s.client().Do(req) //nolint:gosec // G704: SafeClient refuses loopback and link-local addresses at dial time
	a.Duration = time.Since(start)
	if err != nil {
		a.Error = classify(err)
		return a, nil
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, bodyLimit))
	a.Code, a.Status, a.Body = resp.StatusCode, resp.Proto+" "+resp.Status, string(b)
	for name, values := range resp.Header {
		for _, v := range values {
			a.Response = append(a.Response, Header{strings.ToLower(name), v})
		}
	}
	if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && ra > 0 {
		a.RetryAfter = ra
	}
	return a, nil
}

func classify(err error) string {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return ErrorTimeout
	}
	var certErr *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var recordErr tls.RecordHeaderError
	if errors.As(err, &certErr) || errors.As(err, &unknown) || errors.As(err, &hostErr) || errors.As(err, &recordErr) {
		return ErrorTLS
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && strings.Contains(urlErr.Err.Error(), "tls:") {
		return ErrorTLS
	}
	return ErrorRefused
}

func (s *Sender) record(ctx context.Context, d store.WebhookDelivery, w store.Webhook, a Attempt, started time.Time, redelivered bool) error {
	stored := slices.Clone(a.Request)
	for i, h := range stored {
		if strings.EqualFold(h.Name, "authorization") {
			stored[i].Value = requestlog.Redacted
		}
	}
	reqHeaders, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	var respHeaders []byte
	if a.Status != "" {
		if respHeaders, err = json.Marshal(a.Response); err != nil {
			return err
		}
	}
	ms := int32(a.Duration / time.Millisecond) //nolint:gosec // G115: bounded by the request timeout
	return pgx.BeginFunc(context.WithoutCancel(ctx), s.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		cur, err := q.LockWebhookDelivery(ctx, d.ID)
		if err != nil {
			return fmt.Errorf("webhooks: lock delivery: %w", err)
		}
		scheduled, err := q.CountScheduledWebhookAttempts(ctx, d.ID)
		if err != nil {
			return fmt.Errorf("webhooks: count attempts: %w", err)
		}
		number := cur.Attempts + 1
		state, next, failing := outcome(cur, int(scheduled)+1, a, started, redelivered)
		if err := q.InsertWebhookAttempt(ctx, store.InsertWebhookAttemptParams{
			DeliveryID: d.ID, Number: number, StartedAt: pgtype.Timestamptz{Time: started, Valid: true}, DurationMs: ms,
			ResponseCode: optional(int32(a.Code)), Error: store.Text(a.Error), Redelivered: redelivered, RetryAfterSeconds: optional(int32(a.RetryAfter)), //nolint:gosec // G115: HTTP codes and seconds
			RequestHeaders: reqHeaders, ResponseStatus: store.Text(a.Status), ResponseHeaders: respHeaders, ResponseBody: store.Text(a.Body),
		}); err != nil {
			return fmt.Errorf("webhooks: record attempt: %w", err)
		}
		if err := q.FinishWebhookDelivery(ctx, store.FinishWebhookDeliveryParams{
			ID: d.ID, State: state, Attempts: number, NextAttemptAt: pgtype.Timestamptz{Time: next, Valid: true},
			ResponseCode: optional(int32(a.Code)), DurationMs: &ms, //nolint:gosec // G115: HTTP codes
		}); err != nil {
			return fmt.Errorf("webhooks: finish delivery: %w", err)
		}
		if failing {
			if err := q.DisableFailingWebhook(ctx, store.DisableFailingWebhookParams{ID: w.ID, At: pgtype.Timestamptz{Time: started, Valid: true}}); err != nil {
				return fmt.Errorf("webhooks: disable endpoint: %w", err)
			}
		}
		return nil
	})
}

// outcome is the state of d after attempt a, its scheduled try number:
// a 2xx delivers it; a failed redelivery leaves it where it was; a failed
// scheduled try waits for the next try of Schedule, or Retry-After when
// later, or fails it and its endpoint when no try is left in the window.
func outcome(d store.WebhookDelivery, number int, a Attempt, started time.Time, redelivered bool) (string, time.Time, bool) {
	switch {
	case a.Code >= 200 && a.Code <= 299:
		return "delivered", d.NextAttemptAt.Time, false
	case redelivered:
		return d.State, d.NextAttemptAt.Time, false
	}
	if number >= len(Schedule) {
		return "failed", d.NextAttemptAt.Time, true
	}
	next := d.CreatedAt.Time.Add(Schedule[number])
	if ra := started.Add(time.Duration(a.RetryAfter) * time.Second); ra.After(next) {
		next = ra
	}
	if next.After(d.ExpiresAt.Time) {
		return "failed", d.NextAttemptAt.Time, true
	}
	return "queued", next, false
}

func optional(n int32) *int32 {
	if n == 0 {
		return nil
	}
	return &n
}
