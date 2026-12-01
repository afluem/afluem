package send

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/provider/smtp"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

// Config holds the dispatcher's limits; internal/config documents each.
type Config struct {
	BatchSize    int
	PollInterval time.Duration
	Concurrency  int
	// Rate is the messages per second through one connection that sets no
	// rate of its own, shared by every worker.
	Rate float64
	// DomainRate is the messages per second from one process to one
	// recipient domain through one connection.
	DomainRate     float64
	RetryBase      time.Duration
	RetryMax       time.Duration
	GiveUpAfter    time.Duration
	SendingTimeout time.Duration

	PauseWindow        time.Duration
	PauseMinSent       int
	PauseBounceRate    float64
	PauseComplaintRate float64
}

// SESRateShare is the share of a provider's max send rate a connection
// without a rate of its own uses.
const SESRateShare = 0.8

// MaintenanceInterval is how often Run returns stuck rows and checks the
// bounce and complaint rates.
const MaintenanceInterval = time.Minute

// Dispatcher sends the outbox. Any number of dispatchers, in one process
// or many, may run at once: each claims rows with FOR UPDATE SKIP LOCKED,
// and the rate of a connection is a token bucket stored on its row.
type Dispatcher struct {
	pool         *pgxpool.Pool
	cfg          Config
	newTransport func(context.Context, store.ProviderConnection) (delivery.Transport, error)
	builder      *Builder
	metrics      *Metrics
	log          *slog.Logger

	// Now and Jitter are time.Now and a uniform [0, 1) source; tests
	// replace them.
	Now    func() time.Time
	Jitter func() float64

	mu         sync.Mutex
	transports map[string]cachedTransport
	domains    map[string]*bucket
}

type cachedTransport struct {
	fingerprint string
	transport   delivery.Transport
}

// NewDispatcher returns a Dispatcher over pool that builds messages with
// builder and sends each through the transport newTransport returns for
// its connection.
func NewDispatcher(pool *pgxpool.Pool, cfg Config, newTransport func(context.Context, store.ProviderConnection) (delivery.Transport, error), builder *Builder, metrics *Metrics, log *slog.Logger) *Dispatcher {
	return &Dispatcher{
		pool:         pool,
		cfg:          cfg,
		newTransport: newTransport,
		builder:      builder,
		metrics:      metrics,
		log:          log,
		Now:          time.Now,
		Jitter:       rand.Float64, //nolint:gosec // G404: jitter needs no cryptographic randomness
		transports:   map[string]cachedTransport{},
		domains:      map[string]*bucket{},
	}
}

// Run dispatches every PollInterval until ctx is done; every
// MaintenanceInterval it first reaps stuck rows and checks the rates of
// each connection. It closes the transports and returns nil when ctx is
// done.
func (d *Dispatcher) Run(ctx context.Context) error {
	defer d.closeTransports(nil)
	ticker := time.NewTicker(d.cfg.PollInterval)
	defer ticker.Stop()
	var maintained time.Time
	for {
		if d.Now().Sub(maintained) >= MaintenanceInterval {
			if _, err := d.Reap(ctx); err != nil && ctx.Err() == nil {
				d.log.WarnContext(ctx, "reap stuck outbox messages failed", "error", err)
			}
			if err := d.CheckPauses(ctx); err != nil && ctx.Err() == nil {
				d.log.WarnContext(ctx, "check connection rates failed", "error", err)
			}
			maintained = d.Now()
		}
		if err := d.Tick(ctx); err != nil && ctx.Err() == nil {
			d.log.WarnContext(ctx, "dispatch failed; it runs again at the next tick", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Tick dispatches each active connection in send mode until it has no
// due row or no token left.
func (d *Dispatcher) Tick(ctx context.Context) error {
	conns, err := store.New(d.pool).ListSendConnections(ctx)
	if err != nil {
		return fmt.Errorf("send: list connections: %w", err)
	}
	active := map[string]bool{}
	var wg sync.WaitGroup
	for _, c := range conns {
		active[c.ID.String()] = true
		if c.SendPausedAt.Valid {
			continue
		}
		wg.Go(func() {
			for ctx.Err() == nil {
				n, err := d.Dispatch(ctx, c)
				if err != nil {
					if ctx.Err() == nil {
						d.log.WarnContext(ctx, "dispatch failed", "connection_id", c.ID.String(), "provider", c.Provider, "error", err)
					}
					return
				}
				if n < d.cfg.BatchSize {
					return
				}
			}
		})
	}
	wg.Wait()
	d.closeTransports(active)
	return nil
}

// Dispatch claims up to BatchSize due rows of conn, as many as its token
// bucket allows, sends them, and returns how many it claimed.
func (d *Dispatcher) Dispatch(ctx context.Context, conn store.ProviderConnection) (int, error) {
	t, err := d.transport(ctx, conn)
	if err != nil {
		return 0, err
	}
	rows, err := d.claim(ctx, conn.ID)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	sends := map[pgtype.UUID]store.Send{}
	q := store.New(d.pool)
	for _, r := range rows {
		if _, ok := sends[r.SendID]; ok {
			continue
		}
		s, err := q.GetSend(ctx, r.SendID)
		if err != nil {
			return len(rows), fmt.Errorf("send: read send: %w", err)
		}
		sends[r.SendID] = s
	}
	g := new(errgroup.Group)
	g.SetLimit(max(1, d.cfg.Concurrency))
	for _, r := range rows {
		g.Go(func() error {
			d.deliver(ctx, conn, t, sends[r.SendID], r)
			return nil
		})
	}
	_ = g.Wait()
	return len(rows), nil
}

func (d *Dispatcher) claim(ctx context.Context, id pgtype.UUID) ([]store.Outbox, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("send: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	c, err := q.LockSendConnection(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("send: lock connection: %w", err)
	}
	if c.Mode != "send" || c.DisconnectedAt.Valid || c.SendPausedAt.Valid {
		return nil, nil
	}
	now := d.Now()
	rate := Rate(c, d.cfg.Rate)
	burst := max(1, rate)
	tokens := burst
	if c.SendTokens != nil && c.SendTokensAt.Valid {
		tokens = min(burst, *c.SendTokens+max(0, now.Sub(c.SendTokensAt.Time).Seconds())*rate)
	}
	n := min(d.cfg.BatchSize, int(math.Floor(tokens)))
	if n <= 0 {
		return nil, nil
	}
	rows, err := q.ClaimOutbox(ctx, store.ClaimOutboxParams{Now: ts(now), ConnectionID: id, Max: int32(n)}) //nolint:gosec // G115: n is at most BatchSize
	if err != nil {
		return nil, fmt.Errorf("send: claim: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if err := q.SetSendTokens(ctx, store.SetSendTokensParams{ID: id, SendTokens: new(tokens - float64(len(rows))), SendTokensAt: ts(now)}); err != nil {
		return nil, fmt.Errorf("send: spend tokens: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("send: commit claim: %w", err)
	}
	return rows, nil
}

// Rate returns the messages per second through c: its own rate, capped
// at the provider's max send rate when known, or def, capped at
// SESRateShare of that max send rate.
func Rate(c store.ProviderConnection, def float64) float64 {
	own := c.SendRate != nil && *c.SendRate > 0
	r := def
	if own {
		r = *c.SendRate
	}
	if c.MaxSendRate != nil && *c.MaxSendRate > 0 {
		limit := *c.MaxSendRate
		if !own {
			limit *= SESRateShare
		}
		r = min(r, limit)
	}
	return r
}

func (d *Dispatcher) deliver(ctx context.Context, conn store.ProviderConnection, t delivery.Transport, s store.Send, r store.Outbox) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	q := store.New(d.pool)
	log := d.log.With("outbox_id", r.ID.String(), "connection_id", conn.ID.String(), "provider", conn.Provider)

	_, domain, _ := strings.Cut(r.Recipient, "@")
	if ok, wait := d.takeDomain(conn.ID.String() + "/" + domain); !ok {
		if err := q.ReleaseOutbox(wctx, store.ReleaseOutboxParams{ID: r.ID, NextAttemptAt: ts(d.Now().Add(wait))}); err != nil {
			log.WarnContext(ctx, "release outbox message failed; the reaper retries it", "error", err)
		}
		return
	}

	it, err := item(conn, s, r)
	var msg delivery.Message
	if err == nil {
		msg, err = d.builder.Build(it)
	}
	if err != nil {
		d.fail(wctx, log, conn, r, delivery.Reply{}, "build: "+err.Error())
		return
	}

	reply, err := t.Send(ctx, msg)
	if err == nil {
		d.accept(wctx, log, conn, r, it, msg, reply)
		return
	}
	var se *delivery.SendError
	temporary := true
	if errors.As(err, &se) {
		reply, temporary = se.Reply, se.Temporary
	}
	now := d.Now()
	switch {
	case !temporary:
		d.fail(wctx, log, conn, r, reply, err.Error())
	case now.Sub(r.CreatedAt.Time) >= d.cfg.GiveUpAfter:
		d.fail(wctx, log, conn, r, reply, fmt.Sprintf("gave up after %s: %v", d.cfg.GiveUpAfter, err))
	default:
		code, enhanced, text := replyColumns(reply)
		n, uerr := q.MarkRetry(wctx, store.MarkRetryParams{
			ID: r.ID, LastReplyCode: code, LastReplyEnhanced: enhanced, LastReplyText: text,
			LastError: new(err.Error()), NextAttemptAt: ts(now.Add(d.Backoff(int(r.Attempts)))),
		})
		if uerr != nil || n == 0 {
			log.WarnContext(ctx, "record retry failed; the reaper retries the message", "error", uerr)
			return
		}
		d.metrics.Retried.WithLabelValues(conn.Provider).Inc()
	}
}

func (d *Dispatcher) accept(ctx context.Context, log *slog.Logger, conn store.ProviderConnection, r store.Outbox, it Item, msg delivery.Message, reply delivery.Reply) {
	id := reply.ProviderMessageID
	if id == "" {
		id = r.ID.String()
		if a, err := mail.ParseAddress(it.From); err == nil {
			_, domain, _ := strings.Cut(a.Address, "@")
			id += "@" + domain
		}
	}
	now := d.Now()
	code, enhanced, text := replyColumns(reply)
	sent := sentMail(msg)
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.MarkAccepted(ctx, store.MarkAcceptedParams{
			ID: r.ID, ProviderMessageID: &id, LastReplyCode: code, LastReplyEnhanced: enhanced, LastReplyText: text, At: ts(now),
		}); err != nil {
			return err
		}
		if err := q.UpsertSentMessage(ctx, store.UpsertSentMessageParams{
			ConnectionID: conn.ID, ProviderMessageID: id, Recipient: r.Recipient, At: ts(now), OutboxID: r.ID,
			FromAddress: optional(sent.From), Subject: optional(sent.Subject), HeaderMessageID: optional(sent.HeaderMessageID), Headers: sent.headers, Identity: optional(sent.domain),
			Mailbox: new(delivery.MailboxOf(r.Recipient).ID), SendingDomain: new(delivery.SendingDomain(sent.domain, sent.From)),
			ReplyCode: code, ReplyEnhanced: enhanced,
		}); err != nil {
			return err
		}
		if conn.Provider != smtp.Name {
			return nil
		}
		return rollups.Add(ctx, q, rollups.KeyOf(now, r.Recipient, sent.domain, sent.From), rollups.Counts{Sent: 1})
	})
	if err != nil {
		log.ErrorContext(ctx, "record accepted message failed; the reaper may send it again", "provider_message_id", id, "error", err)
		return
	}
	d.metrics.Accepted.WithLabelValues(conn.Provider).Inc()
}

func (d *Dispatcher) fail(ctx context.Context, log *slog.Logger, conn store.ProviderConnection, r store.Outbox, reply delivery.Reply, reason string) {
	code, enhanced, text := replyColumns(reply)
	if _, err := store.New(d.pool).MarkFailed(ctx, store.MarkFailedParams{
		ID: r.ID, LastReplyCode: code, LastReplyEnhanced: enhanced, LastReplyText: text, LastError: &reason, At: ts(d.Now()),
	}); err != nil {
		log.WarnContext(ctx, "record failed message failed; the reaper retries it", "error", err)
		return
	}
	d.metrics.Failed.WithLabelValues(conn.Provider).Inc()
}

// Backoff returns the wait before the next try of a message tried
// attempts times: RetryBase doubled per earlier attempt, capped at
// RetryMax, of which a random half is taken off (equal jitter).
func (d *Dispatcher) Backoff(attempts int) time.Duration {
	wait := d.cfg.RetryMax
	if attempts < 1 {
		attempts = 1
	}
	if attempts <= 32 {
		if w := d.cfg.RetryBase << (attempts - 1); w > 0 && w < wait {
			wait = w
		}
	}
	half := wait / 2
	return half + time.Duration(d.Jitter()*float64(wait-half))
}

// Reap returns rows left in sending for longer than SendingTimeout, as
// by a worker that crashed, to retry, and returns how many it returned.
func (d *Dispatcher) Reap(ctx context.Context) (int64, error) {
	now := d.Now()
	n, err := store.New(d.pool).ReapSending(ctx, store.ReapSendingParams{Now: ts(now), Before: ts(now.Add(-d.cfg.SendingTimeout))})
	if err != nil {
		return 0, fmt.Errorf("send: reap: %w", err)
	}
	if n > 0 {
		d.log.WarnContext(ctx, "outbox messages stuck in sending returned to retry", "count", n, "after", d.cfg.SendingTimeout)
	}
	return n, nil
}

// CheckPauses pauses each connection in send mode whose bounce or
// complaint rate over PauseWindow is above its limit, once it has sent
// PauseMinSent messages in that window, and logs why. A paused connection
// sends nothing until a person resumes it.
func (d *Dispatcher) CheckPauses(ctx context.Context) error {
	q := store.New(d.pool)
	conns, err := q.ListSendConnections(ctx)
	if err != nil {
		return fmt.Errorf("send: list connections: %w", err)
	}
	now := d.Now()
	for _, c := range conns {
		if c.SendPausedAt.Valid {
			continue
		}
		rates, err := q.ConnectionRates(ctx, store.ConnectionRatesParams{ConnectionID: c.ID, Since: ts(now.Add(-d.cfg.PauseWindow))})
		if err != nil {
			return fmt.Errorf("send: rates: %w", err)
		}
		reason := PauseReason(rates.Sent, rates.Bounced, rates.Complained, d.cfg)
		if reason == "" {
			continue
		}
		n, err := q.PauseSendConnection(ctx, store.PauseSendConnectionParams{ID: c.ID, At: ts(now), Reason: &reason})
		if err != nil {
			return fmt.Errorf("send: pause: %w", err)
		}
		if n > 0 {
			d.metrics.Paused.WithLabelValues(c.Provider).Inc()
			d.log.WarnContext(ctx, "connection paused", "connection_id", c.ID.String(), "provider", c.Provider, "reason", reason,
				"sent", rates.Sent, "bounced", rates.Bounced, "complained", rates.Complained, "window", d.cfg.PauseWindow)
		}
	}
	return nil
}

// PauseReason returns why a connection with these counts over the window
// is paused, or "" when it is not.
func PauseReason(sent, bounced, complained int64, cfg Config) string {
	if sent <= 0 || sent < int64(cfg.PauseMinSent) {
		return ""
	}
	window := cfg.PauseWindow.String()
	if r := float64(bounced) / float64(sent); r > cfg.PauseBounceRate {
		return fmt.Sprintf("bounce rate %s over the limit %s in %s (%d of %d)", percent(r), percent(cfg.PauseBounceRate), window, bounced, sent)
	}
	if r := float64(complained) / float64(sent); r > cfg.PauseComplaintRate {
		return fmt.Sprintf("complaint rate %s over the limit %s in %s (%d of %d)", percent(r), percent(cfg.PauseComplaintRate), window, complained, sent)
	}
	return ""
}

func percent(f float64) string {
	return strconv.FormatFloat(f*100, 'f', -1, 64) + "%"
}

type bucket struct {
	tokens float64
	at     time.Time
}

// takeDomain takes one token from the bucket of key, or reports how long
// until one is available.
func (d *Dispatcher) takeDomain(key string) (bool, time.Duration) {
	rate := d.cfg.DomainRate
	if rate <= 0 {
		return true, 0
	}
	burst := max(1, rate)
	now := d.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.domains[key]
	if !ok {
		b = &bucket{tokens: burst, at: now}
		d.domains[key] = b
	}
	b.tokens = min(burst, b.tokens+max(0, now.Sub(b.at).Seconds())*rate)
	b.at = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / rate * float64(time.Second))
}

func (d *Dispatcher) transport(ctx context.Context, c store.ProviderConnection) (delivery.Transport, error) {
	fp := fingerprint(c)
	id := c.ID.String()
	d.mu.Lock()
	cached, ok := d.transports[id]
	d.mu.Unlock()
	if ok && cached.fingerprint == fp {
		return cached.transport, nil
	}
	t, err := d.newTransport(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("send: transport of connection %s: %w", id, err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if ok {
		closeTransport(cached.transport)
	}
	d.transports[id] = cachedTransport{fingerprint: fp, transport: t}
	return t, nil
}

// closeTransports closes the transports of connections not in keep; nil
// closes all.
func (d *Dispatcher) closeTransports(keep map[string]bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, c := range d.transports {
		if !keep[id] {
			closeTransport(c.transport)
			delete(d.transports, id)
		}
	}
}

func closeTransport(t delivery.Transport) {
	if c, ok := t.(io.Closer); ok {
		_ = c.Close()
	}
}

func fingerprint(c store.ProviderConnection) string {
	b, _ := json.Marshal([]any{c.Provider, c.Region, c.RoleArn, c.ExternalID, c.SmtpHost, c.SmtpPort, c.SmtpUsername, c.SmtpPasswordFile, c.SesConfigurationSet})
	return string(b)
}

func item(c store.ProviderConnection, s store.Send, r store.Outbox) (Item, error) {
	it := Item{
		OutboxID:     r.ID.String(),
		SendID:       s.ID.String(),
		ConnectionID: c.ID.String(),
		Recipient:    r.Recipient,
		Subject:      s.Subject,
		HTML:         s.Html,
		Text:         s.Text,
		From:         s.FromAddress,
	}
	if r.UnsubscribeUrl != nil {
		it.UnsubscribeURL = *r.UnsubscribeUrl
	}
	if s.ReplyTo != nil {
		it.ReplyTo = *s.ReplyTo
	}
	if s.Topic != nil {
		it.Topic = *s.Topic
	}
	if c.BounceDomain != nil {
		it.BounceDomain = *c.BounceDomain
	}
	if err := json.Unmarshal(r.Merge, &it.Fields); err != nil {
		return Item{}, fmt.Errorf("merge values: %w", err)
	}
	if err := json.Unmarshal(r.Headers, &it.Headers); err != nil {
		return Item{}, fmt.Errorf("headers: %w", err)
	}
	return it, nil
}

func replyColumns(r delivery.Reply) (*int32, *string, *string) {
	var code *int32
	if r.Code >= 200 && r.Code <= 599 {
		code = new(int32(r.Code)) //nolint:gosec // G115: bounded above
	}
	return code, optional(r.Enhanced), optional(r.Text)
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
