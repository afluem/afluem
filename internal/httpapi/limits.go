package httpapi

import (
	"context"
	"math"
	"time"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/queue"
)

// GetSendingLimits answers the limits the live delivery nodes publish
// and how much of each is in use.
func (s Server) GetSendingLimits(ctx context.Context, _ GetSendingLimitsRequestObject) (GetSendingLimitsResponseObject, error) {
	l, err := queue.ReadLimits(ctx, s.pool, time.Now())
	if err != nil {
		return nil, err
	}
	out := GetSendingLimits200JSONResponse{Mailboxes: []MailboxLimit{}, Sources: []SourceLimit{}}
	out.Instance.Sessions, out.Instance.MessagesPerSecond = l.Connections, l.Rate
	out.Instance.SessionsInUse = l.InUse
	out.Instance.RateLastMinute = float32(math.Round(l.RateLastMinute*10) / 10)
	for _, p := range l.Mailboxes {
		value := mailboxValue(p.Mailbox)
		if p.Mailbox == delivery.OtherMailbox.ID {
			value = DimensionValue{Id: p.Key, Label: p.Key}
		}
		out.Mailboxes = append(out.Mailboxes, MailboxLimit{Mailbox: value, Sessions: p.Connections, SessionsInUse: p.InUse, SentLastMinute: p.SentLastMinute})
	}
	for _, k := range l.Sources {
		src := SourceLimit{Source: Source{Type: SourceTypeApiKey, Id: k.ID, Name: k.Name}, SentLastHour: k.SentThisHour}
		if k.MessagesPerHour != nil {
			src.MessagesPerHour = new(int(*k.MessagesPerHour))
		}
		out.Sources = append(out.Sources, src)
	}
	return out, nil
}
