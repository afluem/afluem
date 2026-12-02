package mta

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/textproto"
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
	// recipient domain; zero means 5.
	PerDomain int
	// Jitter is uniform in [0, 1); nil uses math/rand.
	Jitter func() float64
	// Lease is how long a claimed row may stay in sending before another
	// pass takes it back, such as after a crash.
	Lease time.Duration
	Now   func() time.Time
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
	rows, err := q.ClaimMTAQueue(ctx, store.ClaimMTAQueueParams{
		Now: pgtype.Timestamptz{Time: now, Valid: true}, LeaseUntil: pgtype.Timestamptz{Time: now.Add(d.Lease), Valid: true}, Max: int32(d.Batch), //nolint:gosec // G115: Batch is a small configured size
	})
	if err != nil {
		return 0, fmt.Errorf("mta: claim: %w", err)
	}
	limit := d.PerDomain
	if limit <= 0 {
		limit = 5
	}
	slots := map[string]chan struct{}{}
	for _, row := range rows {
		if slots[row.RecipientDomain] == nil {
			slots[row.RecipientDomain] = make(chan struct{}, limit)
		}
	}
	var wg sync.WaitGroup
	for _, row := range rows {
		slot := slots[row.RecipientDomain]
		wg.Go(func() {
			slot <- struct{}{}
			defer func() { <-slot }()
			if err := d.deliver(ctx, row); err != nil {
				d.Log.ErrorContext(ctx, "delivery not recorded", "queue_id", row.ID.String(), "error", err)
			}
		})
	}
	wg.Wait()
	return len(rows), nil
}

// outcome is what one attempt ended in.
type outcome struct {
	typ            delivery.Type
	reply          delivery.Reply
	classification delivery.Classification
	// note is why the row waits without an event, such as a pool with no
	// address ready.
	note string
}

func (d *Deliverer) deliver(ctx context.Context, row store.MtaQueue) error {
	out := d.attempt(ctx, row)
	now := d.Now()
	if (out.note != "" || out.typ == delivery.TypeDeferred) && d.GiveUpAfter > 0 && now.Sub(row.CreatedAt.Time) >= d.GiveUpAfter {
		out = expired(out, d.GiveUpAfter)
	}
	next := pgtype.Timestamptz{Time: now.Add(d.backoff(int(row.Attempts))), Valid: true}
	return pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if out.note != "" {
			return q.RescheduleMTAQueue(ctx, store.RescheduleMTAQueueParams{ID: row.ID, NextAttemptAt: next, LastError: &out.note})
		}
		conn, err := q.EnsureLocalConnection(ctx)
		if err != nil {
			return err
		}
		id := row.ID.String()
		if _, err := ingest.StoreIn(ctx, tx, delivery.Event{
			Key: string(out.typ) + ":" + id + ":" + strconv.Itoa(int(row.Attempts)), Source: Source, ConnectionID: conn.String(), At: now,
			ProviderMessageID: id, MessageID: id, Recipient: row.Recipient, Type: out.typ,
			Reply: out.reply, Classification: out.classification, Identity: row.SendingDomain,
			Mail: delivery.Mail{From: row.MailFrom},
		}); err != nil {
			return err
		}
		if out.typ == delivery.TypeDeferred {
			msg := describe(out.reply)
			return q.RescheduleMTAQueue(ctx, store.RescheduleMTAQueueParams{ID: row.ID, NextAttemptAt: next, LastError: &msg})
		}
		return q.DeleteMTAQueue(ctx, row.ID)
	})
}

func (d *Deliverer) backoff(attempts int) time.Duration {
	jitter := rand.Float64 //nolint:gosec // G404: jitter needs no secrecy
	if d.Jitter != nil {
		jitter = d.Jitter
	}
	return delivery.Backoff(attempts, d.RetryBase, d.RetryMax, jitter())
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
// answers the transaction.
func (d *Deliverer) attempt(ctx context.Context, row store.MtaQueue) outcome {
	ips, err := store.New(d.Pool).ListSendingIPs(ctx, row.PoolID)
	if err != nil {
		return outcome{note: "read the pool's addresses: " + err.Error()}
	}
	if len(ips) == 0 {
		return outcome{note: "the pool has no address ready to send: an address sends once its reverse DNS is confirmed and it is not paused"}
	}
	ip := ips[rand.IntN(len(ips))] //nolint:gosec // G404: spreading mail over addresses needs no secrecy
	helo := d.Hostname
	if ip.Hostname != nil {
		helo = *ip.Hostname
	}
	local := &net.TCPAddr{IP: net.ParseIP(*ip.PrivateAddress)}

	hosts, fail := d.mailHosts(ctx, row.RecipientDomain)
	if fail != nil {
		return *fail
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
			o, final := d.session(ctx, row, host, a.IP.String(), helo, local, smtp.TLSOpportunistic)
			if final {
				return o
			}
			last = o
		}
	}
	return last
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

// session runs the transaction with one address of one host. final means
// the outcome stands; otherwise the next address or host is tried.
func (d *Deliverer) session(ctx context.Context, row store.MtaQueue, host, addr, helo string, local net.Addr, mode smtp.StartTLS) (outcome, bool) {
	port := d.Port
	if port == 0 {
		port = 25
	}
	t, err := smtp.New(smtp.Config{
		Host: host, Port: port, Dial: net.JoinHostPort(addr, strconv.Itoa(port)), LocalAddr: local, HELO: helo, PoolSize: 1, StartTLS: mode,
	})
	if err != nil {
		return outcome{typ: delivery.TypeDeferred, reply: delivery.Reply{Text: err.Error()}}, true
	}
	defer func() { _ = t.Close() }()
	reply, err := t.Send(ctx, delivery.Message{ID: row.ID.String(), From: row.MailFrom, To: []string{row.Recipient}, Raw: row.Raw})
	if err == nil {
		if reply.RemoteMTA == "" {
			reply.RemoteMTA = host
		}
		return outcome{typ: delivery.TypeDelivered, reply: reply}, true
	}
	if mode == smtp.TLSOpportunistic && errors.Is(err, smtp.ErrTLSHandshake) {
		return d.session(ctx, row, host, addr, helo, local, smtp.TLSOff)
	}
	var se *delivery.SendError
	if !errors.As(err, &se) {
		return outcome{typ: delivery.TypeDeferred, reply: delivery.Reply{Text: err.Error(), RemoteMTA: host}}, false
	}
	r := se.Reply
	if r.Code == 0 {
		r.Text = se.Error()
	}
	if r.RemoteMTA == "" {
		r.RemoteMTA = host
	}
	switch {
	case !se.Temporary:
		return outcome{typ: delivery.TypeBounced, reply: r, classification: se.Classification}, true
	case se.Session || se.Reply.Code == 0:
		return outcome{typ: delivery.TypeDeferred, reply: r, classification: se.Classification}, false
	}
	return outcome{typ: delivery.TypeDeferred, reply: r, classification: se.Classification}, true
}
