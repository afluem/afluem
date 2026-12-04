// Package mta is the instance's own mail transfer agent: it queues
// signed messages per recipient and delivers them to each recipient
// domain's MX from the addresses of a pool. Its events go through the
// same ingest path as a provider's, under the local connection.
package mta

import (
	"bytes"
	"context"
	"crypto"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/mail"
	"strings"
	"time"

	"github.com/emersion/go-msgauth/dkim"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

// Source names the events of the instance's own MTA.
const Source = "afluem"

// MaxSize is the largest message the queue takes, header and body.
const MaxSize = 10 << 20

// Errors of Enqueue.
var (
	ErrFrom          = errors.New("mta: the message needs one From address")
	ErrUnknownDomain = errors.New("mta: the From domain is not a sending domain of this instance; add it on Domains")
	ErrRecipient     = errors.New("mta: a recipient is not an email address")
	ErrNoRecipient   = errors.New("mta: the message needs a recipient")
	ErrTooLarge      = errors.New("mta: the message is larger than 10 MiB")
	ErrBareCR        = errors.New("mta: the message holds a carriage return without a line feed after it; end lines with CRLF or LF")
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
	// RetryAfter is when the oldest message of the hour leaves it.
	RetryAfter time.Duration
}

func (e *SourceLimitError) Error() string {
	return fmt.Sprintf("the source may send %d messages an hour; it sent %d in the last hour and asked for %d more", e.Limit, e.Sent, e.Asked)
}

// Queued is one recipient's row in the queue.
type Queued struct {
	// ID is the queue row, the provider message id of the message.
	ID string
	// MessageID is the message, as GET /v1/messages/{id} takes it.
	MessageID           string
	Recipient, MailFrom string
}

// Enqueuer signs and queues messages.
type Enqueuer struct {
	Pool    *pgxpool.Pool
	Secrets *secrets.Box
	Now     func() time.Time
	Log     *slog.Logger
}

// Enqueue signs m with the DKIM key of its From domain (or the closest
// parent domain the instance sends from) and queues one row per
// recipient, each with the envelope sender b+<row id>@bounce.<domain>, so
// a bounce names its row. Each row's accepted event is stored in the same
// transaction, so the message appears in Messages at once.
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
		return nil, fmt.Errorf("mta: read message: %w", err)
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
		return nil, fmt.Errorf("mta: sending domain: %w", err)
	}
	key, err := domains.PrivateKey(e.Secrets, domain)
	if err != nil {
		return nil, fmt.Errorf("mta: key of %s: %w", domain.Name, err)
	}
	var signed bytes.Buffer
	if err := dkim.Sign(&signed, bytes.NewReader(m.Raw), &dkim.SignOptions{
		Domain: domain.Name, Selector: domain.DkimSelector, Signer: key, Hash: crypto.SHA256,
		HeaderCanonicalization: dkim.CanonicalizationRelaxed, BodyCanonicalization: dkim.CanonicalizationRelaxed,
		HeaderKeys: signedHeaders,
	}); err != nil {
		return nil, fmt.Errorf("mta: sign: %w", err)
	}
	poolID := m.PoolID
	if !poolID.Valid {
		def, err := q.GetDefaultIPPool(ctx)
		if err != nil {
			return nil, fmt.Errorf("mta: default pool: %w", err)
		}
		poolID = def.ID
	}

	now := e.Now()
	subject := parsed.Header.Get("Subject")
	if dec, err := new(mime.WordDecoder).DecodeHeader(subject); err == nil {
		subject = dec
	}
	headers := headerList(m.Raw)
	var out []Queued
	err = pgx.BeginFunc(ctx, e.Pool, func(tx pgx.Tx) error {
		tq := store.New(tx)
		if err := checkHourly(ctx, tx, tq, m.Origin, len(recipients), now); err != nil {
			return err
		}
		conn, err := localConnection(ctx, tq)
		if err != nil {
			return fmt.Errorf("mta: local connection: %w", err)
		}
		for _, rcpt := range recipients {
			id := uuid.New()
			envelope := "b+" + id.String() + "@bounce." + domain.Name
			_, rcptDomain, _ := strings.Cut(rcpt, "@")
			if _, err := tq.InsertMTAQueue(ctx, store.InsertMTAQueueParams{
				ID: pgtype.UUID{Bytes: id, Valid: true}, Recipient: rcpt, RecipientDomain: rcptDomain, Mailbox: delivery.MailboxOf(rcpt).ID,
				MailFrom: envelope, SendingDomain: domain.Name, PoolID: poolID, Raw: signed.Bytes(), At: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return fmt.Errorf("mta: queue: %w", err)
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
			origin := store.SetMessageOriginParams{ConnectionID: conn, ProviderMessageID: id.String(), IpPoolID: poolID}
			if m.Origin.Type != "" {
				origin.SourceType, origin.SourceID = &m.Origin.Type, &m.Origin.ID
			}
			message, err := tq.SetMessageOrigin(ctx, origin)
			if err != nil {
				return fmt.Errorf("mta: origin: %w", err)
			}
			if m.Origin.Type != "" {
				if err := rollups.AddSource(ctx, tq, now, m.Origin.Type, m.Origin.ID, rollups.Counts{Sent: 1}); err != nil {
					return fmt.Errorf("mta: %w", err)
				}
			}
			out = append(out, Queued{ID: id.String(), MessageID: message.String(), Recipient: rcpt, MailFrom: envelope})
		}
		if m.Within != nil {
			return m.Within(ctx, tx, out)
		}
		return nil
	})
	if err == nil && m.Origin.Type != "" {
		if terr := q.TouchPoolSource(ctx, store.TouchPoolSourceParams{
			PoolID: poolID, SourceType: m.Origin.Type, SourceID: m.Origin.ID, At: pgtype.Timestamptz{Time: now, Valid: true},
		}); terr != nil && e.Log != nil {
			e.Log.WarnContext(ctx, "pool source not recorded", "pool", poolID.String(), "source", m.Origin.ID, "error", terr)
		}
	}
	return out, err
}

// checkHourly holds the source's lock until the transaction ends, so
// concurrent requests count each other, and refuses n recipients that
// would take it past its hourly limit.
func checkHourly(ctx context.Context, tx pgx.Tx, q *store.Queries, o Origin, n int, now time.Time) error {
	if o.MessagesPerHour <= 0 || o.Type == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "source:"+o.Type+":"+o.ID); err != nil {
		return fmt.Errorf("mta: lock the source: %w", err)
	}
	sent, err := q.SourceSendsSince(ctx, store.SourceSendsSinceParams{
		SourceType: &o.Type, SourceID: &o.ID, Since: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true},
	})
	if err != nil {
		return fmt.Errorf("mta: count the source's messages: %w", err)
	}
	if int(sent.Sent)+n <= o.MessagesPerHour {
		return nil
	}
	wait := time.Hour
	if sent.Oldest.Valid {
		wait = max(sent.Oldest.Time.Add(time.Hour).Sub(now), time.Second)
	}
	return &SourceLimitError{Limit: o.MessagesPerHour, Sent: int(sent.Sent), Asked: n, RetryAfter: wait}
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
