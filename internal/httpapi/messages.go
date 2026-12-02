package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/store"
)

var otherMailbox = DimensionValue{Id: delivery.OtherMailbox.ID, Label: delivery.OtherMailbox.Label}

func mailboxValue(id string) DimensionValue {
	for _, m := range delivery.Mailboxes {
		if m.ID == id {
			return DimensionValue{Id: m.ID, Label: m.Label}
		}
	}
	return otherMailbox
}

var bucketOf = map[StatsWindow]time.Duration{
	StatsWindowN1h:  5 * time.Minute,
	StatsWindowN24h: time.Hour,
	StatsWindowN7d:  6 * time.Hour,
}

var spanOf = map[StatsWindow]time.Duration{
	StatsWindowN1h:  time.Hour,
	StatsWindowN24h: 24 * time.Hour,
	StatsWindowN7d:  7 * 24 * time.Hour,
}

// bounds resolves a window to the buckets that end with the one holding
// now, or a fixed range to whole minutes.
func bounds(window *Window, start, end *time.Time, now time.Time) (StatsWindow, time.Time, time.Time) {
	if start != nil && end != nil {
		from := start.UTC().Truncate(time.Minute)
		to := end.UTC().Truncate(time.Minute)
		if to.Before(end.UTC()) {
			to = to.Add(time.Minute)
		}
		return StatsWindowN24h, from, to
	}
	w := StatsWindowN24h
	if window != nil {
		w = *window
	}
	to := now.UTC().Truncate(bucketOf[w]).Add(bucketOf[w])
	return w, to.Add(-spanOf[w]), to
}

// messageQuery is one list of messages: the arguments of
// messages_matching, the order, and none when a filter matches no stored
// message.
type messageQuery struct {
	window      StatsWindow
	from, to    time.Time
	states      []string
	mailboxes   []string
	domains     []string
	patterns    []string
	sources     []string
	pools       []string
	oldestFirst bool
	none        bool
}

type listParams struct {
	window                    *Window
	start, end                *time.Time
	q                         *string
	status                    *[]MessageStatus
	source, provider, sending *[]string
	ipPool, ip                *[]string
	newsletter, journey       *string
	sort                      *MessageSort
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func messageQueryOf(p listParams, now time.Time) (messageQuery, error) {
	for _, err := range []error{
		checkWindow(p.window),
		checkQ(p.q),
		checkFilterID("newsletter", p.newsletter),
		checkFilterID("journey", p.journey),
		checkRange(p.window, p.start, p.end),
		checkEnum(p.sort, msgSort),
		checkEnums(p.status, msgStatus),
	} {
		if err != nil {
			return messageQuery{}, err
		}
	}
	mq := messageQuery{states: []string{}, mailboxes: []string{}, domains: []string{}, patterns: []string{}, sources: []string{}, pools: []string{}}
	mq.window, mq.from, mq.to = bounds(p.window, p.start, p.end, now)
	mq.oldestFirst = p.sort != nil && *p.sort == MessageOrderCreatedAt
	if p.status != nil {
		for _, st := range *p.status {
			mq.states = append(mq.states, statesOf[st]...)
		}
	}
	if p.provider != nil {
		mq.mailboxes = append(mq.mailboxes, *p.provider...)
	}
	if p.sending != nil {
		for _, d := range *p.sending {
			mq.domains = append(mq.domains, strings.ToLower(d))
		}
	}
	if p.q != nil {
		for _, term := range strings.Fields(strings.ToLower(*p.q)) {
			mq.patterns = append(mq.patterns, "%"+likeEscaper.Replace(term)+"%")
		}
	}
	if p.source != nil {
		mq.sources = append(mq.sources, *p.source...)
	}
	if p.ipPool != nil {
		mq.pools = append(mq.pools, *p.ipPool...)
	}
	mq.none = nonEmpty(p.ip) || p.newsletter != nil || p.journey != nil
	return mq, nil
}

func nonEmpty(v *[]string) bool { return v != nil && len(*v) > 0 }

// countCap is the limit up to which a list and a position in it are
// counted; past it a count only says there are more.
const countCap = 10_000

// count returns how many stored messages the list holds, up to countCap,
// and whether there are more.
func (mq messageQuery) count(ctx context.Context, q *store.Queries) (int, bool, error) {
	if mq.none {
		return 0, false, nil
	}
	n, err := q.CountMessages(ctx, store.CountMessagesParams{
		RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns, Sources: mq.sources, Pools: mq.pools,
		Cap: countCap + 1,
	})
	if err != nil {
		return 0, false, fmt.Errorf("count messages: %w", err)
	}
	return min(int(n), countCap), n > countCap, nil
}

// page returns up to limit messages from offset in the list's order, and
// whether more follow.
func (mq messageQuery) page(ctx context.Context, q *store.Queries, offset, limit int) ([]store.ListMessagesNewestRow, bool, error) {
	if mq.none {
		return nil, false, nil
	}
	args := store.ListMessagesNewestParams{
		RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns, Sources: mq.sources, Pools: mq.pools,
		RowOffset: int32(offset), RowLimit: int32(limit + 1), //nolint:gosec // G115: limit is at most 100; offsets come from next_cursor
	}
	var rows []store.ListMessagesNewestRow
	var err error
	if mq.oldestFirst {
		var oldest []store.ListMessagesOldestRow
		oldest, err = q.ListMessagesOldest(ctx, store.ListMessagesOldestParams(args))
		for _, r := range oldest {
			rows = append(rows, store.ListMessagesNewestRow(r))
		}
	} else {
		rows, err = q.ListMessagesNewest(ctx, args)
	}
	if err != nil {
		return nil, false, fmt.Errorf("list messages: %w", err)
	}
	if len(rows) > limit {
		return rows[:limit], true, nil
	}
	return rows, false, nil
}

// neighbors returns where the message sits in the list, or nil when it is
// not in it: the messages before it in the list's order counted up to
// countCap, and the one on each side, found through the created_at index.
func (mq messageQuery) neighbors(ctx context.Context, q *store.Queries, m store.Message, total int, totalCapped bool) (*MessageNeighbors, error) {
	if mq.none {
		return nil, nil
	}
	in, err := q.MessageMatches(ctx, store.MessageMatchesParams{
		RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns, Sources: mq.sources, Pools: mq.pools, ID: m.ID,
	})
	if err != nil || !in {
		return nil, wrap("message neighbors", err)
	}
	newer, err := q.NextNewerMessage(ctx, store.NextNewerMessageParams{
		RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns, Sources: mq.sources, Pools: mq.pools, CreatedAt: m.CreatedAt, ID: m.ID,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, wrap("message neighbors", err)
	}
	older, err := q.NextOlderMessage(ctx, store.NextOlderMessageParams{
		RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns, Sources: mq.sources, Pools: mq.pools, CreatedAt: m.CreatedAt, ID: m.ID,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, wrap("message neighbors", err)
	}
	var before int64
	if mq.oldestFirst {
		before, err = q.CountMessagesOlder(ctx, store.CountMessagesOlderParams{
			RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns, Sources: mq.sources, Pools: mq.pools, CreatedAt: m.CreatedAt, ID: m.ID, Cap: countCap + 1,
		})
		newer, older = older, newer
	} else {
		before, err = q.CountMessagesNewer(ctx, store.CountMessagesNewerParams{
			RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns, Sources: mq.sources, Pools: mq.pools, CreatedAt: m.CreatedAt, ID: m.ID, Cap: countCap + 1,
		})
	}
	if err != nil {
		return nil, wrap("message neighbors", err)
	}
	out := &MessageNeighbors{Position: min(int(before)+1, countCap+1), Total: total, Capped: totalCapped || before >= countCap}
	if newer.Valid {
		out.PreviousId = strp(newer.String())
	}
	if older.Valid {
		out.NextId = strp(older.String())
	}
	return out, nil
}

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// statesOf are the stored message states each status holds.
var statesOf = map[MessageStatus][]string{
	MessageStatusSent:      {string(delivery.StateAccepted), string(delivery.StateUnknown)},
	MessageStatusDelivered: {string(delivery.StateDelivered), string(delivery.StateComplained), string(delivery.StateUnsubscribed)},
	MessageStatusDeferred:  {string(delivery.StateDeferred)},
	MessageStatusReturned:  {string(delivery.StateBounced), string(delivery.StateRejected)},
}

func statusOf(state string) MessageStatus {
	for st, states := range statesOf {
		if slices.Contains(states, state) {
			return st
		}
	}
	return MessageStatusSent
}

// ListMessages answers the stored messages of the window or range that
// match the search and the filters. IP, newsletter and journey filters
// match no message until sends record them.
func (s Server) ListMessages(ctx context.Context, req ListMessagesRequestObject) (ListMessagesResponseObject, error) {
	p := req.Params
	offset, limit, err := page(p.Limit, p.Cursor)
	if err != nil {
		return nil, err
	}
	mq, err := messageQueryOf(listParams{
		window: p.Window, start: p.Start, end: p.End, q: p.Q, status: p.Status,
		source: p.Source, provider: p.Provider, sending: p.SendingDomain, ipPool: p.IpPool, ip: p.Ip,
		newsletter: p.Newsletter, journey: p.Journey, sort: p.Sort,
	}, time.Now())
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	total, capped, err := mq.count(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, more, err := mq.page(ctx, q, offset, limit)
	if err != nil {
		return nil, err
	}
	out := ListMessages200JSONResponse{Window: mq.window, From: mq.from, To: mq.to, Total: total, TotalCapped: capped, Data: []Message{}}
	for _, r := range rows {
		out.Data = append(out.Data, messageOf(store.Message{
			ID: r.ID, Recipient: r.Recipient, State: r.State, External: r.External, CreatedAt: r.CreatedAt,
			FromAddress: r.FromAddress, Subject: r.Subject, Region: r.Region, Identity: r.Identity, ConfigurationSet: r.ConfigurationSet,
			Mailbox: r.Mailbox, LastReplyCode: r.LastReplyCode, LastReplyEnhanced: r.LastReplyEnhanced, LastReplyCategory: r.LastReplyCategory,
			SourceType: r.SourceType, SourceID: r.SourceID,
		}, r.ConnectionProvider, r.OutboxAttempts, r.SourceName, r.IpPoolName))
	}
	if more {
		out.HasMore, out.NextCursor = true, nextCursor(offset+len(rows))
	}
	return out, nil
}

// GetMessage answers one message with its headers and, within the list
// it was opened from, its position and neighbors.
func (s Server) GetMessage(ctx context.Context, req GetMessageRequestObject) (GetMessageResponseObject, error) {
	p := req.Params
	mq, err := messageQueryOf(listParams{
		window: p.Window, start: p.Start, end: p.End, q: p.Q, status: p.Status,
		source: p.Source, provider: p.Provider, sending: p.SendingDomain, ipPool: p.IpPool, ip: p.Ip,
		newsletter: p.Newsletter, journey: p.Journey, sort: p.Sort,
	}, time.Now())
	if err != nil {
		return nil, err
	}
	var id pgtype.UUID
	if err := id.Scan(req.Id); err != nil {
		return nil, notFound("no message " + req.Id)
	}
	q := store.New(s.pool)
	r, err := q.GetMessageRow(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no message " + req.Id)
	}
	if err != nil {
		return nil, fmt.Errorf("get message: %w", err)
	}
	m := messageOf(store.Message{
		ID: r.ID, Recipient: r.Recipient, State: r.State, External: r.External, CreatedAt: r.CreatedAt,
		FromAddress: r.FromAddress, Subject: r.Subject, Region: r.Region, Identity: r.Identity, ConfigurationSet: r.ConfigurationSet,
		Mailbox: r.Mailbox, LastReplyCode: r.LastReplyCode, LastReplyEnhanced: r.LastReplyEnhanced, LastReplyCategory: r.LastReplyCategory,
		SourceType: r.SourceType, SourceID: r.SourceID,
	}, r.ConnectionProvider, r.OutboxAttempts, r.SourceName, r.IpPoolName)
	out := GetMessage200JSONResponse{
		Id: m.Id, CreatedAt: m.CreatedAt, From: m.From, To: m.To, Subject: m.Subject, Provider: m.Provider,
		Status: m.Status, Observed: m.Observed, Attempts: m.Attempts, LastReply: m.LastReply, Source: m.Source, IpPool: m.IpPool,
		MessageId: cmp.Or(deref(r.HeaderMessageID), r.ProviderMessageID),
		Headers:   []MessageHeader{},
		Sessions:  []Session{},
	}
	if len(r.Headers) > 0 {
		var hs []delivery.Header
		if err := json.Unmarshal(r.Headers, &hs); err != nil {
			return nil, fmt.Errorf("get message: headers: %w", err)
		}
		for _, h := range hs {
			out.Headers = append(out.Headers, MessageHeader{Name: h.Name, Value: h.Value})
		}
	}
	if out.Sessions, err = sessionsOf(ctx, q, r.ID); err != nil {
		return nil, err
	}
	if n := len(out.Sessions); n > 0 && out.Ip == nil && out.Sessions[n-1].Ip != "" {
		out.Ip = &out.Sessions[n-1].Ip
	}
	if m.Status == MessageStatusDelivered || m.Status == MessageStatusReturned {
		finished := r.LastEventAt.Time.UTC()
		out.FinishedAt = &finished
	}
	total, capped, err := mq.count(ctx, q)
	if err != nil {
		return nil, err
	}
	row := store.Message{ID: r.ID, CreatedAt: r.CreatedAt}
	if out.Neighbors, err = mq.neighbors(ctx, q, row, total, capped); err != nil {
		return nil, err
	}
	return out, nil
}

// messageOf answers a stored message, with the provider of its connection
// and the attempts of its outbox row when the instance sent it.
func messageOf(r store.Message, connection string, attempts *int32, sourceName, pool *string) Message {
	m := Message{
		Id:        r.ID.String(),
		CreatedAt: r.CreatedAt.Time.UTC(),
		From:      deref(r.FromAddress),
		To:        r.Recipient,
		Subject:   deref(r.Subject),
		Provider:  mailboxValue(cmp.Or(deref(r.Mailbox), delivery.MailboxOf(r.Recipient).ID)),
		Status:    statusOf(r.State),
	}
	if r.External {
		m.Observed = &MessageObserved{Provider: kindOf(connection), Region: deref(r.Region), Identity: r.Identity, ConfigurationSet: r.ConfigurationSet}
	} else if attempts != nil {
		n := int(*attempts)
		m.Attempts = &n
	}
	if r.LastReplyCode != nil {
		reply := Reply{Code: int(*r.LastReplyCode), EnhancedCode: r.LastReplyEnhanced}
		if c := ReplyCategory(deref(r.LastReplyCategory)); *r.LastReplyCode >= 400 && c.Valid() {
			reply.Category = &c
		}
		m.LastReply = &reply
	}
	if r.SourceType != nil && r.SourceID != nil {
		m.Source = new(sourceOf(*r.SourceType, *r.SourceID, deref(sourceName)))
	}
	m.IpPool = pool
	return m
}

// sourceOf names a recorded source: an API key by its name, a test send
// as Send test, an account email by what it is, anything unnamed by its
// id.
func sourceOf(typ, id, name string) Source {
	switch typ {
	case string(SourceTypeTest):
		name = "Send test"
	case string(SourceTypeAccount):
		name = map[string]string{"signup": "Sign-up code", "tlsrpt": "TLS report"}[id]
	}
	return Source{Type: SourceType(typ), Id: id, Name: cmp.Or(name, id)}
}

// sessionsOf reads the SMTP sessions the instance opened for a message,
// oldest first.
func sessionsOf(ctx context.Context, q *store.Queries, id pgtype.UUID) ([]Session, error) {
	rows, err := q.ListMTASessions(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get message: sessions: %w", err)
	}
	out := make([]Session, 0, len(rows))
	for i, r := range rows {
		s := Session{
			Number: i + 1, StartedAt: r.StartedAt.Time.UTC(), Mx: r.Mx, Ip: r.Ip, Tls: r.Tls,
			ReplyText: r.ReplyText, DurationMs: float32(r.DurationMs), Transcript: []TranscriptLine{},
		}
		if r.NextAttemptAt.Valid {
			s.NextAttemptAt = new(r.NextAttemptAt.Time.UTC())
		}
		if r.ReplyCode != nil {
			reply := Reply{Code: int(*r.ReplyCode), EnhancedCode: r.ReplyEnhanced}
			if c := ReplyCategory(deref(r.ReplyCategory)); *r.ReplyCode >= 400 && c.Valid() {
				reply.Category = &c
			}
			s.Reply = &reply
		}
		if err := json.Unmarshal(r.Transcript, &s.Transcript); err != nil {
			return nil, fmt.Errorf("get message: session transcript: %w", err)
		}
		out = append(out, s)
	}
	return out, nil
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
