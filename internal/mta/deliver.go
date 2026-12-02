package mta

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/textproto"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/afluem/bounce"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/provider/smtp"
	"github.com/afluem/afluem/internal/store"
)

// Resolver finds where a domain takes mail.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// Deliverer delivers the queue to each recipient domain's MX.
type Deliverer struct {
	Pool     *pgxpool.Pool
	Resolver Resolver
	// Hostname is the EHLO name of an address that has none of its own.
	Hostname string
	// Port is the port of every MX: 25, other than in tests.
	Port int
	Log  *slog.Logger
	// Interval is how often Run looks for due rows; Batch how many rows one
	// pass claims and delivers at once.
	Interval time.Duration
	Batch    int
	// RetryBase and RetryMax bound the wait after a temporary failure:
	// RetryBase doubled per attempt, capped at RetryMax, with jitter.
	RetryBase, RetryMax time.Duration
	// GiveUpAfter is the age at which a message still not delivered
	// bounces as expired.
	GiveUpAfter time.Duration
	// PerDomain is how many sessions one pass opens at once to one
	// recipient domain of the Other mailbox provider; zero means 5.
	PerDomain int
	// Rate is the most messages a second the instance delivers, over every
	// worker, with a burst of one second; zero sets no limit.
	Rate int
	// PerProvider is how many sessions one pass opens at once to one known
	// mailbox provider, over all its domains; zero means 10.
	PerProvider int
	// Jitter is uniform in [0, 1); nil uses math/rand.
	Jitter func() float64
	// Lease is how long a claimed row may stay in sending before another
	// pass takes it back, such as after a crash.
	Lease time.Duration
	// Warmup limits what an address in its warm-up sends each UTC day.
	Warmup ips.Warmup
	// Policies finds the MTA-STS policy of a recipient domain; nil
	// delivers as if no domain had one.
	Policies interface {
		Lookup(ctx context.Context, domain string) (*mtasts.Policy, error)
	}
	// RootCAs verifies an MX certificate under an enforced MTA-STS policy;
	// nil uses the system's roots.
	RootCAs *x509.CertPool
	// TLSReports counts each session's TLS result for TLS reporting.
	TLSReports bool
	Now        func() time.Time
}

// Run delivers until ctx is done.
func (d *Deliverer) Run(ctx context.Context) error {
	t := time.NewTicker(d.Interval)
	defer t.Stop()
	for {
		for {
			n, err := d.Once(ctx)
			if err != nil {
				d.Log.WarnContext(ctx, "delivery pass failed", "error", err)
			}
			if err != nil || n < d.Batch {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Once takes back rows whose lease ran out, claims up to Batch due rows
// and delivers them concurrently. It returns how many it claimed.
func (d *Deliverer) Once(ctx context.Context) (int, error) {
	now := d.Now()
	q := store.New(d.Pool)
	if _, err := q.ReapMTAQueue(ctx, pgtype.Timestamptz{Time: now, Valid: true}); err != nil {
		return 0, fmt.Errorf("mta: reap: %w", err)
	}
	want := int32(d.Batch) //nolint:gosec // G115: Batch is a small configured size
	if d.Rate > 0 {
		granted, err := q.TakeSendTokens(ctx, store.TakeSendTokensParams{Burst: float64(d.Rate), Rate: float64(d.Rate), Now: pgtype.Timestamptz{Time: now, Valid: true}, Want: want})
		if err != nil {
			return 0, fmt.Errorf("mta: take send tokens: %w", err)
		}
		if want = granted; want == 0 {
			return 0, nil
		}
	}
	rows, err := q.ClaimMTAQueue(ctx, store.ClaimMTAQueueParams{
		Now: pgtype.Timestamptz{Time: now, Valid: true}, LeaseUntil: pgtype.Timestamptz{Time: now.Add(d.Lease), Valid: true}, Max: want,
	})
	if d.Rate > 0 && int(want) > len(rows) {
		if rerr := q.ReturnSendTokens(ctx, store.ReturnSendTokensParams{N: float64(int(want) - len(rows)), Burst: float64(d.Rate)}); rerr != nil {
			d.Log.WarnContext(ctx, "send tokens not returned", "error", rerr)
		}
	}
	if err != nil {
		return 0, fmt.Errorf("mta: claim: %w", err)
	}
	slots := map[string]chan struct{}{}
	for _, row := range rows {
		key := Provider(row.Mailbox, row.RecipientDomain)
		if slots[key] == nil {
			slots[key] = make(chan struct{}, d.Connections(row.Mailbox))
		}
	}
	var wg sync.WaitGroup
	for _, row := range rows {
		slot := slots[Provider(row.Mailbox, row.RecipientDomain)]
		wg.Go(func() {
			slot <- struct{}{}
			defer func() { <-slot }()
			if err := d.deliver(ctx, row, false); err != nil {
				d.Log.ErrorContext(ctx, "delivery not recorded", "queue_id", row.ID.String(), "error", err)
			}
		})
	}
	wg.Wait()
	return len(rows), nil
}

// DeliverNow claims the queued row id and delivers it at once, whatever
// its next try and whether its mailbox provider is paused, as a test send
// asks. It reports false when the row is not queued, such as while a pass
// holds it.
func (d *Deliverer) DeliverNow(ctx context.Context, id string) (bool, error) {
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		return false, fmt.Errorf("mta: queue id: %w", err)
	}
	now := d.Now()
	row, err := store.New(d.Pool).ClaimMTAQueueRow(ctx, store.ClaimMTAQueueRowParams{ID: key, LeaseUntil: pgtype.Timestamptz{Time: now.Add(d.Lease), Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("mta: claim: %w", err)
	}
	return true, d.deliver(ctx, row, true)
}

// Connections is how many sessions one pass opens at once to one
// provider of the given mailbox.
func (d *Deliverer) Connections(mailbox string) int {
	if mailbox == delivery.OtherMailbox.ID {
		return cmp.Or(max(d.PerDomain, 0), 5)
	}
	return cmp.Or(max(d.PerProvider, 0), 10)
}

// Provider is what sending limits and backoffs apply to: the known
// mailbox provider, or the recipient domain for the Other provider.
func Provider(mailbox, domain string) string {
	if mailbox == delivery.OtherMailbox.ID {
		return domain
	}
	return mailbox
}

// A provider that answers rate_limited is sent BackoffRate messages a
// minute, halved on each further such reply a minute or more after the
// last change, down to one, until BackoffHold after its last such reply.
const (
	BackoffRate = 60
	BackoffHold = 30 * time.Minute
)

// outcome is what one attempt ended in.
type outcome struct {
	typ            delivery.Type
	reply          delivery.Reply
	classification delivery.Classification
	// note is why the row waits without an event, such as a pool with no
	// address ready; until, when set, is when it tries again. wait means
	// the try does not count, as while its provider backs off.
	note  string
	until time.Time
	wait  bool
	// ip is the address the attempt left from, when it reached the
	// point of picking one.
	ip pgtype.UUID
}

// deliver makes one attempt and records it; the record is written even
// when ctx ends during the attempt.
func (d *Deliverer) deliver(ctx context.Context, row store.MtaQueue, force bool) error {
	var logs []*sessionLog
	out := d.attempt(ctx, row, force, &logs)
	now := d.Now()
	if (out.note != "" || out.typ == delivery.TypeDeferred) && d.GiveUpAfter > 0 && now.Sub(row.CreatedAt.Time) >= d.GiveUpAfter {
		out = expired(out, d.GiveUpAfter)
	}
	next := pgtype.Timestamptz{Time: now.Add(d.backoff(int(row.Attempts))), Valid: true}
	if !out.until.IsZero() {
		next.Time = out.until
	}
	if out.typ == delivery.TypeDeferred && len(logs) > 0 {
		logs[len(logs)-1].next = next
	}
	ctx = context.WithoutCancel(ctx)
	return pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if out.note != "" && out.wait {
			return q.WaitMTAQueue(ctx, store.WaitMTAQueueParams{ID: row.ID, NextAttemptAt: next, LastError: &out.note})
		}
		if out.note != "" {
			return q.RescheduleMTAQueue(ctx, store.RescheduleMTAQueueParams{ID: row.ID, NextAttemptAt: next, LastError: &out.note})
		}
		conn, err := localConnection(ctx, q)
		if err != nil {
			return err
		}
		id := row.ID.String()
		stored, err := ingest.StoreIn(ctx, tx, delivery.Event{
			Key: string(out.typ) + ":" + id + ":" + strconv.Itoa(int(row.Attempts)), Source: Source, ConnectionID: conn.String(), At: now,
			ProviderMessageID: id, MessageID: id, Recipient: row.Recipient, Type: out.typ,
			Reply: out.reply, Classification: out.classification, Identity: row.SendingDomain,
			Mail: delivery.Mail{From: row.MailFrom},
		})
		if err != nil {
			return err
		}
		if stored && out.ip.Valid {
			add := store.AddIPOutcomeParams{IpID: out.ip, Hour: pgtype.Timestamptz{Time: now.UTC().Truncate(time.Hour), Valid: true}, Mailbox: row.Mailbox}
			switch out.typ {
			case delivery.TypeDelivered:
				add.Delivered = 1
			case delivery.TypeDeferred:
				add.Deferred = 1
			default:
				add.Returned = 1
			}
			if err := q.AddIPOutcome(ctx, add); err != nil {
				return fmt.Errorf("mta: count the address's outcome: %w", err)
			}
		}
		if stored && len(logs) > 0 {
			m, err := q.GetMessageForUpdate(ctx, store.GetMessageForUpdateParams{ConnectionID: conn, ProviderMessageID: id, Recipient: row.Recipient})
			if err != nil {
				return fmt.Errorf("mta: find the message: %w", err)
			}
			for _, l := range logs {
				if err := q.InsertMTASession(ctx, l.params(m.ID)); err != nil {
					return fmt.Errorf("mta: record session: %w", err)
				}
			}
		}
		if out.typ == delivery.TypeDeferred && out.classification.Category == bounce.CategoryRateLimited {
			if err := d.throttled(ctx, q, row, out.reply, now); err != nil {
				return err
			}
		}
		if out.typ == delivery.TypeDeferred {
			msg := describe(out.reply)
			return q.RescheduleMTAQueue(ctx, store.RescheduleMTAQueueParams{ID: row.ID, NextAttemptAt: next, LastError: &msg})
		}
		return q.DeleteMTAQueue(ctx, row.ID)
	})
}

// throttled starts or tightens the backoff of the row's provider.
func (d *Deliverer) throttled(ctx context.Context, q *store.Queries, row store.MtaQueue, r delivery.Reply, now time.Time) error {
	b, err := q.RecordThrottle(ctx, store.RecordThrottleParams{
		Provider: Provider(row.Mailbox, row.RecipientDomain), Mailbox: row.Mailbox, StartRate: BackoffRate,
		Now: pgtype.Timestamptz{Time: now, Valid: true}, Until: pgtype.Timestamptz{Time: now.Add(BackoffHold), Valid: true},
		ReplyCode: int32(r.Code), ReplyEnhanced: r.Enhanced, ReplyText: r.Text, RemoteMta: r.RemoteMTA, //nolint:gosec // G115: a three-digit reply code
	})
	if err != nil {
		return fmt.Errorf("mta: record the provider's backoff: %w", err)
	}
	d.Log.WarnContext(ctx, "provider asked to slow down", "provider", b.Provider, "messages_per_minute", b.MessagesPerMinute, "reply", describe(r))
	return nil
}

// slot takes the next send slot of the row's provider while it backs
// off; otherwise it reports when the row may try again.
func (d *Deliverer) slot(ctx context.Context, row store.MtaQueue) (outcome, bool) {
	q := store.New(d.Pool)
	provider := Provider(row.Mailbox, row.RecipientDomain)
	now := pgtype.Timestamptz{Time: d.Now(), Valid: true}
	n, err := q.TakeBackoffSlot(ctx, store.TakeBackoffSlotParams{Provider: provider, Now: now})
	if err != nil {
		return outcome{note: "read the provider's backoff: " + err.Error()}, false
	}
	if n == 1 {
		return outcome{}, true
	}
	b, err := q.GetActiveBackoff(ctx, store.GetActiveBackoffParams{Provider: provider, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return outcome{}, true
	}
	if err != nil {
		return outcome{note: "read the provider's backoff: " + err.Error()}, false
	}
	return outcome{
		note:  fmt.Sprintf("%s asked to slow down: sending %d messages a minute until %s", provider, b.MessagesPerMinute, b.Until.Time.UTC().Format(time.RFC3339)),
		until: b.NextSendAt.Time.Add(time.Duration(d.jitter() * float64(time.Minute))), wait: true,
	}, false
}

func (d *Deliverer) jitter() float64 {
	if d.Jitter != nil {
		return d.Jitter()
	}
	return rand.Float64() //nolint:gosec // G404: jitter needs no secrecy
}

func (d *Deliverer) backoff(attempts int) time.Duration {
	return delivery.Backoff(attempts, d.RetryBase, d.RetryMax, d.jitter())
}

// expired turns the last temporary outcome into a bounce: the message is
// older than GiveUpAfter. The last reply stays, so the reason the
// receiving server kept giving is what the message shows.
func expired(last outcome, after time.Duration) outcome {
	r := last.reply
	if last.note != "" {
		r = delivery.Reply{Text: last.note}
	}
	if r.Code == 0 {
		r.Text = "gave up after " + after.String() + ": " + r.Text
	}
	return outcome{typ: delivery.TypeBounced, reply: r, classification: delivery.Classification{
		Failure: bounce.FailurePermanent, Category: bounce.CategoryExpired, Code: "4.4.7", RulesVersion: bounce.RulesVersion,
	}}
}

func describe(r delivery.Reply) string {
	if r.Code == 0 {
		return r.Text
	}
	return strings.TrimSpace(strconv.Itoa(r.Code) + " " + r.Enhanced + " " + r.Text)
}

// attempt picks an address of the row's pool, finds the recipient
// domain's mail hosts and tries them in order of preference until one
// answers the transaction. Each session it opens is added to logs. Unless
// force, it first takes a send slot of a provider that backs off.
func (d *Deliverer) attempt(ctx context.Context, row store.MtaQueue, force bool, logs *[]*sessionLog) (out outcome) {
	if !force {
		if o, ok := d.slot(ctx, row); !ok {
			return o
		}
	}
	ready, err := store.New(d.Pool).ListSendingIPs(ctx, row.PoolID)
	if err != nil {
		return outcome{note: "read the pool's addresses: " + err.Error()}
	}
	if len(ready) == 0 {
		return outcome{note: "the pool has no address ready to send: an address sends once its reverse DNS is confirmed and it is not paused"}
	}
	ip, ok, err := d.reserve(ctx, ready)
	if err != nil {
		return outcome{note: "count the address's mail: " + err.Error()}
	}
	if !ok {
		return outcome{
			note:  "every address of the pool sent its warm-up limit for today",
			until: ips.DayStart(d.Now()).Add(24 * time.Hour),
		}
	}
	defer func() { out.ip = ip.ID }()
	helo := d.Hostname
	if ip.Hostname != nil {
		helo = *ip.Hostname
	}
	r := route{helo: helo, local: &net.TCPAddr{IP: net.ParseIP(*ip.PrivateAddress)}, public: deref(ip.PublicAddress)}

	hosts, fail := d.mailHosts(ctx, row.RecipientDomain)
	if fail != nil {
		return *fail
	}
	mode := smtp.TLSOpportunistic
	if d.Policies != nil {
		policy, err := d.Policies.Lookup(ctx, row.RecipientDomain)
		if err != nil {
			return outcome{note: "read the MTA-STS policy of " + row.RecipientDomain + ": " + err.Error()}
		}
		if policy != nil && policy.Mode != mtasts.ModeNone {
			r.sts = policy
		}
		if policy.Enforced() {
			hosts = slices.DeleteFunc(hosts, func(h string) bool { return !policy.Matches(h) })
			if len(hosts) == 0 {
				return outcome{typ: delivery.TypeDeferred, reply: delivery.Reply{
					Text: "no mail host of " + row.RecipientDomain + " matches its MTA-STS policy (mx: " + strings.Join(policy.MX, ", ") + ")",
				}}
			}
			mode = smtp.TLSRequired
			r.policy = "MTA-STS policy " + policy.ID + " of " + row.RecipientDomain + " enforced: TLS with a certificate valid for the host"
		}
	}
	last := outcome{typ: delivery.TypeDeferred, reply: delivery.Reply{Text: "no mail host of " + row.RecipientDomain + " has an IPv4 address"}}
	for _, host := range hosts {
		addrs, err := d.Resolver.LookupIPAddr(ctx, host)
		if err != nil {
			last.reply = delivery.Reply{Text: "resolve " + host + ": " + err.Error()}
			continue
		}
		for _, a := range addrs {
			if a.IP.To4() == nil {
				continue
			}
			r.host, r.addr = host, a.IP.String()
			o, final := d.session(ctx, row, r, mode, logs)
			if final {
				return o
			}
			last = o
		}
	}
	return last
}

// reserve picks an address of the pool at random among those under their
// warm-up limit for today and counts the attempt against it. An address
// past its warm-up is counted without a limit.
func (d *Deliverer) reserve(ctx context.Context, ready []store.Ip) (store.Ip, bool, error) {
	now := d.Now()
	hour := pgtype.Timestamptz{Time: now.UTC().Truncate(time.Hour), Valid: true}
	for _, i := range rand.Perm(len(ready)) { //nolint:gosec // G404: spreading mail over addresses needs no secrecy
		ip := ready[i]
		limit, warming := 0, false
		if ip.State == "warming" && ip.WarmupStartedAt.Valid {
			limit, warming = d.Warmup.Limit(d.Warmup.Day(ip.WarmupStartedAt.Time, now))
		}
		if !warming {
			if err := store.New(d.Pool).AddIPSend(ctx, store.AddIPSendParams{IpID: ip.ID, Hour: hour}); err != nil {
				return store.Ip{}, false, err
			}
			return ip, true, nil
		}
		took := false
		err := pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
			q := store.New(tx)
			if _, err := q.LockIP(ctx, ip.ID); err != nil {
				return err
			}
			sent, err := q.IPSentSince(ctx, store.IPSentSinceParams{IpID: ip.ID, Since: pgtype.Timestamptz{Time: ips.DayStart(now), Valid: true}})
			if err != nil || sent >= int64(limit) {
				return err
			}
			took = true
			return q.AddIPSend(ctx, store.AddIPSendParams{IpID: ip.ID, Hour: hour})
		})
		if err != nil {
			return store.Ip{}, false, err
		}
		if took {
			return ip, true, nil
		}
	}
	return store.Ip{}, false, nil
}

// mailHosts returns the MX hosts of domain, most preferred first and
// shuffled within one preference, or the domain itself when it has no MX
// (RFC 5321 5.1); a null MX (RFC 7505) or a domain that does not exist
// ends the message at once.
func (d *Deliverer) mailHosts(ctx context.Context, domain string) ([]string, *outcome) {
	mxs, err := d.Resolver.LookupMX(ctx, domain)
	var dnsErr *net.DNSError
	switch {
	case err == nil && len(mxs) == 1 && (mxs[0].Host == "." || mxs[0].Host == ""):
		return nil, bounced(556, "5.1.10 "+domain+" accepts no mail (null MX)")
	case err == nil && len(mxs) > 0:
		slices.SortStableFunc(mxs, func(a, b *net.MX) int { return int(a.Pref) - int(b.Pref) })
		for i := 0; i < len(mxs); {
			j := i
			for j < len(mxs) && mxs[j].Pref == mxs[i].Pref {
				j++
			}
			rand.Shuffle(j-i, func(x, y int) { mxs[i+x], mxs[i+y] = mxs[i+y], mxs[i+x] }) //nolint:gosec // G404: load spreading
			i = j
		}
		hosts := make([]string, len(mxs))
		for i, mx := range mxs {
			hosts[i] = strings.TrimSuffix(mx.Host, ".")
		}
		return hosts, nil
	case err != nil && (!errors.As(err, &dnsErr) || !dnsErr.IsNotFound):
		return nil, &outcome{typ: delivery.TypeDeferred, reply: delivery.Reply{Text: "look up the MX of " + domain + ": " + err.Error()}}
	}
	if _, aerr := d.Resolver.LookupIPAddr(ctx, domain); aerr != nil {
		if errors.As(aerr, &dnsErr) && dnsErr.IsNotFound {
			return nil, bounced(550, "5.1.2 "+domain+" has no MX and no address")
		}
		return nil, &outcome{typ: delivery.TypeDeferred, reply: delivery.Reply{Text: "look up " + domain + ": " + aerr.Error()}}
	}
	return []string{domain}, nil
}

// bounced classifies a failure the instance decides itself, as if the
// receiving server had answered it to RCPT.
func bounced(code int, msg string) *outcome {
	se := smtp.ErrorOf(bounce.StageRCPT, "", &textproto.Error{Code: code, Msg: msg})
	return &outcome{typ: delivery.TypeBounced, reply: se.Reply, classification: se.Classification}
}

// route is where one session goes and where it leaves from.
type route struct {
	host, addr, helo string
	local            net.Addr
	// public is the address the receiving server sees.
	public string
	// policy describes the MTA-STS policy the session enforces, if any.
	policy string
	// sts is the recipient domain's MTA-STS policy in enforce or testing
	// mode, which the session's TLS result is reported against.
	sts *mtasts.Policy
}

// session runs the transaction with one address of one host and adds
// the session to logs. final means the outcome stands; otherwise the next
// address or host is tried.
func (d *Deliverer) session(ctx context.Context, row store.MtaQueue, r route, mode smtp.StartTLS, logs *[]*sessionLog) (outcome, bool) {
	port := d.Port
	if port == 0 {
		port = 25
	}
	l := &sessionLog{started: d.Now(), mx: net.JoinHostPort(r.host, strconv.Itoa(port)), ip: r.public, recipient: row.Recipient}
	if r.policy != "" {
		l.line("C", r.policy, 0)
	}
	l.line("C", "connect "+r.public+" -> "+net.JoinHostPort(r.addr, strconv.Itoa(port)), 0)
	start := time.Now()
	out, final, clear := d.exchange(ctx, row, r, port, mode, l)
	l.took, l.out = time.Since(start), out
	*logs = append(*logs, l)
	if d.TLSReports {
		d.countTLS(ctx, row.RecipientDomain, r, l)
	}
	if clear {
		return d.session(ctx, row, r, smtp.TLSOff, logs)
	}
	return out, final
}

// exchange sends the message over one session. clear means the TLS
// handshake failed and the same address is tried again in clear text.
func (d *Deliverer) exchange(ctx context.Context, row store.MtaQueue, r route, port int, mode smtp.StartTLS, l *sessionLog) (out outcome, final, clear bool) {
	cfg := smtp.Config{
		Host: r.host, Port: port, Dial: net.JoinHostPort(r.addr, strconv.Itoa(port)), LocalAddr: r.local, HELO: r.helo, PoolSize: 1, StartTLS: mode,
		Trace: l.line,
		OnTLS: func(state tls.ConnectionState, _ bool) {
			l.setTLS(tls.VersionName(state.Version))
			l.state = &state
		},
		OnNoStartTLS: func() { l.noStartTLS = true },
		TLS:          &tls.Config{ServerName: r.host, RootCAs: d.RootCAs, MinVersion: tls.VersionTLS12},
	}
	t, err := smtp.New(cfg)
	if err != nil {
		return outcome{typ: delivery.TypeDeferred, reply: delivery.Reply{Text: err.Error()}}, true, false
	}
	defer func() { _ = t.Close() }()
	reply, err := t.Send(ctx, delivery.Message{ID: row.ID.String(), From: row.MailFrom, To: []string{row.Recipient}, Raw: row.Raw})
	if err == nil {
		if reply.RemoteMTA == "" {
			reply.RemoteMTA = r.host
		}
		return outcome{typ: delivery.TypeDelivered, reply: reply}, true, false
	}
	if errors.Is(err, smtp.ErrTLSHandshake) {
		l.handshake = err
	}
	clear = mode == smtp.TLSOpportunistic && errors.Is(err, smtp.ErrTLSHandshake)
	var se *delivery.SendError
	if !errors.As(err, &se) {
		return outcome{typ: delivery.TypeDeferred, reply: delivery.Reply{Text: err.Error(), RemoteMTA: r.host}}, false, clear
	}
	rep := se.Reply
	if rep.Code == 0 {
		rep.Text = se.Error()
	}
	if rep.RemoteMTA == "" {
		rep.RemoteMTA = r.host
	}
	switch {
	case !se.Temporary:
		return outcome{typ: delivery.TypeBounced, reply: rep, classification: se.Classification}, true, clear
	case se.Session || se.Reply.Code == 0:
		return outcome{typ: delivery.TypeDeferred, reply: rep, classification: se.Classification}, false, clear
	}
	return outcome{typ: delivery.TypeDeferred, reply: rep, classification: se.Classification}, true, clear
}

// TranscriptLine is one line of a recorded session, stored as JSON in
// mta_sessions.transcript.
type TranscriptLine struct {
	From string   `json:"from"`
	Text string   `json:"text"`
	Ms   *float64 `json:"ms,omitempty"`
}

// sessionLog is one SMTP session as the message shows it.
type sessionLog struct {
	started   time.Time
	mx, ip    string
	recipient string
	took      time.Duration
	out       outcome
	next      pgtype.Timestamptz

	// state, noStartTLS and handshake are what the session's STARTTLS
	// came to, for TLS reporting.
	state      *tls.ConnectionState
	noStartTLS bool
	handshake  error

	mu    sync.Mutex
	tls   string
	lines []TranscriptLine
}

// The result types of RFC 8460 section 4.3 a session can come to.
const (
	TLSStartTLSNotSupported = "starttls-not-supported"
	TLSHostMismatch         = "certificate-host-mismatch"
	TLSExpired              = "certificate-expired"
	TLSNotTrusted           = "certificate-not-trusted"
	TLSValidationFailure    = "validation-failure"
)

// tlsResult is the RFC 8460 result type of a session to host, "" for a
// success, and false when the session ended before STARTTLS. Without a
// policy a session succeeds once TLS starts; under a policy the host
// must match it and present a certificate valid for its name.
func tlsResult(l *sessionLog, host string, sts *mtasts.Policy, roots *x509.CertPool) (string, bool) {
	switch {
	case l.noStartTLS:
		return TLSStartTLSNotSupported, true
	case l.handshake != nil:
		return certificateResult(l.handshake), true
	case l.state == nil:
		return "", false
	case sts == nil:
		return "", true
	case !sts.Matches(host):
		return TLSValidationFailure, true
	}
	if err := smtp.Verify(*l.state, host, roots); err != nil {
		return certificateResult(err), true
	}
	return "", true
}

func certificateResult(err error) string {
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	var unknown x509.UnknownAuthorityError
	switch {
	case errors.As(err, &host):
		return TLSHostMismatch
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return TLSExpired
	case errors.As(err, &unknown):
		return TLSNotTrusted
	}
	return TLSValidationFailure
}

// countTLS adds the session's TLS result to its UTC day's count for the
// recipient domain; a success is counted without the addresses.
func (d *Deliverer) countTLS(ctx context.Context, domain string, r route, l *sessionLog) {
	result, ok := tlsResult(l, r.host, r.sts, d.RootCAs)
	if !ok {
		return
	}
	p := store.AddTLSResultParams{
		Day: pgtype.Date{Time: l.started.UTC().Truncate(24 * time.Hour), Valid: true}, Domain: domain,
		PolicyType: "no-policy-found", Result: result,
	}
	if r.sts != nil {
		p.PolicyType, p.PolicyID = "sts", r.sts.ID
	}
	if result != "" {
		p.SendingIp, p.MxHost = r.public, r.host
	}
	if err := store.New(d.Pool).AddTLSResult(context.WithoutCancel(ctx), p); err != nil {
		d.Log.Error("mta: count the TLS result", "domain", domain, "error", err)
	}
}

func (l *sessionLog) line(from, text string, took time.Duration) {
	tl := TranscriptLine{From: from, Text: text}
	if took > 0 {
		tl.Ms = new(milliseconds(took))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, tl)
}

func (l *sessionLog) setTLS(version string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tls = version
}

// params is the row of the session, with the recipient address replaced
// by <recipient> in what the receiving server said.
func (l *sessionLog) params(message pgtype.UUID) store.InsertMTASessionParams {
	l.mu.Lock()
	defer l.mu.Unlock()
	hide := redactor(l.recipient)
	lines := make([]TranscriptLine, len(l.lines))
	for i, tl := range l.lines {
		if tl.From == "S" {
			tl.Text = hide(tl.Text)
		}
		lines[i] = tl
	}
	transcript, _ := json.Marshal(lines) //nolint:errchkjson // strings and numbers only
	p := store.InsertMTASessionParams{
		MessageID: message, StartedAt: pgtype.Timestamptz{Time: l.started, Valid: true}, Mx: l.mx, Ip: l.ip,
		ReplyText: hide(describe(l.out.reply)), DurationMs: milliseconds(l.took), NextAttemptAt: l.next, Transcript: transcript,
	}
	if l.tls != "" {
		p.Tls = &l.tls
	}
	if c := l.out.reply.Code; c != 0 {
		p.ReplyCode = new(int32(c)) //nolint:gosec // G115: a three-digit reply code
		if l.out.reply.Enhanced != "" {
			p.ReplyEnhanced = &l.out.reply.Enhanced
		}
		if cat := string(l.out.classification.Category); c >= 400 && cat != "" {
			p.ReplyCategory = &cat
		}
	}
	return p
}

func redactor(addr string) func(string) string {
	if addr == "" {
		return func(s string) string { return s }
	}
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(addr))
	return func(s string) string { return re.ReplaceAllLiteralString(s, "<recipient>") }
}

func milliseconds(d time.Duration) float64 {
	return float64(d.Round(100*time.Microsecond)) / float64(time.Millisecond)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
