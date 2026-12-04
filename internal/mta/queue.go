package mta

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"strconv"
	"time"

	"github.com/afluem/bounce"
	"github.com/afluem/carrier"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/store"
)

// Queue is the carrier.Queue of the own MTA: the rows of mta_queue. Record
// stores each attempt's event, sessions, address counts and TLS results
// in the same transaction as the row's next state.
type Queue struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// Lease is how long a claimed row may stay in sending before a later
	// Claim takes it back, such as after a crash. It runs on the
	// database's clock, which every node shares, not on Now.
	Lease time.Duration
	// Rate is the most messages a second the instance delivers, over
	// every worker, with a burst of one second; zero sets no limit.
	Rate int
	// RetryBase and RetryMax bound the wait after a deferral without
	// Outcome.NotBefore: RetryBase doubled per attempt, capped at
	// RetryMax, with jitter.
	RetryBase, RetryMax time.Duration
	// GiveUpAfter is the age at which a message still not delivered
	// bounces as expired.
	GiveUpAfter time.Duration
	// TLSReports counts each session's TLS result for TLS reporting.
	TLSReports bool
	// Connections is the most sessions one sending address opens to the
	// provider of a mailbox; Claim keeps at most twice that, times the
	// pool's sending addresses, of one pool's rows to one destination
	// (a mailbox, or the recipient domain for other) in sending, so a
	// backlog to one destination cannot fill the batch. Nil allows
	// carrier.DefaultConnections for each.
	Connections func(mailbox string) int
	// Jitter is uniform in [0, 1); nil uses math/rand.
	Jitter func() float64
	Now    func() time.Time
}

// claimScan is how many due rows per row wanted Claim reads, among the
// destinations not yet at their limit, to find rows under it.
const claimScan = 8

// limits returns each known mailbox with its connection limit.
func (q *Queue) limits() ([]string, []int32) {
	names := make([]string, len(delivery.Mailboxes))
	conns := make([]int32, len(delivery.Mailboxes))
	for i, m := range delivery.Mailboxes {
		names[i], conns[i] = m.ID, q.connections(m.ID)
	}
	return names, conns
}

func (q *Queue) connections(mailbox string) int32 {
	n := carrier.DefaultConnections
	if q.Connections != nil {
		n = q.Connections(mailbox)
	}
	return int32(max(n, 1)) //nolint:gosec // G115: a connection limit is small
}

// Claim takes back rows whose lease ran out, then claims up to max due
// rows of mailboxes that are not paused, within the instance's rate,
// oldest first, skipping a destination whose rows in sending reach its
// limit (Connections).
func (q *Queue) Claim(ctx context.Context, max int) ([]carrier.Item, error) {
	now := q.Now()
	db := store.New(q.Pool)
	if _, err := db.ReapMTAQueue(ctx); err != nil {
		return nil, fmt.Errorf("mta: reap: %w", err)
	}
	want := int32(max) //nolint:gosec // G115: max is a small batch size
	if q.Rate > 0 {
		granted, err := db.TakeSendTokens(ctx, store.TakeSendTokensParams{Burst: float64(q.Rate), Rate: float64(q.Rate), Now: ts(now), Want: want})
		if err != nil {
			return nil, fmt.Errorf("mta: take send tokens: %w", err)
		}
		if want = granted; want == 0 {
			return nil, nil
		}
	}
	mailboxes, conns := q.limits()
	rows, err := db.ClaimMTAQueue(ctx, store.ClaimMTAQueueParams{
		Now: ts(now), LeaseSeconds: q.Lease.Seconds(), Max: want, Scan: want * claimScan,
		Mailboxes: mailboxes, Connections: conns, OtherConnections: q.connections(delivery.OtherMailbox.ID),
	})
	if q.Rate > 0 && int(want) > len(rows) {
		if rerr := db.ReturnSendTokens(ctx, store.ReturnSendTokensParams{N: float64(int(want) - len(rows)), Burst: float64(q.Rate)}); rerr != nil {
			q.Log.WarnContext(ctx, "send tokens not returned", "error", rerr)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("mta: claim: %w", err)
	}
	items := make([]carrier.Item, len(rows))
	for i, row := range rows {
		items[i] = itemOf(row)
	}
	return items, nil
}

func itemOf(row store.MtaQueue) carrier.Item {
	return carrier.Item{
		ID: row.ID.String(), Domain: row.RecipientDomain,
		Message: carrier.Message{From: row.MailFrom, To: []string{row.Recipient}, Raw: row.Raw},
		Claim:   deref(row.Claim),
	}
}

// row reads the claimed row of item.
func (q *Queue) row(ctx context.Context, item carrier.Item) (store.MtaQueue, error) {
	var id pgtype.UUID
	if err := id.Scan(item.ID); err != nil {
		return store.MtaQueue{}, fmt.Errorf("mta: queue id: %w", err)
	}
	row, err := store.New(q.Pool).GetMTAQueue(ctx, id)
	if err != nil {
		return store.MtaQueue{}, fmt.Errorf("mta: read the row: %w", err)
	}
	return row, nil
}

// attemptOf is what one attempt came to for the row: an event, or a wait
// without one. wait leaves the attempt uncounted, for the reasons waits
// names; held stores the reason without an event.
type attemptOf struct {
	reason         carrier.Reason
	typ            delivery.Type
	reply          delivery.Reply
	classification delivery.Classification
	note           string
	wait, held     bool
}

func readOutcome(out carrier.Outcome) attemptOf {
	var host string
	if n := len(out.Sessions); n > 0 {
		host = out.Sessions[n-1].Host
	}
	switch {
	case out.Status == carrier.StatusDelivered:
		return attemptOf{reason: out.Reason, typ: delivery.TypeDelivered, reply: replyOf(out.Result.Reply, host)}
	case out.Err == nil:
		return attemptOf{reason: out.Reason, typ: delivery.Type(out.Status), reply: delivery.Reply{Text: "no reason recorded"}}
	}
	var h *heldError
	if errors.As(out.Err, &h) {
		return attemptOf{reason: out.Reason, note: note(out.Reason, h.reason), held: true}
	}
	if waits(out.Reason) {
		return attemptOf{reason: out.Reason, note: note(out.Reason, out.Err.Error()), wait: true}
	}
	a := attemptOf{reason: out.Reason, typ: delivery.TypeDeferred, reply: replyOf(out.Err.Reply, host), classification: classificationOf(out.Err)}
	if out.Status == carrier.StatusBounced {
		a.typ = delivery.TypeBounced
	}
	if a.reply.Code == 0 {
		a.reply.Text = out.Err.Error()
	}
	return a
}

// waits reports whether an outcome of reason waits for its next try
// without an event and without using a try: the instance held it back
// (a pause, a rate, no free session, a shared budget) or stopped (its
// context ended); the recipient's server said nothing about it.
func waits(reason carrier.Reason) bool {
	switch reason {
	case carrier.ReasonSignalPause, carrier.ReasonOverridePause, carrier.ReasonRate,
		carrier.ReasonTimeout, carrier.ReasonAdmit, carrier.ReasonCanceled:
		return true
	}
	return false
}

// hold stops every path from sending the row's sending domain to its
// provider until the signal's pause ends, when the receiver named the
// domain rather than the address (carrier.ScopeDomain, such as Gmail's
// 4.7.28 for a DKIM domain); Claim skips the held rows on every node.
func hold(ctx context.Context, db *store.Queries, row store.MtaQueue, out carrier.Outcome, now time.Time) error {
	sig := out.Signal
	if sig.Scope != carrier.ScopeDomain || sig.Pause <= 0 || out.Err == nil {
		return nil
	}
	err := db.HoldMTADomain(ctx, store.HoldMTADomainParams{
		SendingDomain: row.SendingDomain, Provider: Provider(row.Mailbox, row.RecipientDomain),
		Now: ts(now), Until: ts(now.Add(sig.Pause)), Rule: sig.Rule, Reply: describe(replyOf(out.Err.Reply, "")),
	})
	if err != nil {
		return fmt.Errorf("mta: hold the sending domain: %w", err)
	}
	return nil
}

// note is the last error of a row: the carrier reason, then the detail.
func note(reason carrier.Reason, detail string) string {
	return string(reason) + ": " + detail
}

func replyOf(r carrier.Reply, host string) delivery.Reply {
	if r.Code == 0 && r.Text == "" {
		return delivery.Reply{}
	}
	return delivery.Reply{Code: r.Code, Enhanced: r.Enhanced, Text: r.Text, RemoteMTA: host, ProviderMessageID: r.QueueID}
}

func classificationOf(e *carrier.Error) delivery.Classification {
	if e.Reply.Code == 0 {
		return delivery.Classification{}
	}
	c := delivery.Classification{
		Failure: e.Result.Failure, Category: e.Result.Category, Retry: e.Result.Retry, Suppression: e.Result.Suppression,
		Code: e.Reply.Enhanced, RulesVersion: e.Result.RulesVersion,
	}
	if c.Code == "" && c.Category != bounce.CategoryUnknown {
		c.Code = strconv.Itoa(e.Reply.Code)
	}
	return c
}

// Record stores out as the row's attempt: the next try of a deferral at
// Outcome.NotBefore when set, else after the backoff of its attempts; an
// expired message bounces; a delivery or a bounce leaves the queue. A
// row no longer queued was delivered or bounced already, by this attempt
// or by an attempt after its lease ran out, so the outcome changes
// nothing: the Engine retries Record, and a late deferral must not bring
// the message back.
func (q *Queue) Record(ctx context.Context, item carrier.Item, out carrier.Outcome) error {
	row, err := q.row(ctx, item)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	now := q.Now()
	a := readOutcome(out)
	if (a.note != "" || a.typ == delivery.TypeDeferred) && q.GiveUpAfter > 0 && now.Sub(row.CreatedAt.Time) >= q.GiveUpAfter {
		last := outcome{typ: a.typ, reply: a.reply, note: a.note}
		e := expired(last, q.GiveUpAfter)
		a = attemptOf{typ: e.typ, reply: e.reply, classification: e.classification}
	}
	next := ts(now.Add(delivery.Backoff(int(row.Attempts), q.RetryBase, q.RetryMax, q.jitter())))
	if !out.NotBefore.IsZero() {
		next = ts(out.NotBefore)
	}
	ctx = context.WithoutCancel(ctx)
	err = pgx.BeginFunc(ctx, q.Pool, func(tx pgx.Tx) error {
		db := store.New(tx)
		claim, err := db.LockMTAQueueClaim(ctx, row.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("mta: lock the row: %w", err)
		}
		if stale(item, claim, out) {
			return nil
		}
		if err := hold(ctx, db, row, out, now); err != nil {
			return err
		}
		switch {
		case a.wait:
			return db.WaitMTAQueue(ctx, store.WaitMTAQueueParams{ID: row.ID, NextAttemptAt: next, LastError: &a.note})
		case a.held:
			return db.RescheduleMTAQueue(ctx, store.RescheduleMTAQueueParams{ID: row.ID, NextAttemptAt: next, LastError: &a.note})
		}
		return q.store(ctx, tx, row, out, a, now, next)
	})
	if err != nil || !q.TLSReports {
		return err
	}
	for _, l := range out.Sessions {
		q.countTLS(ctx, row.RecipientDomain, l)
	}
	return nil
}

// usedTLS reports whether the last session of out, the one that
// delivered, used TLS.
func usedTLS(out carrier.Outcome) bool {
	return len(out.Sessions) > 0 && out.Sessions[len(out.Sessions)-1].TLS != nil
}

// stale reports whether out is a deferral from a claim the row no longer
// has, such as one that outlived its lease: it changes nothing, while a
// delivery or a bounce still ends the row.
func stale(item carrier.Item, claim *string, out carrier.Outcome) bool {
	final := out.Status == carrier.StatusDelivered || out.Status == carrier.StatusBounced
	return !final && item.Claim != deref(claim)
}

// store writes the attempt's event, its sessions and the address's count,
// then reschedules or removes the row.
func (q *Queue) store(ctx context.Context, tx pgx.Tx, row store.MtaQueue, out carrier.Outcome, a attemptOf, now time.Time, next pgtype.Timestamptz) error {
	db := store.New(tx)
	conn, err := localConnection(ctx, db)
	if err != nil {
		return err
	}
	id := row.ID.String()
	stored, err := ingest.StoreIn(ctx, tx, delivery.Event{
		Key: string(a.typ) + ":" + id + ":" + strconv.Itoa(int(row.Attempts)), Source: Source, ConnectionID: conn.String(), At: now,
		ProviderMessageID: id, MessageID: id, Recipient: row.Recipient, Type: a.typ,
		Reply: a.reply, Classification: a.classification, Identity: row.SendingDomain,
		Mail: delivery.Mail{From: row.MailFrom}, Attempt: int(row.Attempts), TLS: usedTLS(out),
	})
	if err != nil {
		return err
	}
	if stored && out.Source.Addr.IsValid() {
		if err := q.countOutcome(ctx, db, row, out.Source.Addr.String(), a.typ, now); err != nil {
			return err
		}
	}
	if stored && len(out.Sessions) > 0 {
		m, err := db.GetMessageForUpdate(ctx, store.GetMessageForUpdateParams{ConnectionID: conn, ProviderMessageID: id, Recipient: row.Recipient})
		if err != nil {
			return fmt.Errorf("mta: find the message: %w", err)
		}
		for i, l := range out.Sessions {
			p := q.sessionParams(m.ID, row, l, out)
			if i == len(out.Sessions)-1 && a.typ == delivery.TypeDeferred {
				p.NextAttemptAt = next
			}
			if err := db.InsertMTASession(ctx, p); err != nil {
				return fmt.Errorf("mta: record session: %w", err)
			}
		}
	}
	if a.typ == delivery.TypeDeferred {
		msg := note(a.reason, describe(a.reply))
		return db.RescheduleMTAQueue(ctx, store.RescheduleMTAQueueParams{ID: row.ID, NextAttemptAt: next, LastError: &msg})
	}
	return db.DeleteMTAQueue(ctx, row.ID)
}

// countOutcome adds the attempt to the hourly outcomes of the address it
// left from; an address the instance does not know is not counted.
func (q *Queue) countOutcome(ctx context.Context, db *store.Queries, row store.MtaQueue, addr string, typ delivery.Type, now time.Time) error {
	ip, err := db.GetIPByAddress(ctx, &addr)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("mta: find the address: %w", err)
	}
	add := store.AddIPOutcomeParams{IpID: ip.ID, Hour: ts(now.UTC().Truncate(time.Hour)), Mailbox: row.Mailbox}
	switch typ {
	case delivery.TypeDelivered:
		add.Delivered = 1
	case delivery.TypeDeferred:
		add.Deferred = 1
	default:
		add.Returned = 1
	}
	if err := db.AddIPOutcome(ctx, add); err != nil {
		return fmt.Errorf("mta: count the address's outcome: %w", err)
	}
	return nil
}

// sessionParams is the row of one session, with the recipient address
// replaced by <recipient> in what the receiving server said. The server's
// reply is the session's failure, or the delivery's reply on the session
// that delivered.
func (q *Queue) sessionParams(message pgtype.UUID, row store.MtaQueue, l carrier.SessionLog, out carrier.Outcome) store.InsertMTASessionParams {
	hide := redactor(row.Recipient)
	var lines []TranscriptLine
	if l.Policy != nil && l.Policy.Enforce {
		lines = append(lines, TranscriptLine{From: "C", Text: "MTA-STS policy " + l.Policy.ID + " of " + row.RecipientDomain + " enforced: TLS with a certificate valid for the host"})
	}
	if !l.Reused {
		lines = append(lines, TranscriptLine{From: "C", Text: "connect " + l.Source.String() + " -> " + l.Remote})
	}
	for _, ln := range l.Lines {
		tl := TranscriptLine{From: ln.From, Text: ln.Text}
		if ln.From == "S" {
			tl.Text = hide(tl.Text)
		}
		if ln.Took > 0 {
			tl.Ms = new(milliseconds(ln.Took))
		}
		lines = append(lines, tl)
	}
	transcript, _ := json.Marshal(lines) //nolint:errchkjson // strings and numbers only
	p := store.InsertMTASessionParams{
		MessageID: message, StartedAt: ts(l.Started), Mx: mxOf(l), Ip: l.Source.String(),
		DurationMs: milliseconds(l.Took), Transcript: transcript,
	}
	if l.TLS != nil {
		p.Tls = new(tls.VersionName(l.TLS.Version))
	}
	var reply delivery.Reply
	var class delivery.Classification
	switch {
	case l.Err != nil:
		reply, class = replyOf(l.Err.Reply, l.Host), classificationOf(l.Err)
		if reply.Code == 0 {
			reply.Text = l.Err.Error()
		}
	case out.Status == carrier.StatusDelivered:
		reply = replyOf(out.Result.Reply, l.Host)
	}
	p.ReplyText = hide(describe(reply))
	if reply.Code != 0 {
		p.ReplyCode = new(int32(reply.Code)) //nolint:gosec // G115: a three-digit reply code
		if reply.Enhanced != "" {
			p.ReplyEnhanced = new(reply.Enhanced)
		}
		if cat := string(class.Category); cat != "" {
			p.ReplyCategory = &cat
		}
	}
	return p
}

// mxOf is the host and port of a session's server.
func mxOf(l carrier.SessionLog) string {
	if _, port, err := net.SplitHostPort(l.Remote); err == nil {
		return net.JoinHostPort(l.Host, port)
	}
	return l.Host
}

// countTLS adds a session's TLS result to its UTC day's count for the
// recipient domain; a success is counted without the addresses.
func (q *Queue) countTLS(ctx context.Context, domain string, l carrier.SessionLog) {
	if l.TLSResult == carrier.TLSUnreported {
		return
	}
	p := store.AddTLSResultParams{
		Day: pgtype.Date{Time: l.Started.UTC().Truncate(24 * time.Hour), Valid: true}, Domain: domain,
		PolicyType: string(carrier.PolicyNone),
	}
	if l.Policy != nil {
		p.PolicyType, p.PolicyID = string(l.Policy.Type), l.Policy.ID
	}
	if l.TLSResult != carrier.TLSSuccess {
		p.Result, p.SendingIp, p.MxHost = string(l.TLSResult), l.Source.String(), l.Host
	}
	if err := store.New(q.Pool).AddTLSResult(ctx, p); err != nil {
		q.Log.ErrorContext(ctx, "mta: count the TLS result", "domain", domain, "error", err)
	}
}

func (q *Queue) jitter() float64 {
	if q.Jitter != nil {
		return q.Jitter()
	}
	return rand.Float64() //nolint:gosec // G404: jitter needs no secrecy
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
