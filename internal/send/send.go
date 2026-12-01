// Package send turns an approved snapshot into mail: Enqueue writes one
// outbox row per recipient in the caller's transaction, Builder renders a
// row into an RFC 5322 message, and Dispatcher, in the worker role, hands
// due rows to the transport of their connection and records what the
// provider answered.
//
// The outbox keeps one copy of the subject, HTML and text per send and
// only the merge values of each recipient, and renders each message when
// it is dispatched: a 100 KB newsletter to 100,000 people stays one
// 100 KB row plus 100,000 rows of a few hundred bytes.
package send

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	_ "time/tzdata" // local-time sends need every zone, whatever the image ships

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
)

// Outbox states.
const (
	StateQueued   = "queued"
	StateSending  = "sending"
	StateAccepted = "accepted"
	StateFailed   = "failed"
	StateRetry    = "retry"
)

// Send is one approved snapshot of a newsletter, a journey email or a
// test: the version a person approved, rendered once.
type Send struct {
	// Key identifies the send for idempotency, such as
	// "newsletter:<id>:v<version>"; enqueueing the same key again adds
	// only the recipients it does not hold yet.
	Key string
	// ConnectionID is the provider connection, in send mode, it goes out
	// through.
	ConnectionID string
	// Version is the approved version.
	Version int
	Subject string
	HTML    string
	Text    string
	// From is the From address, with an optional display name.
	From    string
	ReplyTo string
	// Topic is the topic the recipients subscribed to, or "".
	Topic string
	// ScheduledAt is when it goes out; the zero time means now.
	ScheduledAt time.Time
	// LocalTime makes the clock time of ScheduledAt, read in UTC, a clock
	// time in each recipient's TimeZone; a recipient without one gets it
	// in UTC.
	LocalTime bool
	// Steps spreads recipients marked New over time.
	Steps Steps
}

// Steps sends new contacts in steps: Size of them at ScheduledAt, the
// next Size one Interval later, and so on. The zero Steps sends every new
// contact at once.
type Steps struct {
	Size     int
	Interval time.Duration
}

// Recipient is one person a send goes to.
type Recipient struct {
	Address string
	// Fields are the merge values, such as "first_name"; the message
	// replaces {first_name} with its value.
	Fields map[string]string
	// TimeZone is an IANA name, used when the send is in local time.
	TimeZone string
	// New marks a contact added since the last send, sent in Steps.
	New bool
	// UnsubscribeURL is the https URL of the one-click unsubscribe; it
	// also fills the {unsubscribe_url} merge field.
	UnsubscribeURL string
	// Headers are extra header fields for this recipient.
	Headers map[string]string
}

// Result is what Enqueue did.
type Result struct {
	SendID string
	// Queued counts the outbox rows added.
	Queued int
	// Suppressed counts the addresses left out because an active
	// suppression holds them.
	Suppressed int
	// Duplicates counts the addresses the send already held.
	Duplicates int
}

// ErrInvalid wraps every error about the arguments of Enqueue.
var ErrInvalid = errors.New("send: invalid")

// ErrKeyReused is returned when a send key already names a send with
// another connection or version.
var ErrKeyReused = errors.New("send: key already used by another send")

type recipientRow struct {
	Recipient      string            `json:"recipient"`
	Merge          map[string]string `json:"merge"`
	UnsubscribeURL string            `json:"unsubscribe_url"`
	Headers        map[string]string `json:"headers"`
	NextAttemptAt  time.Time         `json:"next_attempt_at"`
}

// Enqueue stores s and one outbox row per recipient in tx, which the
// caller commits; the approve endpoint calls it in the transaction that
// records the approval. Addresses are lowercased and deduplicated, and an
// address an active suppression holds is left out in the same
// transaction. Enqueue is idempotent: the same Key and recipients add
// nothing the second time.
func Enqueue(ctx context.Context, tx pgx.Tx, s Send, recipients []Recipient) (Result, error) {
	return enqueue(ctx, tx, s, recipients, time.Now())
}

func enqueue(ctx context.Context, tx pgx.Tx, s Send, recipients []Recipient, now time.Time) (Result, error) {
	if err := s.validate(); err != nil {
		return Result{}, err
	}
	var conn pgtype.UUID
	if err := conn.Scan(s.ConnectionID); err != nil {
		return Result{}, fmt.Errorf("%w: connection id: %w", ErrInvalid, err)
	}
	rows, addresses, err := plan(s, recipients, now)
	if err != nil {
		return Result{}, err
	}

	q := store.New(tx)
	id, err := q.InsertSend(ctx, store.InsertSendParams{
		Key:          s.Key,
		ConnectionID: conn,
		Version:      int32(s.Version), //nolint:gosec // G115: validate bounds Version
		Subject:      s.Subject,
		Html:         s.HTML,
		Text:         s.Text,
		FromAddress:  s.From,
		ReplyTo:      optional(s.ReplyTo),
		Topic:        optional(s.Topic),
		ScheduledAt:  pgtype.Timestamptz{Time: s.ScheduledAt, Valid: !s.ScheduledAt.IsZero()},
		LocalTime:    s.LocalTime,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		existing, gerr := q.GetSendByKey(ctx, s.Key)
		if gerr != nil {
			return Result{}, fmt.Errorf("send: read send %q: %w", s.Key, gerr)
		}
		if existing.ConnectionID != conn || int(existing.Version) != s.Version {
			return Result{}, ErrKeyReused
		}
		id, err = existing.ID, nil
	}
	if err != nil {
		return Result{}, fmt.Errorf("send: insert send: %w", err)
	}

	suppressed, err := q.CountSuppressed(ctx, store.CountSuppressedParams{Addresses: addresses, Tenants: suppressions.Tenants, Topic: optional(s.Topic)})
	if err != nil {
		return Result{}, fmt.Errorf("send: count suppressed: %w", err)
	}
	payload, err := json.Marshal(rows)
	if err != nil {
		return Result{}, fmt.Errorf("send: encode recipients: %w", err)
	}
	queued, err := q.EnqueueRecipients(ctx, store.EnqueueRecipientsParams{ConnectionID: conn, SendID: id, Recipients: payload, Tenants: suppressions.Tenants})
	if err != nil {
		return Result{}, fmt.Errorf("send: enqueue: %w", err)
	}
	return Result{
		SendID:     id.String(),
		Queued:     len(queued),
		Suppressed: int(suppressed),
		Duplicates: max(0, len(rows)-int(suppressed)-len(queued)),
	}, nil
}

func (s Send) validate() error {
	var errs []error
	if s.Key == "" {
		errs = append(errs, errors.New("key is empty"))
	}
	if s.Version <= 0 || s.Version > 1<<30 {
		errs = append(errs, errors.New("version is not a positive number"))
	}
	if strings.TrimSpace(s.Subject) == "" {
		errs = append(errs, errors.New("subject is empty"))
	}
	if s.HTML == "" || s.Text == "" {
		errs = append(errs, errors.New("a send needs both the HTML and the plain text"))
	}
	if _, err := mail.ParseAddress(s.From); err != nil {
		errs = append(errs, errors.New("from is not an address"))
	}
	if s.ReplyTo != "" {
		if _, err := mail.ParseAddress(s.ReplyTo); err != nil {
			errs = append(errs, errors.New("reply-to is not an address"))
		}
	}
	if s.Steps.Size < 0 || s.Steps.Interval < 0 || (s.Steps.Size > 0) != (s.Steps.Interval > 0) {
		errs = append(errs, errors.New("steps need both a size and an interval"))
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %w", ErrInvalid, errors.Join(errs...))
	}
	return nil
}

// plan normalizes and deduplicates the recipients and computes when each
// is due.
func plan(s Send, recipients []Recipient, now time.Time) ([]recipientRow, []string, error) {
	rows := make([]recipientRow, 0, len(recipients))
	addresses := make([]string, 0, len(recipients))
	seen := make(map[string]bool, len(recipients))
	newCount := 0
	for _, r := range recipients {
		a, err := mail.ParseAddress(r.Address)
		if err != nil || a.Name != "" || strings.ContainsAny(a.Address, "\r\n") {
			return nil, nil, fmt.Errorf("%w: recipient %q is not a bare address", ErrInvalid, r.Address)
		}
		addr := strings.ToLower(a.Address)
		if seen[addr] {
			continue
		}
		seen[addr] = true
		if r.UnsubscribeURL != "" && !strings.HasPrefix(r.UnsubscribeURL, "https://") {
			return nil, nil, fmt.Errorf("%w: the unsubscribe URL of %s is not https", ErrInvalid, addr)
		}
		at := DueAt(s, r.TimeZone, now)
		if r.New && s.Steps.Size > 0 {
			at = at.Add(time.Duration(newCount/s.Steps.Size) * s.Steps.Interval)
			newCount++
		}
		rows = append(rows, recipientRow{
			Recipient:      addr,
			Merge:          nonNil(r.Fields),
			UnsubscribeURL: r.UnsubscribeURL,
			Headers:        nonNil(r.Headers),
			NextAttemptAt:  at.UTC(),
		})
		addresses = append(addresses, addr)
	}
	return rows, addresses, nil
}

// DueAt returns when a recipient in timeZone is due: s.ScheduledAt, or,
// for a send in local time, the clock time of s.ScheduledAt (read in UTC)
// in timeZone, or in UTC when timeZone is empty or unknown. A time before
// now is now.
func DueAt(s Send, timeZone string, now time.Time) time.Time {
	at := s.ScheduledAt
	if at.IsZero() {
		return now
	}
	if s.LocalTime {
		loc := time.UTC
		if timeZone != "" {
			if l, err := time.LoadLocation(timeZone); err == nil {
				loc = l
			}
		}
		u := at.UTC()
		at = time.Date(u.Year(), u.Month(), u.Day(), u.Hour(), u.Minute(), u.Second(), 0, loc)
	}
	if at.Before(now) {
		return now
	}
	return at
}

func nonNil(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
