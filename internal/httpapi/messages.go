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

type mailbox struct {
	id, label string
	domains   []string
}

// mailboxes are the mailbox providers a recipient's domain names. A
// domain that hosts its mail elsewhere, such as on Google Workspace or
// Microsoft 365, counts as other until delivery resolves its MX hosts.
var mailboxes = []mailbox{
	{"gmail", "Gmail", []string{"gmail.com", "googlemail.com"}},
	{"outlook", "Outlook.com", []string{"outlook.com", "hotmail.com", "live.com", "msn.com"}},
	{"yahoo", "Yahoo", []string{"yahoo.com", "ymail.com", "rocketmail.com"}},
	{"icloud", "Apple iCloud", []string{"icloud.com", "me.com", "mac.com"}},
	{"proton", "Proton", []string{"proton.me", "protonmail.com", "pm.me"}},
}

var otherMailbox = DimensionValue{Id: "other", Label: "Other"}

func mailboxOf(recipient string) DimensionValue {
	_, domain, _ := strings.Cut(recipient, "@")
	for _, m := range mailboxes {
		if slices.Contains(m.domains, strings.ToLower(domain)) {
			return DimensionValue{Id: m.id, Label: m.label}
		}
	}
	return otherMailbox
}

func knownDomains() []string {
	var out []string
	for _, m := range mailboxes {
		out = append(out, m.domains...)
	}
	return out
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

// messageFilter is one list of messages: its range, its filters and its
// order. none is set when a filter can match no stored message.
type messageFilter struct {
	window      StatsWindow
	from, to    time.Time
	states      []string
	byMailbox   bool
	domains     []string
	other       bool
	sending     []string
	terms       []string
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

func filterOf(p listParams, now time.Time) (messageFilter, error) {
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
			return messageFilter{}, err
		}
	}
	f := messageFilter{states: []string{}, domains: []string{}, sending: []string{}, terms: []string{}}
	f.window, f.from, f.to = bounds(p.window, p.start, p.end, now)
	f.oldestFirst = p.sort != nil && *p.sort == MessageOrderCreatedAt
	if p.status != nil {
		for _, st := range *p.status {
			f.states = append(f.states, statesOf[st]...)
		}
	}
	if p.provider != nil && len(*p.provider) > 0 {
		f.byMailbox = true
		for _, id := range *p.provider {
			if id == otherMailbox.Id {
				f.other = true
			}
			for _, m := range mailboxes {
				if m.id == id {
					f.domains = append(f.domains, m.domains...)
				}
			}
		}
	}
	if p.sending != nil {
		for _, d := range *p.sending {
			f.sending = append(f.sending, strings.ToLower(d))
		}
	}
	if p.q != nil {
		f.terms = append(f.terms, strings.Fields(strings.ToLower(*p.q))...)
	}
	f.none = nonEmpty(p.source) || nonEmpty(p.ipPool) || nonEmpty(p.ip) || p.newsletter != nil || p.journey != nil
	return f, nil
}

func nonEmpty(v *[]string) bool { return v != nil && len(*v) > 0 }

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
	f, err := filterOf(listParams{
		window: p.Window, start: p.Start, end: p.End, q: p.Q, status: p.Status,
		source: p.Source, provider: p.Provider, sending: p.SendingDomain, ipPool: p.IpPool, ip: p.Ip,
		newsletter: p.Newsletter, journey: p.Journey, sort: p.Sort,
	}, time.Now())
	if err != nil {
		return nil, err
	}
	out := ListMessages200JSONResponse{Window: f.window, From: f.from, To: f.to, Data: []Message{}}
	if f.none {
		return out, nil
	}
	q := store.New(s.pool)
	params := store.ListMessageRowsParams{
		RangeFrom: ts(f.from), RangeTo: ts(f.to), States: f.states,
		ByMailbox: f.byMailbox, MailboxDomains: f.domains, OtherMailbox: f.other, KnownDomains: knownDomains(),
		SendingDomains: f.sending, Terms: f.terms, OldestFirst: f.oldestFirst,
		RowLimit: int32(limit), RowOffset: int32(offset), //nolint:gosec // G115: limit is at most 100; offsets come from next_cursor
	}
	rows, err := q.ListMessageRows(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	if len(rows) == 0 && offset > 0 {
		params.RowOffset, params.RowLimit = 0, 1
		first, err := q.ListMessageRows(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("count messages: %w", err)
		}
		if len(first) > 0 {
			out.Total = int(first[0].Total)
		}
		return out, nil
	}
	for _, r := range rows {
		out.Total = int(r.Total)
		out.Data = append(out.Data, messageOf(messageRow{
			id: r.ID, recipient: r.Recipient, state: r.State, external: r.External, created: r.CreatedAt,
			from: r.FromAddress, subject: r.Subject, region: r.Region, identity: r.Identity, set: r.ConfigurationSet,
			connection: r.ConnectionProvider, attempts: r.OutboxAttempts,
			code: r.ReplyCode, enhanced: r.ReplyEnhanced, category: r.Category,
		}))
	}
	if end := offset + len(rows); end < out.Total {
		out.HasMore, out.NextCursor = true, nextCursor(end)
	}
	return out, nil
}

// GetMessage answers one message with its headers and, within the list
// it was opened from, its position and neighbors.
func (s Server) GetMessage(ctx context.Context, req GetMessageRequestObject) (GetMessageResponseObject, error) {
	p := req.Params
	f, err := filterOf(listParams{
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
	m := messageOf(messageRow{
		id: r.ID, recipient: r.Recipient, state: r.State, external: r.External, created: r.CreatedAt,
		from: r.FromAddress, subject: r.Subject, region: r.Region, identity: r.Identity, set: r.ConfigurationSet,
		connection: r.ConnectionProvider, attempts: r.OutboxAttempts,
		code: r.ReplyCode, enhanced: r.ReplyEnhanced, category: r.Category,
	})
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
	if !f.none {
		n, err := q.GetMessageNeighbors(ctx, store.GetMessageNeighborsParams{
			ID: id, RangeFrom: ts(f.from), RangeTo: ts(f.to), States: f.states,
			ByMailbox: f.byMailbox, MailboxDomains: f.domains, OtherMailbox: f.other, KnownDomains: knownDomains(),
			SendingDomains: f.sending, Terms: f.terms, OldestFirst: f.oldestFirst,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("get message: neighbors: %w", err)
		}
		if err == nil {
			out.Neighbors = &MessageNeighbors{Position: int(n.Position), Total: int(n.Total)}
			if n.PreviousID.Valid {
				out.Neighbors.PreviousId = strp(n.PreviousID.String())
			}
			if n.NextID.Valid {
				out.Neighbors.NextId = strp(n.NextID.String())
			}
		}
	}
	return out, nil
}

type messageRow struct {
	id                    pgtype.UUID
	recipient, state      string
	external              bool
	created               pgtype.Timestamptz
	from, subject         *string
	region, identity, set *string
	connection            string
	attempts              *int32
	code                  *int32
	enhanced, category    *string
}

func messageOf(r messageRow) Message {
	m := Message{
		Id:        r.id.String(),
		CreatedAt: r.created.Time.UTC(),
		From:      deref(r.from),
		To:        r.recipient,
		Subject:   deref(r.subject),
		Provider:  mailboxOf(r.recipient),
		Status:    statusOf(r.state),
	}
	if r.external {
		m.Observed = &MessageObserved{Provider: kindOf(r.connection), Region: deref(r.region), Identity: r.identity, ConfigurationSet: r.set}
	} else if r.attempts != nil {
		n := int(*r.attempts)
		m.Attempts = &n
	}
	if r.code != nil {
		reply := Reply{Code: int(*r.code), EnhancedCode: r.enhanced}
		if c := ReplyCategory(deref(r.category)); *r.code >= 400 && c.Valid() {
			reply.Category = &c
		}
		m.LastReply = &reply
	}
	return m
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
