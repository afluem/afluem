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
	mq := messageQuery{states: []string{}, mailboxes: []string{}, domains: []string{}, patterns: []string{}}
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
	mq.none = nonEmpty(p.source) || nonEmpty(p.ipPool) || nonEmpty(p.ip) || p.newsletter != nil || p.journey != nil
	return mq, nil
}

func nonEmpty(v *[]string) bool { return v != nil && len(*v) > 0 }

// count returns how many stored messages the list holds.
func (mq messageQuery) count(ctx context.Context, q *store.Queries) (int, error) {
	if mq.none {
		return 0, nil
	}
	n, err := q.CountMessages(ctx, store.CountMessagesParams{
		RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns,
	})
	if err != nil {
		return 0, fmt.Errorf("count messages: %w", err)
	}
	return int(n), nil
}

// page returns limit messages from offset in the list's order. The query
// is newest first; oldest first reads the mirrored page and reverses it.
func (mq messageQuery) page(ctx context.Context, q *store.Queries, total, offset, limit int) ([]store.ListMessagesRow, error) {
	if mq.none || offset >= total {
		return nil, nil
	}
	if mq.oldestFirst {
		end := total - offset
		offset, limit = max(0, end-limit), min(limit, end)
	}
	rows, err := q.ListMessages(ctx, store.ListMessagesParams{
		RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns,
		RowOffset: int32(offset), RowLimit: int32(limit), //nolint:gosec // G115: limit is at most 100; offsets come from next_cursor
	})
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	if mq.oldestFirst {
		slices.Reverse(rows)
	}
	return rows, nil
}

// neighbors returns where id sits in the list, or nil when it is not in
// it. The query ranks newest first; oldest first mirrors the position and
// swaps the neighbors.
func (mq messageQuery) neighbors(ctx context.Context, q *store.Queries, id pgtype.UUID, total int) (*MessageNeighbors, error) {
	if mq.none {
		return nil, nil
	}
	n, err := q.MessageNeighbors(ctx, store.MessageNeighborsParams{
		RangeFrom: ts(mq.from), RangeTo: ts(mq.to), States: mq.states, Mailboxes: mq.mailboxes, SendingDomains: mq.domains, Patterns: mq.patterns, ID: id,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("message neighbors: %w", err)
	}
	position, previous, next := int(n.Position), n.PreviousID, n.NextID
	if mq.oldestFirst {
		position, previous, next = total-position+1, n.NextID, n.PreviousID
	}
	out := &MessageNeighbors{Position: position, Total: total}
	if previous.Valid {
		out.PreviousId = strp(previous.String())
	}
	if next.Valid {
		out.NextId = strp(next.String())
	}
	return out, nil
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
// match the search and the filters. Source, IP pool, IP, newsletter and
// journey filters match no message until sends record them.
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
	total, err := mq.count(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := mq.page(ctx, q, total, offset, limit)
	if err != nil {
		return nil, err
	}
	out := ListMessages200JSONResponse{Window: mq.window, From: mq.from, To: mq.to, Total: total, Data: []Message{}}
	for _, r := range rows {
		out.Data = append(out.Data, messageOf(store.Message{
			ID: r.ID, Recipient: r.Recipient, State: r.State, External: r.External, CreatedAt: r.CreatedAt,
			FromAddress: r.FromAddress, Subject: r.Subject, Region: r.Region, Identity: r.Identity, ConfigurationSet: r.ConfigurationSet,
			Mailbox: r.Mailbox, LastReplyCode: r.LastReplyCode, LastReplyEnhanced: r.LastReplyEnhanced, LastReplyCategory: r.LastReplyCategory,
		}, r.ConnectionProvider, r.OutboxAttempts))
	}
	if end := offset + len(rows); end < total {
		out.HasMore, out.NextCursor = true, nextCursor(end)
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
	}, r.ConnectionProvider, r.OutboxAttempts)
	out := GetMessage200JSONResponse{
		Id: m.Id, CreatedAt: m.CreatedAt, From: m.From, To: m.To, Subject: m.Subject, Provider: m.Provider,
		Status: m.Status, Observed: m.Observed, Attempts: m.Attempts, LastReply: m.LastReply,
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
	if m.Status == MessageStatusDelivered || m.Status == MessageStatusReturned {
		finished := r.LastEventAt.Time.UTC()
		out.FinishedAt = &finished
	}
	total, err := mq.count(ctx, q)
	if err != nil {
		return nil, err
	}
	if out.Neighbors, err = mq.neighbors(ctx, q, id, total); err != nil {
		return nil, err
	}
	return out, nil
}

// messageOf answers a stored message, with the provider of its connection
// and the attempts of its outbox row when the instance sent it.
func messageOf(r store.Message, connection string, attempts *int32) Message {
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
	return m
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
