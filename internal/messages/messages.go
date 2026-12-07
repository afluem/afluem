// Package messages reads the stored messages of the instance: lists that
// match a search and filters, and one message with its SMTP sessions and
// engagement, for /v1/messages and the MCP tools over them.
package messages

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
)

// CountCap is the limit up to which a list and a position in it are
// counted; past it a count only says there are more.
const CountCap = 10_000

// MaxEngagementEvents is how many opens and clicks a message answers.
const MaxEngagementEvents = 50

// ErrNotFound means no stored message has the id.
var ErrNotFound = errors.New("messages: no such message")

// Filter is one list of messages: created in [From, To), in one of
// States, to one of Mailboxes, of one of SendingDomains, from one of
// Sources, of one of Pools and engaged as one of Engaged (an empty list
// selects any), whose recipient, sender, subject or id matches Term. None
// selects no message. OldestFirst orders the list by creation, oldest
// first, instead of newest first.
type Filter struct {
	From, To                                                   time.Time
	States, Mailboxes, SendingDomains, Sources, Pools, Engaged []string
	Term                                                       string
	OldestFirst                                                bool
	None                                                       bool
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

type args struct {
	from, to pgtype.Timestamptz
	f        Filter
	term     string
	prefix   string
	termID   pgtype.UUID
}

func argsOf(f Filter) args {
	a := args{from: store.Time(f.From), to: store.Time(f.To), f: f, term: strings.TrimSpace(f.Term)}
	for _, l := range []*[]string{&a.f.States, &a.f.Mailboxes, &a.f.SendingDomains, &a.f.Sources, &a.f.Pools, &a.f.Engaged} {
		if *l == nil {
			*l = []string{}
		}
	}
	if a.term != "" {
		a.prefix = likeEscaper.Replace(strings.ToLower(a.term)) + "%"
		if id, err := uuid.Parse(a.term); err == nil {
			a.termID = pgtype.UUID{Bytes: id, Valid: true}
		}
	}
	return a
}

// Count returns how many stored messages f holds, up to CountCap, and
// whether there are more.
func Count(ctx context.Context, db store.DBTX, f Filter) (int, bool, error) {
	if f.None {
		return 0, false, nil
	}
	a := argsOf(f)
	n, err := store.New(db).CountMessages(ctx, store.CountMessagesParams{
		RangeFrom: a.from, RangeTo: a.to, States: a.f.States, Mailboxes: a.f.Mailboxes, SendingDomains: a.f.SendingDomains, Term: a.term, TermPrefix: a.prefix, TermID: a.termID, Sources: a.f.Sources, Pools: a.f.Pools, Engaged: a.f.Engaged,
		Cap: CountCap + 1,
	})
	if err != nil {
		return 0, false, fmt.Errorf("messages: count: %w", err)
	}
	return min(int(n), CountCap), n > CountCap, nil
}

// Page returns up to limit messages of f from offset in its order, and
// whether more follow.
func Page(ctx context.Context, db store.DBTX, f Filter, offset, limit int) ([]store.ListMessagesNewestRow, bool, error) {
	if f.None {
		return nil, false, nil
	}
	a := argsOf(f)
	q := store.New(db)
	p := store.ListMessagesNewestParams{
		RangeFrom: a.from, RangeTo: a.to, States: a.f.States, Mailboxes: a.f.Mailboxes, SendingDomains: a.f.SendingDomains, Term: a.term, TermPrefix: a.prefix, TermID: a.termID, Sources: a.f.Sources, Pools: a.f.Pools, Engaged: a.f.Engaged,
		RowOffset: int32(offset), RowLimit: int32(limit + 1), //nolint:gosec // G115: limit is at most 100; offsets come from next_cursor
	}
	var rows []store.ListMessagesNewestRow
	var err error
	if f.OldestFirst {
		var oldest []store.ListMessagesOldestRow
		oldest, err = q.ListMessagesOldest(ctx, store.ListMessagesOldestParams(p))
		for _, r := range oldest {
			rows = append(rows, store.ListMessagesNewestRow(r))
		}
	} else {
		rows, err = q.ListMessagesNewest(ctx, p)
	}
	if err != nil {
		return nil, false, fmt.Errorf("messages: list: %w", err)
	}
	if len(rows) > limit {
		return rows[:limit], true, nil
	}
	return rows, false, nil
}

// Position is where a message sits in a list: how many messages come
// before it in the list's order, counted up to CountCap, and the one on
// each side (invalid at an end).
type Position struct {
	Before         int64
	Previous, Next pgtype.UUID
}

// Locate returns where the message id created at createdAt sits in f, or
// nil when it is not in it. The neighbors are found through the
// created_at index.
func Locate(ctx context.Context, db store.DBTX, f Filter, id pgtype.UUID, createdAt pgtype.Timestamptz) (*Position, error) {
	if f.None {
		return nil, nil
	}
	a := argsOf(f)
	q := store.New(db)
	in, err := q.MessageMatches(ctx, store.MessageMatchesParams{
		RangeFrom: a.from, RangeTo: a.to, States: a.f.States, Mailboxes: a.f.Mailboxes, SendingDomains: a.f.SendingDomains, Term: a.term, TermPrefix: a.prefix, TermID: a.termID, Sources: a.f.Sources, Pools: a.f.Pools, Engaged: a.f.Engaged, ID: id,
	})
	if err != nil {
		return nil, fmt.Errorf("messages: neighbors: %w", err)
	}
	if !in {
		return nil, nil
	}
	newer, err := q.NextNewerMessage(ctx, store.NextNewerMessageParams{
		RangeFrom: a.from, RangeTo: a.to, States: a.f.States, Mailboxes: a.f.Mailboxes, SendingDomains: a.f.SendingDomains, Term: a.term, TermPrefix: a.prefix, TermID: a.termID, Sources: a.f.Sources, Pools: a.f.Pools, Engaged: a.f.Engaged, CreatedAt: createdAt, ID: id,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("messages: neighbors: %w", err)
	}
	older, err := q.NextOlderMessage(ctx, store.NextOlderMessageParams{
		RangeFrom: a.from, RangeTo: a.to, States: a.f.States, Mailboxes: a.f.Mailboxes, SendingDomains: a.f.SendingDomains, Term: a.term, TermPrefix: a.prefix, TermID: a.termID, Sources: a.f.Sources, Pools: a.f.Pools, Engaged: a.f.Engaged, CreatedAt: createdAt, ID: id,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("messages: neighbors: %w", err)
	}
	var before int64
	if f.OldestFirst {
		before, err = q.CountMessagesOlder(ctx, store.CountMessagesOlderParams{
			RangeFrom: a.from, RangeTo: a.to, States: a.f.States, Mailboxes: a.f.Mailboxes, SendingDomains: a.f.SendingDomains, Term: a.term, TermPrefix: a.prefix, TermID: a.termID, Sources: a.f.Sources, Pools: a.f.Pools, Engaged: a.f.Engaged, CreatedAt: createdAt, ID: id, Cap: CountCap + 1,
		})
		newer, older = older, newer
	} else {
		before, err = q.CountMessagesNewer(ctx, store.CountMessagesNewerParams{
			RangeFrom: a.from, RangeTo: a.to, States: a.f.States, Mailboxes: a.f.Mailboxes, SendingDomains: a.f.SendingDomains, Term: a.term, TermPrefix: a.prefix, TermID: a.termID, Sources: a.f.Sources, Pools: a.f.Pools, Engaged: a.f.Engaged, CreatedAt: createdAt, ID: id, Cap: CountCap + 1,
		})
	}
	if err != nil {
		return nil, fmt.Errorf("messages: neighbors: %w", err)
	}
	return &Position{Before: before, Previous: newer, Next: older}, nil
}

// Engagement is the opens and clicks of a message, the latest events
// first.
type Engagement struct {
	store.MessageTrackingCountsRow
	Events []store.ListMessageTrackingEventsRow
}

// Message is one stored message with the SMTP sessions the instance
// opened for it, oldest first, and its engagement, nil when it has none.
type Message struct {
	store.GetMessageRowRow
	Sessions   []store.MtaSession
	Engagement *Engagement
}

// Get reads the message id.
func Get(ctx context.Context, db store.DBTX, id string) (Message, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return Message{}, ErrNotFound
	}
	q := store.New(db)
	r, err := q.GetMessageRow(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	if err != nil {
		return Message{}, fmt.Errorf("messages: get: %w", err)
	}
	out := Message{GetMessageRowRow: r}
	if out.Sessions, err = q.ListMTASessions(ctx, r.ID); err != nil {
		return Message{}, fmt.Errorf("messages: sessions: %w", err)
	}
	if !r.External {
		if out.Engagement, err = engagement(ctx, q, r.ProviderMessageID); err != nil {
			return Message{}, err
		}
	}
	return out, nil
}

// engagement answers the opens and clicks of the message in queue row
// queueID, nil when it has none.
func engagement(ctx context.Context, q *store.Queries, queueID string) (*Engagement, error) {
	var id pgtype.UUID
	if err := id.Scan(queueID); err != nil {
		return nil, nil
	}
	counts, err := q.MessageTrackingCounts(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("messages: engagement: %w", err)
	}
	if counts.Opens+counts.Clicks == 0 {
		return nil, nil
	}
	rows, err := q.ListMessageTrackingEvents(ctx, store.ListMessageTrackingEventsParams{QueueID: id, Max: MaxEngagementEvents})
	if err != nil {
		return nil, fmt.Errorf("messages: engagement: %w", err)
	}
	return &Engagement{MessageTrackingCountsRow: counts, Events: rows}, nil
}
