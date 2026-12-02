package httpapi

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/afluem/bounce"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/store"
)

// GetSendingLimits answers the limits the own MTA delivers under and how
// much of each is in use.
func (s Server) GetSendingLimits(ctx context.Context, _ GetSendingLimitsRequestObject) (GetSendingLimitsResponseObject, error) {
	d := s.instance.Deliverer
	if d == nil {
		d = &mta.Deliverer{}
	}
	now := time.Now()
	q := store.New(s.pool)
	sessions, err := q.SendingSessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("sending limits: sessions: %w", err)
	}
	sent, err := q.DeliveredSinceByDomain(ctx, ts(now.Add(-time.Minute)))
	if err != nil {
		return nil, fmt.Errorf("sending limits: sent: %w", err)
	}
	backoffs, err := q.ListActiveBackoffs(ctx, ts(now))
	if err != nil {
		return nil, fmt.Errorf("sending limits: backoffs: %w", err)
	}
	keys, err := q.APIKeySendsSince(ctx, ts(now.Add(-time.Hour)))
	if err != nil {
		return nil, fmt.Errorf("sending limits: sources: %w", err)
	}

	byKey := map[string]*ProviderLimit{}
	var order []string
	provider := func(key, mailbox string) *ProviderLimit {
		if p, ok := byKey[key]; ok {
			return p
		}
		value := mailboxValue(mailbox)
		if mailbox == delivery.OtherMailbox.ID {
			value = DimensionValue{Id: key, Label: key}
		}
		p := &ProviderLimit{Provider: value, Connections: d.Connections(mailbox)}
		byKey[key] = p
		order = append(order, key)
		return p
	}
	for _, m := range delivery.Mailboxes {
		provider(m.ID, m.ID)
	}
	out := GetSendingLimits200JSONResponse{Providers: []ProviderLimit{}, Sources: []SourceLimit{}}
	out.Instance.Connections, out.Instance.MessagesPerSecond = d.Batch, max(d.Rate, 0)
	for _, r := range sessions {
		provider(r.Provider, r.Mailbox).ConnectionsInUse += int(r.Sessions)
		out.Instance.ConnectionsInUse += int(r.Sessions)
	}
	for _, b := range backoffs {
		p := provider(b.Provider, b.Mailbox)
		p.Backoff = &struct {
			MessagesPerMinute int       `json:"messages_per_minute"`
			Reply             Reply     `json:"reply"`
			Since             time.Time `json:"since"`
		}{MessagesPerMinute: int(b.MessagesPerMinute), Since: b.Since.Time.UTC(), Reply: backoffReply(b)}
	}
	total := 0
	for _, r := range sent {
		total += int(r.Sent)
		mailbox := delivery.MailboxOf("x@" + r.Domain).ID
		key := mta.Provider(mailbox, r.Domain)
		if p, ok := byKey[key]; ok {
			p.SentLastMinute += int(r.Sent)
		}
	}
	out.Instance.RateLastMinute = float32(math.Round(float64(total)/60*10) / 10)
	known := len(delivery.Mailboxes)
	slices.Sort(order[known:])
	for _, key := range order {
		out.Providers = append(out.Providers, *byKey[key])
	}
	for _, k := range keys {
		src := SourceLimit{Source: Source{Type: SourceTypeApiKey, Id: k.ID.String(), Name: k.Name}, SentLastHour: int(k.Sent)}
		if k.MessagesPerHour != nil {
			src.MessagesPerHour = new(int(*k.MessagesPerHour))
		}
		out.Sources = append(out.Sources, src)
	}
	return out, nil
}

func backoffReply(b store.MtaBackoff) Reply {
	r := Reply{Code: int(b.ReplyCode), Category: new(ReplyCategory(bounce.CategoryRateLimited))}
	if b.ReplyEnhanced != "" {
		r.EnhancedCode = new(b.ReplyEnhanced)
	}
	return r
}
