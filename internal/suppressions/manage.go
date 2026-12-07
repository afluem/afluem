package suppressions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/afluem/suppression"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
)

var (
	// ErrNotSuppressed means no active record holds the address.
	ErrNotSuppressed = errors.New("suppressions: the address is not suppressed")
	// ErrNoRecord means no active record holds the address on the topic.
	ErrNoRecord = errors.New("suppressions: no active record for the address on the topic")
	// ErrAlreadySuppressed means an active record holds the address on
	// the topic.
	ErrAlreadySuppressed = errors.New("suppressions: the address already has a record on this topic")
	// ErrInvalid means the topic or the note is not one a record takes.
	ErrInvalid = errors.New("suppressions: topic must be *, *marketing or a topic name, and the note printable text")
)

// Active is an active record with the message that caused it, if any.
type Active struct {
	suppression.Record
	MessageID pgtype.UUID
}

// Page is a page of the active records that match a search, with how
// many match in all and by reason, whatever the reason filter.
type Page struct {
	Total    int
	Records  []Active
	ByReason map[string]int
}

// List answers limit active records from offset, the most recent first,
// whose address contains search, of one of reasons (any when empty).
func List(ctx context.Context, db store.DBTX, search string, reasons []string, offset, limit int) (Page, error) {
	q := store.New(db)
	search = strings.TrimSpace(search)
	total, err := q.CountActiveSuppressionRecords(ctx, store.CountActiveSuppressionRecordsParams{Tenants: Tenants, Q: search, Reasons: reasons})
	if err != nil {
		return Page{}, fmt.Errorf("suppressions: count: %w", err)
	}
	rows, err := q.ListActiveSuppressionRecords(ctx, store.ListActiveSuppressionRecordsParams{
		Tenants: Tenants, Q: search, Reasons: reasons,
		RowLimit: int32(limit), RowOffset: int32(min(offset, int(total))), //nolint:gosec // G115: callers page at most 100 rows and offset at most the count
	})
	if err != nil {
		return Page{}, fmt.Errorf("suppressions: list: %w", err)
	}
	counts, err := q.CountActiveSuppressionRecordsByReason(ctx, store.CountActiveSuppressionRecordsByReasonParams{Tenants: Tenants, Q: search})
	if err != nil {
		return Page{}, fmt.Errorf("suppressions: count by reason: %w", err)
	}
	out := Page{Total: int(total), Records: make([]Active, 0, len(rows)), ByReason: map[string]int{}}
	for _, r := range rows {
		out.Records = append(out.Records, Active{Record: RecordOf(r), MessageID: r.MessageID})
	}
	for _, r := range counts {
		out.ByReason[r.Reason] = int(r.Records)
	}
	return out, nil
}

// Lookup is an address's active records and whether a transactional and
// a marketing message to it would be sent now.
type Lookup struct {
	Records                  []Active
	Transactional, Marketing suppression.Status
}

// Get answers the active records of recipient, normalized, at now.
func Get(ctx context.Context, db store.DBTX, recipient string, now time.Time) (Lookup, error) {
	rows, err := store.New(db).FindSuppressionRecords(ctx, store.FindSuppressionRecordsParams{Recipient: recipient, Tenants: []string{Tenant}})
	if err != nil {
		return Lookup{}, fmt.Errorf("suppressions: get: %w", err)
	}
	if len(rows) == 0 {
		return Lookup{}, ErrNotSuppressed
	}
	out := Lookup{Records: []Active{}}
	for _, row := range rows {
		if r := RecordOf(row); r.Active(now) {
			out.Records = append(out.Records, Active{Record: r, MessageID: row.MessageID})
		}
	}
	list := New(db)
	transactional, err := list.Check(ctx, suppression.Request{Tenant: Tenant, Recipient: recipient, Transactional: true})
	if err != nil {
		return Lookup{}, fmt.Errorf("suppressions: check transactional: %w", err)
	}
	marketing, err := list.Check(ctx, suppression.Request{Tenant: Tenant, Recipient: recipient})
	if err != nil {
		return Lookup{}, fmt.Errorf("suppressions: check marketing: %w", err)
	}
	out.Transactional, out.Marketing = transactional.Status, marketing.Status
	return out, nil
}

// Add adds a manual record for recipient, normalized, on topic (all mail
// when empty), unless an active record holds that address and topic.
func Add(ctx context.Context, db store.DBTX, recipient, topic, note string, now time.Time) (suppression.Record, error) {
	if topic = strings.TrimSpace(topic); topic == "" {
		topic = suppression.AllMail
	}
	list := New(db)
	all, err := list.Records(ctx, Tenant, recipient)
	if err != nil {
		return suppression.Record{}, fmt.Errorf("suppressions: add: %w", err)
	}
	for _, r := range all {
		if r.Topic == topic && r.Active(now) {
			return suppression.Record{}, ErrAlreadySuppressed
		}
	}
	r, err := list.Suppress(ctx, suppression.Record{
		Tenant: Tenant, Recipient: recipient, Topic: topic, Reason: suppression.ReasonManual, Source: strings.TrimSpace(note),
	})
	if errors.Is(err, suppression.ErrInvalidRecord) || errors.Is(err, suppression.ErrInvalidScope) {
		return suppression.Record{}, ErrInvalid
	}
	if err != nil {
		return suppression.Record{}, fmt.Errorf("suppressions: add: %w", err)
	}
	return r, nil
}

// Remove revokes the active records of recipient, normalized, on topic.
// The records stay as evidence, so a replayed event older than the
// removal does not suppress the address again.
func Remove(ctx context.Context, db store.DBTX, recipient, topic string, now time.Time) error {
	list := New(db)
	all, err := list.Records(ctx, Tenant, recipient)
	if err != nil {
		return fmt.Errorf("suppressions: remove: %w", err)
	}
	removed := 0
	for _, r := range all {
		if r.Topic != topic || !r.Active(now) {
			continue
		}
		if _, err := list.Revoke(ctx, r.Key()); err != nil {
			return fmt.Errorf("suppressions: remove: %w", err)
		}
		removed++
	}
	if removed == 0 {
		return ErrNoRecord
	}
	return nil
}
