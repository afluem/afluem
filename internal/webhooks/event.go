// Package webhooks turns delivery events into signed HTTP deliveries to the
// endpoints that asked for them, and sends them with retries.
package webhooks

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/store"
)

// Schedule is when each try of a delivery is due, after the event: at
// once, after 2 minutes, 30 minutes, 6 hours and a day.
var Schedule = []time.Duration{0, 2 * time.Minute, 30 * time.Minute, 6 * time.Hour, 24 * time.Hour}

// Window is how long a delivery is tried; the last try is due at its end.
const Window = 24 * time.Hour

// expiryGrace lets the last try, due at the end of the window, run late.
const expiryGrace = 15 * time.Minute

// TypeOf is the webhook event type of a delivery event, or "" for one no
// endpoint receives, such as accepted.
func TypeOf(t delivery.Type) string {
	switch t {
	case delivery.TypeDelivered:
		return "message.delivered"
	case delivery.TypeDeferred:
		return "message.deferred"
	case delivery.TypeBounced, delivery.TypeRejected:
		return "message.returned"
	case delivery.TypeComplained:
		return "message.complained"
	case delivery.TypeUnsubscribed:
		return "message.unsubscribed"
	}
	return ""
}

type reply struct {
	Code     int    `json:"code"`
	Enhanced string `json:"enhanced,omitempty"`
	Text     string `json:"text,omitempty"`
	Server   string `json:"server,omitempty"`
}

type data struct {
	Recipient       string `json:"recipient"`
	From            string `json:"from,omitempty"`
	Subject         string `json:"subject,omitempty"`
	HeaderMessageID string `json:"header_message_id,omitempty"`
	Reply           *reply `json:"reply,omitempty"`
	Category        string `json:"category,omitempty"`
	BounceType      string `json:"bounce_type,omitempty"`
	FeedbackType    string `json:"feedback_type,omitempty"`
}

// FanOut queues one delivery of e to each enabled endpoint that receives
// its type, in the transaction that stored e. It reports how many.
func FanOut(ctx context.Context, q *store.Queries, eventID int64, message pgtype.UUID, e delivery.Event, now time.Time) (int64, error) {
	typ := TypeOf(e.Type)
	if typ == "" {
		return 0, nil
	}
	d := data{
		Recipient: e.Recipient, From: e.Mail.From, Subject: e.Mail.Subject, HeaderMessageID: e.Mail.HeaderMessageID,
		Category: string(e.Classification.Category), BounceType: e.BounceType, FeedbackType: e.FeedbackType,
	}
	if e.Reply.Code > 0 {
		d.Reply = &reply{Code: e.Reply.Code, Enhanced: e.Reply.Enhanced, Text: e.Reply.Text, Server: e.Reply.RemoteMTA}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return 0, fmt.Errorf("webhooks: encode event: %w", err)
	}
	n, err := q.FanOutWebhookEvent(ctx, store.FanOutWebhookEventParams{
		EventID: eventID, MessageID: message, EventType: typ, OccurredAt: pgtype.Timestamptz{Time: e.At, Valid: true}, Data: b,
		Now: pgtype.Timestamptz{Time: now, Valid: true}, ExpiresAt: pgtype.Timestamptz{Time: now.Add(Window + expiryGrace), Valid: true},
	})
	if err != nil {
		return 0, fmt.Errorf("webhooks: fan out: %w", err)
	}
	return n, nil
}

// Event types of open and click tracking.
const (
	TypeOpened  = "message.opened"
	TypeClicked = "message.clicked"
)

// Engagement is the data of a message.opened or message.clicked event:
// the message's mail fields, and the link, client and machine of the
// open or click.
type Engagement struct {
	Recipient       string `json:"recipient"`
	From            string `json:"from,omitempty"`
	Subject         string `json:"subject,omitempty"`
	HeaderMessageID string `json:"header_message_id,omitempty"`
	URL             string `json:"url,omitempty"`
	Link            *int   `json:"link,omitempty"`
	UserAgent       string `json:"user_agent,omitempty"`
	IP              string `json:"ip,omitempty"`
	Machine         string `json:"machine,omitempty"`
}

// FanOutEngagement queues one delivery of an open or click, the tracking
// event eventID of message, to each enabled endpoint that receives typ,
// in the caller's transaction. Tracking events take their ids from the
// sequence of delivery_events, so an id names one event of either kind.
func FanOutEngagement(ctx context.Context, q *store.Queries, eventID int64, typ string, message pgtype.UUID, at time.Time, d Engagement, now time.Time) (int64, error) {
	b, err := json.Marshal(d)
	if err != nil {
		return 0, fmt.Errorf("webhooks: encode event: %w", err)
	}
	n, err := q.FanOutTrackingEvent(ctx, store.FanOutTrackingEventParams{
		EventID: eventID, EventType: typ, MessageID: message, OccurredAt: pgtype.Timestamptz{Time: at, Valid: true}, Data: b,
		Now: pgtype.Timestamptz{Time: now, Valid: true}, ExpiresAt: pgtype.Timestamptz{Time: now.Add(Window + expiryGrace), Valid: true},
	})
	if err != nil {
		return 0, fmt.Errorf("webhooks: fan out: %w", err)
	}
	return n, nil
}
