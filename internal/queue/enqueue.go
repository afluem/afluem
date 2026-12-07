// Package queue owns the queue of the instance's own MTA: it takes
// messages in (Enqueuer, for the API, SMTP submission and the instance's
// own reports), stores each body once and one row per recipient, hands
// the rows to the delivery nodes signed and with their source address
// (Node, the PostgreSQL implementation of port.Port), stores what each
// attempt came to, and serves the admin operations on the queue. Its
// events go through the same ingest path as a provider's, under the local
// connection.
package queue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"mime"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/partitions"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/track/links"
)

// Source names the events of the instance's own MTA.
const Source = "afluem"

// MaxSize is the largest message the queue takes, header and body.
const MaxSize = 10 << 20

// Errors of Enqueue.
var (
	ErrFrom          = errors.New("queue: the message needs one From address")
	ErrUnknownDomain = errors.New("queue: the From domain is not a sending domain of this instance; add it on Domains")
	ErrRecipient     = errors.New("queue: a recipient is not an email address")
	ErrNoRecipient   = errors.New("queue: the message needs a recipient")
	ErrTooLarge      = errors.New("queue: the message is larger than 10 MiB")
	ErrBareCR        = errors.New("queue: the message holds a carriage return without a line feed after it; end lines with CRLF or LF")
)

// bareCR reports whether raw holds a CR not followed by LF, which the
// carrier refuses at delivery: a receiver that ends the data on it would
// take a second, smuggled message.
func bareCR(raw []byte) bool {
	for i, b := range raw {
		if b == '\r' && (i+1 == len(raw) || raw[i+1] != '\n') {
			return true
		}
	}
	return false
}

// signedHeaders are the header fields the DKIM signature covers, after
// RFC 6376 section 5.4.1; one absent when signing cannot be added later
// without breaking the signature.
var signedHeaders = []string{
	"From", "Reply-To", "Subject", "Date", "To", "Cc", "Message-ID", "In-Reply-To", "References",
	"MIME-Version", "Content-Type", "Content-Transfer-Encoding", "List-Unsubscribe", "List-Unsubscribe-Post", "Feedback-ID",
}

// Message is a message to queue: the RFC 5322 text, unsigned, and its
// recipients. PoolID zero means the default pool.
type Message struct {
	Raw    []byte
	To     []string
	PoolID pgtype.UUID
	Origin Origin
	// First makes the rows due at the Unix epoch, so the claim of their
	// pool takes them before every other due row, as a test send asks;
	// they keep the instance's rate and the pauses. Other rows are due at
	// the database's now().
	First  bool
	Within func(ctx context.Context, tx pgx.Tx, queued []Queued) error
}

// Origin is the type and id of what handed a message over, recorded on
// each recipient's message; Within runs in the transaction that queues
// the rows.
type Origin struct {
	Type, ID string
	// MessagesPerHour, when positive, is the most recipients the source
	// may queue in any hour.
	MessagesPerHour int
}

// SourceLimitError means the recipients would take the source past its
// hourly limit; nothing was queued.
type SourceLimitError struct {
	Limit, Sent, Asked int
	// RetryAfter is when the next UTC hour starts.
	RetryAfter time.Duration
}

func (e *SourceLimitError) Error() string {
	return fmt.Sprintf("the source may send %d messages an hour; it sent %d in this UTC hour and asked for %d more", e.Limit, e.Sent, e.Asked)
}

// Queued is one recipient's row in the queue.
type Queued struct {
	// ID is the queue row, the provider message id of the message.
	ID string
	// MessageID is the message, as GET /v1/messages/{id} takes it.
	MessageID           string
	Recipient, MailFrom string
}

// Enqueuer queues messages.
type Enqueuer struct {
	Pool    *pgxpool.Pool
	Secrets *secrets.Box
	// Tracking checks that the tracked links of the domains with tracking
	// on fit; nil queues every message untracked.
	Tracking *links.Keys
	Now      func() time.Time
	Log      *slog.Logger
}

// Enqueue queues m for each recipient: the message once in mta_bodies,
// and one row per recipient naming it, each with the envelope sender
// b+<row id>@bounce.<domain>, so a bounce names its row. The From domain
// (or the closest parent domain the instance sends from) must have a
// DKIM key; each message is signed with it when a delivery node claims
// the row, after its links are rewritten when the body tracks (see
// links).
// Each row's accepted event is stored in the same transaction, so the
// message appears in Messages at once.
func (e *Enqueuer) Enqueue(ctx context.Context, m Message) ([]Queued, error) {
	if len(m.Raw) > MaxSize {
		return nil, ErrTooLarge
	}
	if bareCR(m.Raw) {
		return nil, ErrBareCR
	}
	if len(m.To) == 0 {
		return nil, ErrNoRecipient
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(m.Raw))
	if err != nil {
		return nil, fmt.Errorf("queue: read message: %w", err)
	}
	from, err := parsed.Header.AddressList("From")
	if err != nil || len(from) != 1 {
		return nil, ErrFrom
	}
	_, fromDomain, _ := strings.Cut(strings.ToLower(from[0].Address), "@")
	recipients := make([]string, 0, len(m.To))
	for _, to := range m.To {
		a, err := mail.ParseAddress(to)
		if err != nil || !strings.Contains(a.Address, "@") {
			return nil, ErrRecipient
		}
		recipients = append(recipients, strings.ToLower(a.Address))
	}

	q := store.New(e.Pool)
	domain, err := q.DomainForSending(ctx, Parents(fromDomain))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnknownDomain
	}
	if err != nil {
		return nil, fmt.Errorf("queue: sending domain: %w", err)
	}
	if _, err := domains.PrivateKey(e.Secrets, domain); err != nil {
		return nil, fmt.Errorf("queue: key of %s: %w", domain.Name, err)
	}
	now := e.Now()
	ids := make([]uuid.UUID, len(recipients))
	for i := range ids {
		ids[i] = partitions.NewUUIDv7(now)
	}
	body := store.InsertMTABodyParams{ID: pgtype.UUID{Bytes: uuid.New(), Valid: true}, Raw: m.Raw}
	if err := e.track(ctx, q, domain, m, ids[0], &body); err != nil {
		return nil, err
	}
	poolID := m.PoolID
	if !poolID.Valid {
		def, err := q.GetDefaultIPPool(ctx)
		if err != nil {
			return nil, fmt.Errorf("queue: default pool: %w", err)
		}
		poolID = def.ID
	}

	subject := parsed.Header.Get("Subject")
	if dec, err := new(mime.WordDecoder).DecodeHeader(subject); err == nil {
		subject = dec
	}
	headers := headerList(m.Raw)
	hour, err := takeHourly(ctx, q, m.Origin, len(recipients), now)
	if err != nil {
		return nil, err
	}
	var out []Queued
	err = pgx.BeginFunc(ctx, e.Pool, func(tx pgx.Tx) error {
		out = out[:0]
		tq := store.New(tx)
		conn, err := localConnection(ctx, tq)
		if err != nil {
			return fmt.Errorf("queue: local connection: %w", err)
		}
		if err := tq.InsertMTABody(ctx, body); err != nil {
			return fmt.Errorf("queue: store the body: %w", err)
		}
		for i, rcpt := range recipients {
			id := ids[i]
			envelope := "b+" + id.String() + "@bounce." + domain.Name
			_, rcptDomain, _ := strings.Cut(rcpt, "@")
			mailbox := delivery.MailboxOf(rcpt).ID
			if _, err := tq.InsertMTAQueue(ctx, store.InsertMTAQueueParams{
				ID: pgtype.UUID{Bytes: id, Valid: true}, Recipient: rcpt, RecipientDomain: rcptDomain, Mailbox: mailbox,
				Destination: Provider(mailbox, rcptDomain), MailFrom: envelope, SendingDomain: domain.Name, PoolID: poolID, BodyID: body.ID,
				First: m.First,
			}); err != nil {
				return fmt.Errorf("queue: queue: %w", err)
			}
			if _, err := ingest.StoreIn(ctx, tx, delivery.Event{
				Key: "accepted:" + id.String(), Source: Source, ConnectionID: conn.String(), At: now,
				ProviderMessageID: id.String(), MessageID: id.String(), Recipient: rcpt, Type: delivery.TypeAccepted,
				Identity: domain.Name,
				Mail:     delivery.Mail{From: envelope, Subject: subject, HeaderMessageID: parsed.Header.Get("Message-ID"), SentAt: now, Headers: headers},
				Origin:   delivery.Origin{SourceType: m.Origin.Type, SourceID: m.Origin.ID, Pool: poolID.String()},
			}); err != nil {
				return err
			}
			out = append(out, Queued{ID: id.String(), MessageID: id.String(), Recipient: rcpt, MailFrom: envelope})
		}
		if m.Within != nil {
			return m.Within(ctx, tx, out)
		}
		return nil
	})
	if err != nil {
		hour.give(context.WithoutCancel(ctx), q, e.Log)
		return nil, err
	}
	if m.Origin.Type != "" {
		if terr := q.TouchPoolSource(ctx, store.TouchPoolSourceParams{
			PoolID: poolID, SourceType: m.Origin.Type, SourceID: m.Origin.ID, At: pgtype.Timestamptz{Time: now, Valid: true},
		}); terr != nil && e.Log != nil {
			e.Log.WarnContext(ctx, "pool source not recorded", "pool", poolID.String(), "source", m.Origin.ID, "error", terr)
		}
	}
	return out, nil
}

// hourTaken is what takeHourly counted against a source's hour, given
// back when the rows are not queued.
type hourTaken struct {
	params store.ReturnSourceHourParams
	taken  bool
}

func (h hourTaken) give(ctx context.Context, q *store.Queries, log *slog.Logger) {
	if !h.taken {
		return
	}
	if err := q.ReturnSourceHour(ctx, h.params); err != nil && log != nil {
		log.WarnContext(ctx, "hourly count not given back", "source", h.params.SourceID, "error", err)
	}
}

// takeHourly adds n recipients to the source's count of the current UTC
// hour, one row per source and hour updated in a single statement, and
// refuses them when they would take it past its hourly limit. A source
// without a limit is counted too, for the sending limits it shows.
func takeHourly(ctx context.Context, q *store.Queries, o Origin, n int, now time.Time) (hourTaken, error) {
	if o.Type == "" {
		return hourTaken{}, nil
	}
	limit := o.MessagesPerHour
	if limit <= 0 {
		limit = math.MaxInt32
	}
	hour := now.UTC().Truncate(time.Hour)
	at := pgtype.Timestamptz{Time: hour, Valid: true}
	refuse := func(sent int) error {
		return &SourceLimitError{Limit: o.MessagesPerHour, Sent: sent, Asked: n, RetryAfter: max(hour.Add(time.Hour).Sub(now), time.Second)}
	}
	if n > limit {
		sent, err := q.GetSourceHour(ctx, store.GetSourceHourParams{SourceType: o.Type, SourceID: o.ID, Hour: at})
		if err != nil {
			return hourTaken{}, fmt.Errorf("queue: count the source's messages: %w", err)
		}
		return hourTaken{}, refuse(int(sent))
	}
	_, err := q.TakeSourceHour(ctx, store.TakeSourceHourParams{SourceType: o.Type, SourceID: o.ID, Hour: at, N: int32(n), Max: int32(limit)}) //nolint:gosec // G115: bounded by the limit
	if errors.Is(err, pgx.ErrNoRows) {
		sent, gerr := q.GetSourceHour(ctx, store.GetSourceHourParams{SourceType: o.Type, SourceID: o.ID, Hour: at})
		if gerr != nil {
			return hourTaken{}, fmt.Errorf("queue: count the source's messages: %w", gerr)
		}
		return hourTaken{}, refuse(int(sent))
	}
	if err != nil {
		return hourTaken{}, fmt.Errorf("queue: count the source's messages: %w", err)
	}
	return hourTaken{params: store.ReturnSourceHourParams{SourceType: o.Type, SourceID: o.ID, Hour: at, N: int32(n)}, taken: true}, nil //nolint:gosec // G115: bounded by the limit
}

// Parents lists name and each parent domain with at least two labels:
// news.example.com, example.com.
func Parents(name string) []string {
	labels := strings.Split(name, ".")
	var out []string
	for i := 0; i+2 <= len(labels); i++ {
		out = append(out, strings.Join(labels[i:], "."))
	}
	return out
}

// headerList returns the header fields of raw in order, each unfolded.
func headerList(raw []byte) []delivery.Header {
	head, _, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
	var out []delivery.Header
	for _, line := range strings.Split(string(head), "\r\n") {
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && len(out) > 0 {
			out[len(out)-1].Value += " " + strings.TrimSpace(line)
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if ok {
			out = append(out, delivery.Header{Name: name, Value: strings.TrimSpace(value)})
		}
	}
	return out
}

// localConnection returns the id of the afluem connection, creating it on
// first use. When another transaction creates it at the same time, the
// insert waits for that one and the statement's snapshot still misses the
// row, so a second statement reads it.
func localConnection(ctx context.Context, q *store.Queries) (pgtype.UUID, error) {
	id, err := q.EnsureLocalConnection(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		id, err = q.EnsureLocalConnection(ctx)
	}
	return id, err
}

// TrackedOrigin is the origin whose mail open and click tracking applies
// to: what an API key hands in over the API or SMTP. Test sends, sign-up
// codes and reports stay untracked.
const TrackedOrigin = "api_key"

// track sets body to track opens or clicks when they apply: the domain
// has tracking on and its tracking CNAME verified (else the links would
// point at a host that does not resolve), the origin is TrackedOrigin,
// and the message has an HTML part to rewrite. It rewrites the message
// once, for the first recipient, to refuse it when the rewrite fails or
// passes MaxSize: the tokens have the same length for every recipient,
// so the delivery node's rewrite for each has the same size.
func (e *Enqueuer) track(ctx context.Context, q *store.Queries, d store.Domain, m Message, first uuid.UUID, body *store.InsertMTABodyParams) error {
	if e.Tracking == nil || m.Origin.Type != TrackedOrigin || !domains.Tracking(d) {
		return nil
	}
	ok, err := q.DomainTrackingVerified(ctx, d.ID)
	if err != nil {
		return fmt.Errorf("queue: tracking of %s: %w", d.Name, err)
	}
	if !ok {
		return nil
	}
	host := domains.TrackingHost(d)
	l := links.Set{Keys: e.Tracking, Host: host, QueueID: first, Opens: d.OpenTracking, Clicks: d.ClickTracking, Unsubscribe: links.UnsubscribeURLs(m.Raw)}
	raw, changed, err := links.Rewrite(m.Raw, l.HTML)
	if err != nil {
		return fmt.Errorf("queue: track the links: %w", err)
	}
	if !changed {
		return nil
	}
	if len(raw) > MaxSize {
		return ErrTooLarge
	}
	body.TrackHost, body.TrackOpens, body.TrackClicks = &host, d.OpenTracking, d.ClickTracking
	return nil
}
