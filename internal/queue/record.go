package queue

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/afluem/bounce"
	"github.com/afluem/carrier"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/store"
)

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
	var h *port.HeldError
	if errors.As(out.Err, &h) {
		return attemptOf{reason: out.Reason, note: note(out.Reason, h.Reason), held: true}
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
// 4.7.28 for a DKIM domain); a claim skips the held rows on every node.
func hold(ctx context.Context, db *store.Queries, row store.MtaQueue, out carrier.Outcome) error {
	sig := out.Signal
	if sig.Scope != carrier.ScopeDomain || sig.Pause <= 0 || out.Err == nil {
		return nil
	}
	err := db.HoldMTADomain(ctx, store.HoldMTADomainParams{
		SendingDomain: row.SendingDomain, Provider: Provider(row.Mailbox, row.RecipientDomain),
		PauseSeconds: sig.Pause.Seconds(), Rule: sig.Rule, Reply: describe(replyOf(out.Err.Reply, "")),
	})
	if err != nil {
		return fmt.Errorf("queue: hold the sending domain: %w", err)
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
	return delivery.Classify(e.Result, e.Reply.Enhanced, e.Reply.Code)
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
	return !final && item.Claim != store.Deref(claim)
}

// Record stores each attempt of a batch as its row's attempt, each in
// its own transaction with its event, the hourly count of the address it
// left from and its sessions, so a failed write loses nothing: the row
// keeps its claim and the Engine retries Record. The next try of a
// deferral is Outcome.NotBefore when set, else after the backoff of its
// attempts, due on the database's clock; an expired message bounces; a
// delivery or a bounce leaves the queue. A row no longer queued was
// delivered or bounced already, by this attempt or by an attempt after
// its lease ran out, so the outcome changes nothing: the Engine retries
// Record, and a late deferral must not bring the message back. A row's
// transaction holds the shared rollup rows only for that row, as a
// longer one would make the nodes wait on each other. The addresses are
// read once per batch; the TLS results are counted once per result after
// the rows, and a failure there is logged, as they are reports. It
// returns the error of each attempt, nil for an attempt stored or one
// that changes nothing.
func (n *Node) Record(ctx context.Context, attempts []port.Attempt) []error {
	ctx = context.WithoutCancel(ctx)
	now := n.Now()
	errs := make([]error, len(attempts))
	fail := func(err error) []error {
		for i := range errs {
			errs[i] = err
		}
		return errs
	}
	q := store.New(n.Pool)
	conn, err := localConnection(ctx, q)
	if err != nil {
		return fail(fmt.Errorf("queue: local connection: %w", err))
	}
	known, err := addressIDs(ctx, q, attempts)
	if err != nil {
		return fail(err)
	}
	batch := &writer{now: now, conn: conn}
	var mu sync.Mutex
	var g errgroup.Group
	g.SetLimit(RecordParallel)
	seen := make(map[pgtype.UUID]bool, len(attempts))
	for i, a := range attempts {
		var id pgtype.UUID
		if err := id.Scan(a.Item.ID); err != nil {
			errs[i] = fmt.Errorf("queue: queue id %s: %w", a.Item.ID, err)
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		g.Go(func() error {
			w := &writer{now: now, conn: conn, ips: known}
			errs[i] = n.recordOne(ctx, w, id, a)
			if errs[i] == nil {
				mu.Lock()
				batch.merge(w)
				mu.Unlock()
			}
			return nil
		})
	}
	_ = g.Wait()
	for _, c := range batch.counted {
		metrics.Deliveries.WithLabelValues(string(c.typ), c.mailbox).Inc()
	}
	if n.TLSReports {
		n.countTLS(ctx, batch.tls)
	}
	return errs
}

// RecordParallel is how many attempts of a batch Record stores at once,
// each on its own connection.
const RecordParallel = 8

// addressIDs is the id of each sending address the attempts left from
// that the instance knows, by public address.
func addressIDs(ctx context.Context, q *store.Queries, attempts []port.Attempt) (map[string]pgtype.UUID, error) {
	var addrs []string
	for _, a := range attempts {
		if s := a.Outcome.Source.Addr; s.IsValid() && !slices.Contains(addrs, s.String()) {
			addrs = append(addrs, s.String())
		}
	}
	if len(addrs) == 0 {
		return nil, nil
	}
	known, err := q.ListIPsByAddress(ctx, addrs)
	if err != nil {
		return nil, fmt.Errorf("queue: find the addresses: %w", err)
	}
	ids := make(map[string]pgtype.UUID, len(known))
	for _, ip := range known {
		ids[ip.PublicAddress] = ip.ID
	}
	return ids, nil
}

// recordOne stores attempt a of the row id in its own transaction.
func (n *Node) recordOne(ctx context.Context, w *writer, id pgtype.UUID, a port.Attempt) error {
	return pgx.BeginFunc(ctx, n.Pool, func(tx pgx.Tx) error {
		w.tx, w.db = tx, store.New(tx)
		rows, err := w.db.LockMTAQueueRows(ctx, []pgtype.UUID{id})
		if err != nil {
			return fmt.Errorf("queue: lock the row: %w", err)
		}
		if len(rows) == 0 || stale(a.Item, rows[0].Claim, a.Outcome) {
			return nil
		}
		if err := n.attempt(ctx, w, rows[0], a.Outcome); err != nil {
			return err
		}
		if len(w.done) > 0 {
			if err := w.db.DeleteMTAQueue(ctx, w.done); err != nil {
				return fmt.Errorf("queue: remove the row: %w", err)
			}
		}
		return nil
	})
}

// attempt stores one row's attempt in w.
func (n *Node) attempt(ctx context.Context, w *writer, row store.MtaQueue, out carrier.Outcome) error {
	a := readOutcome(out)
	if (a.note != "" || a.typ == delivery.TypeDeferred) && n.GiveUpAfter > 0 && w.now.Sub(row.CreatedAt.Time) >= n.GiveUpAfter {
		e := expired(outcome{typ: a.typ, reply: a.reply, note: a.note}, n.GiveUpAfter)
		a = attemptOf{typ: e.typ, reply: e.reply, classification: e.classification}
	}
	delay := n.backoff(row.Attempts)
	if !out.NotBefore.IsZero() {
		delay = out.NotBefore.Sub(w.now)
	}
	if err := hold(ctx, w.db, row, out); err != nil {
		return err
	}
	switch {
	case a.wait:
		return w.db.WaitMTAQueue(ctx, store.WaitMTAQueueParams{ID: row.ID, DelaySeconds: seconds(delay), LastError: &a.note})
	case a.held:
		_, err := w.db.RescheduleMTAQueue(ctx, store.RescheduleMTAQueueParams{ID: row.ID, DelaySeconds: seconds(delay), LastError: &a.note})
		return err
	}
	if n.TLSReports {
		for _, l := range out.Sessions {
			w.addTLS(row.RecipientDomain, l)
		}
	}
	return w.store(ctx, row, out, a, delay)
}

// seconds is a wait in seconds, zero for one already over.
func seconds(d time.Duration) float64 { return max(d, 0).Seconds() }

// writer writes the attempts of one transaction, and collects what an
// attempt removes and what a batch counts once it is stored: the
// metrics and the TLS results.
type writer struct {
	tx   pgx.Tx
	db   *store.Queries
	now  time.Time
	conn pgtype.UUID
	// ips are the ids of the sending addresses, by public address.
	ips     map[string]pgtype.UUID
	done    []pgtype.UUID
	tls     map[store.AddTLSResultParams]int64
	counted []counted
}

type counted struct {
	typ     delivery.Type
	mailbox string
}

// store writes the attempt's event, reschedules a deferral or queues the
// row's removal, and, when the event is new, the address's count and the
// sessions (record).
func (w *writer) store(ctx context.Context, row store.MtaQueue, out carrier.Outcome, a attemptOf, delay time.Duration) error {
	id := row.ID.String()
	stored, err := ingest.StoreIn(ctx, w.tx, delivery.Event{
		Key: string(a.typ) + ":" + id + ":" + strconv.Itoa(int(row.Attempts)), Source: Source, ConnectionID: w.conn.String(), At: w.now,
		ProviderMessageID: id, MessageID: id, Recipient: row.Recipient, Type: a.typ,
		Reply: a.reply, Classification: a.classification, Identity: row.SendingDomain,
		Mail: delivery.Mail{From: row.MailFrom}, Attempt: int(row.Attempts), TLS: usedTLS(out),
	})
	if err != nil {
		return err
	}
	w.counted = append(w.counted, counted{a.typ, row.Mailbox})
	var next pgtype.Timestamptz
	if a.typ == delivery.TypeDeferred {
		msg := note(a.reason, describe(a.reply))
		next, err = w.db.RescheduleMTAQueue(ctx, store.RescheduleMTAQueueParams{ID: row.ID, DelaySeconds: seconds(delay), LastError: &msg})
		if err != nil {
			return err
		}
	} else {
		w.done = append(w.done, row.ID)
	}
	if !stored {
		return nil
	}
	return w.record(ctx, row, out, a.typ, next)
}

// record adds the attempt to the hourly outcomes of the address it left
// from, when the instance knows the address, and writes its sessions
// under the row's message in one COPY; next is the next try of a
// deferral, kept on its last session.
func (w *writer) record(ctx context.Context, row store.MtaQueue, out carrier.Outcome, typ delivery.Type, next pgtype.Timestamptz) error {
	if ip, ok := w.ips[out.Source.Addr.String()]; ok && out.Source.Addr.IsValid() {
		p := store.AddIPOutcomeParams{IpID: ip, Hour: store.Time(w.now.UTC().Truncate(time.Hour)), Mailbox: row.Mailbox}
		switch typ {
		case delivery.TypeDelivered:
			p.Delivered = 1
		case delivery.TypeDeferred:
			p.Deferred = 1
		default:
			p.Returned = 1
		}
		if err := w.db.AddIPOutcome(ctx, p); err != nil {
			return fmt.Errorf("queue: count the address's outcome: %w", err)
		}
	}
	if len(out.Sessions) == 0 {
		return nil
	}
	message, err := w.message(ctx, row)
	if err != nil {
		return err
	}
	sessions := make([]store.InsertMTASessionsParams, len(out.Sessions))
	for i, l := range out.Sessions {
		sessions[i] = sessionParams(message, row, l, out)
	}
	if typ == delivery.TypeDeferred {
		sessions[len(sessions)-1].NextAttemptAt = next
	}
	if _, err := w.db.InsertMTASessions(ctx, sessions); err != nil {
		return fmt.Errorf("queue: record the sessions: %w", err)
	}
	return nil
}

// message is the id of the row's message: the queue id, or for a row
// queued before message ids were UUIDv7 the id ingest.StoreIn resolved
// for the attempt's event in the same transaction, so the sessions land
// under the message the event updated.
func (w *writer) message(ctx context.Context, row store.MtaQueue) (pgtype.UUID, error) {
	id := row.ID.String()
	return ingest.MessageID(ctx, w.db, w.conn, delivery.Event{MessageID: id, ProviderMessageID: id, Recipient: row.Recipient, At: w.now})
}

// addTLS adds a session's TLS result to its UTC day's count for the
// recipient domain; a success is counted without the addresses.
func (w *writer) addTLS(domain string, l carrier.SessionLog) {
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
	if w.tls == nil {
		w.tls = map[store.AddTLSResultParams]int64{}
	}
	w.tls[p]++
}

// merge adds what the committed attempt of o collected to w.
func (w *writer) merge(o *writer) {
	w.counted = append(w.counted, o.counted...)
	for p, k := range o.tls {
		if w.tls == nil {
			w.tls = map[store.AddTLSResultParams]int64{}
		}
		w.tls[p] += k
	}
}

// countTLS adds the TLS results of a batch to their counts, one
// statement per result; a failure is logged, as the counts are reports.
func (n *Node) countTLS(ctx context.Context, results map[store.AddTLSResultParams]int64) {
	q := store.New(n.Pool)
	for p, k := range results {
		p.Sessions = k
		if err := q.AddTLSResult(ctx, p); err != nil {
			n.Log.ErrorContext(ctx, "queue: count the TLS result", "domain", p.Domain, "error", err)
		}
	}
}

// TranscriptLine is one line of a recorded session, stored as JSON in
// mta_sessions.transcript.
type TranscriptLine struct {
	From string   `json:"from"`
	Text string   `json:"text"`
	Ms   *float64 `json:"ms,omitempty"`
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

// sessionParams is the row of one session, with the recipient address
// replaced by <recipient> in what the receiving server said. The server's
// reply is the session's failure, or the delivery's reply on the session
// that delivered.
func sessionParams(message pgtype.UUID, row store.MtaQueue, l carrier.SessionLog, out carrier.Outcome) store.InsertMTASessionsParams {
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
	p := store.InsertMTASessionsParams{
		MessageID: message, StartedAt: store.Time(l.Started), Mx: mxOf(l), Ip: l.Source.String(),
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

// outcome is a temporary result the expiry turns into a bounce.
type outcome struct {
	typ   delivery.Type
	reply delivery.Reply
	note  string
}

// expired turns the last temporary outcome into a bounce: the message is
// older than GiveUpAfter. The last reply stays, so the reason the
// receiving server kept giving is what the message shows.
func expired(last outcome, after time.Duration) attemptOf {
	r := last.reply
	if last.note != "" {
		r = delivery.Reply{Text: last.note}
	}
	if r.Code == 0 {
		r.Text = "gave up after " + after.String() + ": " + r.Text
	}
	return attemptOf{typ: delivery.TypeBounced, reply: r, classification: delivery.Classification{
		Failure: bounce.FailurePermanent, Category: bounce.CategoryExpired, Code: "4.4.7", RulesVersion: bounce.RulesVersion,
	}}
}

func describe(r delivery.Reply) string {
	if r.Code == 0 {
		return r.Text
	}
	return strings.TrimSpace(strconv.Itoa(r.Code) + " " + r.Enhanced + " " + r.Text)
}

// Provider is what the sending limits group by: the known mailbox
// provider, or the recipient domain for the Other provider.
func Provider(mailbox, domain string) string {
	if mailbox == delivery.OtherMailbox.ID {
		return domain
	}
	return mailbox
}

// Expiry bounces the queued messages no delivery node delivered within
// GiveUpAfter: a jobs loop, so it reaches the rows of a pool whose node
// stopped.
type Expiry struct {
	Pool        *pgxpool.Pool
	Log         *slog.Logger
	GiveUpAfter time.Duration
	Now         func() time.Time
}

// Expire bounces, in a batch of up to batch rows, the queued rows older
// than GiveUpAfter, with the event an expiry in Record stores: an expired
// bounce (4.4.7) whose reply is the row's last error. It returns how many
// it bounced.
func (e *Expiry) Expire(ctx context.Context, batch int) (int, error) {
	if e.GiveUpAfter <= 0 {
		return 0, nil
	}
	var w *writer
	err := pgx.BeginFunc(ctx, e.Pool, func(tx pgx.Tx) error {
		now := e.Now()
		w = &writer{tx: tx, db: store.New(tx), now: now}
		rows, err := w.db.ExpiredMTAQueue(ctx, store.ExpiredMTAQueueParams{AfterSeconds: e.GiveUpAfter.Seconds(), Max: int32(min(batch, 1<<20))}) //nolint:gosec // G115: clamped
		if err != nil {
			return fmt.Errorf("queue: expired rows: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		if w.conn, err = localConnection(ctx, w.db); err != nil {
			return fmt.Errorf("queue: local connection: %w", err)
		}
		for _, row := range rows {
			last := "not tried: no delivery node claimed it"
			if row.LastError != nil {
				last = *row.LastError
			}
			if err := w.store(ctx, row, carrier.Outcome{}, expired(outcome{note: last}, e.GiveUpAfter), 0); err != nil {
				return err
			}
		}
		if len(w.done) > 0 {
			if err := w.db.DeleteMTAQueue(ctx, w.done); err != nil {
				return fmt.Errorf("queue: remove the rows: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, c := range w.counted {
		metrics.Deliveries.WithLabelValues(string(c.typ), c.mailbox).Inc()
	}
	return len(w.counted), nil
}
