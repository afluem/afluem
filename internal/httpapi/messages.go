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

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/messages"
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

// messageQuery is one list of messages: its window and the filter of
// messages.
type messageQuery struct {
	window StatsWindow
	messages.Filter
}

type listParams struct {
	window                   *Window
	start, end               *time.Time
	q                        *string
	status                   *[]MessageStatus
	source, mailbox, sending *[]string
	ipPool, ip               *[]string
	engagement               *[]EngagementType
	sort                     *MessageSort
}

func messageQueryOf(p listParams, now time.Time) (messageQuery, error) {
	for _, err := range []error{
		checkWindow(p.window),
		checkQ(p.q),
		checkRange(p.window, p.start, p.end),
		checkEnum(p.sort, msgSort),
		checkEnums(p.status, msgStatus),
		checkEnums(p.engagement, "engagement must be opened or clicked"),
	} {
		if err != nil {
			return messageQuery{}, err
		}
	}
	var mq messageQuery
	mq.window, mq.From, mq.To = bounds(p.window, p.start, p.end, now)
	mq.OldestFirst = p.sort != nil && *p.sort == MessageOrderCreatedAt
	if p.status != nil {
		for _, st := range *p.status {
			mq.States = append(mq.States, statesOf[st]...)
		}
	}
	if p.mailbox != nil {
		mq.Mailboxes = *p.mailbox
	}
	if p.engagement != nil {
		for _, e := range *p.engagement {
			mq.Engaged = append(mq.Engaged, string(e))
		}
	}
	if p.sending != nil {
		for _, d := range *p.sending {
			mq.SendingDomains = append(mq.SendingDomains, strings.ToLower(d))
		}
	}
	mq.Term = store.Deref(p.q)
	if p.source != nil {
		mq.Sources = *p.source
	}
	if p.ipPool != nil {
		mq.Pools = *p.ipPool
	}
	mq.None = nonEmpty(p.ip)
	return mq, nil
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
// match the search and the filters. The IP filter matches no message
// until sends record it.
func (s Server) ListMessages(ctx context.Context, req ListMessagesRequestObject) (ListMessagesResponseObject, error) {
	p := req.Params
	offset, limit, err := page(p.Limit, p.Cursor)
	if err != nil {
		return nil, err
	}
	mq, err := messageQueryOf(listParams{
		window: p.Window, start: p.Start, end: p.End, q: p.Q, status: p.Status,
		source: p.Source, mailbox: p.Mailbox, sending: p.SendingDomain, ipPool: p.IpPool, ip: p.Ip, engagement: p.Engagement,
		sort: p.Sort,
	}, time.Now())
	if err != nil {
		return nil, err
	}
	total, capped, err := messages.Count(ctx, s.pool, mq.Filter)
	if err != nil {
		return nil, err
	}
	rows, more, err := messages.Page(ctx, s.pool, mq.Filter, offset, limit)
	if err != nil {
		return nil, err
	}
	out := ListMessages200JSONResponse{Window: mq.window, From: mq.From, To: mq.To, Total: total, TotalCapped: capped, Data: []Message{}}
	for _, r := range rows {
		m := messageOf(store.Message{
			ID: r.ID, Recipient: r.Recipient, State: r.State, External: r.External, CreatedAt: r.CreatedAt,
			FromAddress: r.FromAddress, Subject: r.Subject, Region: r.Region, Identity: r.Identity, ConfigurationSet: r.ConfigurationSet,
			Mailbox: r.Mailbox, LastReplyCode: r.LastReplyCode, LastReplyEnhanced: r.LastReplyEnhanced, LastReplyCategory: r.LastReplyCategory,
			SourceType: r.SourceType, SourceID: r.SourceID,
		}, r.SourceName, r.IpPoolName)
		if opens, clicks := store.Deref(r.Opens), store.Deref(r.Clicks); opens > 0 || clicks > 0 {
			m.Engagement = &EngagementCounts{Opens: int(opens), Clicks: int(clicks)}
		}
		out.Data = append(out.Data, m)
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
		source: p.Source, mailbox: p.Mailbox, sending: p.SendingDomain, ipPool: p.IpPool, ip: p.Ip, engagement: p.Engagement,
		sort: p.Sort,
	}, time.Now())
	if err != nil {
		return nil, err
	}
	r, err := messages.Get(ctx, s.pool, req.Id)
	if errors.Is(err, messages.ErrNotFound) {
		return nil, notFound("no message " + req.Id)
	}
	if err != nil {
		return nil, err
	}
	m := messageOf(store.Message{
		ID: r.ID, Recipient: r.Recipient, State: r.State, External: r.External, CreatedAt: r.CreatedAt,
		FromAddress: r.FromAddress, Subject: r.Subject, Region: r.Region, Identity: r.Identity, ConfigurationSet: r.ConfigurationSet,
		Mailbox: r.Mailbox, LastReplyCode: r.LastReplyCode, LastReplyEnhanced: r.LastReplyEnhanced, LastReplyCategory: r.LastReplyCategory,
		SourceType: r.SourceType, SourceID: r.SourceID,
	}, r.SourceName, r.IpPoolName)
	out := GetMessage200JSONResponse{
		Id: m.Id, CreatedAt: m.CreatedAt, From: m.From, To: m.To, Subject: m.Subject, Mailbox: m.Mailbox,
		Status: m.Status, Observed: m.Observed, Attempts: m.Attempts, LastReply: m.LastReply, Source: m.Source, IpPool: m.IpPool,
		HeaderMessageId: cmp.Or(store.Deref(r.HeaderMessageID), r.ProviderMessageID),
		Headers:         []MessageHeader{},
		Sessions:        []Session{},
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
	if out.Sessions, err = sessionsOf(r.Sessions); err != nil {
		return nil, err
	}
	if n := len(out.Sessions); n > 0 && out.Ip == nil && out.Sessions[n-1].Ip != "" {
		out.Ip = &out.Sessions[n-1].Ip
	}
	if r.Engagement != nil {
		out.Engagement = engagementOf(*r.Engagement)
	}
	if m.Status == MessageStatusDelivered || m.Status == MessageStatusReturned {
		finished := r.LastEventAt.Time.UTC()
		out.FinishedAt = &finished
	}
	total, capped, err := messages.Count(ctx, s.pool, mq.Filter)
	if err != nil {
		return nil, err
	}
	at, err := messages.Locate(ctx, s.pool, mq.Filter, r.ID, r.CreatedAt)
	if err != nil {
		return nil, err
	}
	if at != nil {
		out.Neighbors = &MessageNeighbors{Position: min(int(at.Before)+1, messages.CountCap+1), Total: total, Capped: capped || at.Before >= messages.CountCap}
		if at.Previous.Valid {
			out.Neighbors.PreviousId = store.Text(at.Previous.String())
		}
		if at.Next.Valid {
			out.Neighbors.NextId = store.Text(at.Next.String())
		}
	}
	return out, nil
}

// messageOf answers a stored message with the names of its source and IP pool.
func messageOf(r store.Message, sourceName, pool *string) Message {
	m := Message{
		Id:        r.ID.String(),
		CreatedAt: r.CreatedAt.Time.UTC(),
		From:      store.Deref(r.FromAddress),
		To:        r.Recipient,
		Subject:   store.Deref(r.Subject),
		Mailbox:   mailboxValue(cmp.Or(store.Deref(r.Mailbox), delivery.MailboxOf(r.Recipient).ID)),
		Status:    statusOf(r.State),
	}
	if r.External {
		m.Observed = &MessageObserved{Provider: ProviderKindAmazonSes, Region: store.Deref(r.Region), Identity: r.Identity, ConfigurationSet: r.ConfigurationSet}
	}
	if r.LastReplyCode != nil {
		reply := Reply{Code: int(*r.LastReplyCode), EnhancedCode: r.LastReplyEnhanced}
		if c := ReplyCategory(store.Deref(r.LastReplyCategory)); *r.LastReplyCode >= 400 && c.Valid() {
			reply.Category = &c
		}
		m.LastReply = &reply
	}
	if r.SourceType != nil && r.SourceID != nil {
		m.Source = new(sourceOf(*r.SourceType, *r.SourceID, store.Deref(sourceName)))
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

// sessionsOf answers the SMTP sessions the instance opened for a
// message.
func sessionsOf(rows []store.MtaSession) ([]Session, error) {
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
			if c := ReplyCategory(store.Deref(r.ReplyCategory)); *r.ReplyCode >= 400 && c.Valid() {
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

// engagementOf answers the opens and clicks of a message.
func engagementOf(e messages.Engagement) *MessageEngagement {
	counts, rows := e.MessageTrackingCountsRow, e.Events
	out := &MessageEngagement{Opens: int(counts.Opens), Clicks: int(counts.Clicks), Events: make([]EngagementEvent, 0, len(rows))}
	if counts.OpenedAt.Valid {
		t := counts.OpenedAt.Time.UTC()
		out.OpenedAt = &t
	}
	if counts.ClickedAt.Valid {
		t := counts.ClickedAt.Time.UTC()
		out.ClickedAt = &t
	}
	for _, e := range rows {
		ev := EngagementEvent{Type: EngagementType(e.Type), OccurredAt: e.At.Time.UTC(), Url: e.Url}
		if e.Link != nil {
			link := int(*e.Link)
			ev.Link = &link
		}
		if e.UserAgent != "" {
			ev.UserAgent = &e.UserAgent
		}
		if e.Ip != "" {
			ev.Ip = &e.Ip
		}
		if e.Machine != nil {
			m := EngagementMachine(*e.Machine)
			ev.Machine = &m
		}
		out.Events = append(out.Events, ev)
	}
	return out
}
