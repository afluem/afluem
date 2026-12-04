// Package delivery is the provider-neutral model of what happens to a
// message: the events a provider reports, the state they move a message
// to, and the interfaces a provider plugin implements to send mail and to
// report events. It does no I/O.
package delivery

import (
	"context"
	"time"

	"github.com/afluem/bounce"
)

// Type is what an event says happened to one message for one recipient.
type Type string

// Event types.
const (
	TypeAccepted     Type = "accepted"     // the provider took the message for delivery
	TypeDelivered    Type = "delivered"    // the receiving server accepted it
	TypeDeferred     Type = "deferred"     // delivery failed for now and is retried
	TypeBounced      Type = "bounced"      // delivery failed and was given up
	TypeComplained   Type = "complained"   // the recipient reported it as spam
	TypeRejected     Type = "rejected"     // the provider refused to send it
	TypeUnsubscribed Type = "unsubscribed" // the recipient unsubscribed through it
)

// Reply is the SMTP reply that decided an event, as the provider reported
// it. The zero Reply means the provider reported none.
type Reply struct {
	// Code is the three-digit reply code, or 0.
	Code int
	// Enhanced is the enhanced status code, such as "5.1.1", or "".
	Enhanced string
	// Text is the reply or diagnostic text as reported.
	Text string
	// RemoteMTA names or addresses the server that answered.
	RemoteMTA string
	// ProviderMessageID is the identifier the provider gave a message it
	// accepted: the queue ID an SMTP relay reports ("queued as X") or the
	// message ID Amazon SES returns. Events about the message carry it as
	// Event.ProviderMessageID. It is "" when the provider gave none.
	ProviderMessageID string
}

// Classification is what the bounce library concluded from the reply and
// the delivery status fields of a deferred or bounced event. The zero
// Classification means the event was not classified.
type Classification struct {
	Failure     bounce.Failure
	Category    bounce.Category
	Retry       bounce.Retry
	Suppression bounce.Suppression
	// Code is the enhanced status code that decided Category, the reply
	// code when only the reply code did (such as "556"), or "".
	Code string
	// RulesVersion is the bounce.RulesVersion that produced it.
	RulesVersion int
}

// Event is one provider event for one recipient of one message.
type Event struct {
	// Key identifies the event within its connection; the same provider
	// event always yields the same Key, so storing is idempotent.
	Key string
	// Source is the provider that reported it, such as "ses".
	Source string
	// ConnectionID is the provider connection the event arrived on.
	ConnectionID string
	// At is when the provider says the event happened.
	At time.Time
	// ProviderMessageID is the provider's identifier of the message.
	ProviderMessageID string
	// MessageID is Afluem's identifier of the message when Afluem sent
	// it, and "" for mail sent outside Afluem.
	MessageID string
	// Recipient is the recipient address, lowercased.
	Recipient string
	Type      Type
	Reply     Reply
	// Classification is set for deferred and bounced events.
	Classification Classification
	// BounceType and BounceSubType are the provider's own bounce labels,
	// such as "Permanent" and "General".
	BounceType    string
	BounceSubType string
	// FeedbackType is the feedback report type of a complaint, such as
	// "abuse", or "" when the provider did not say.
	FeedbackType string
	// Region is the provider region that sent the message, such as
	// "us-east-1", or "" when the event does not say.
	Region string
	// Identity is the sending identity the provider authorized the
	// message with, such as a domain, or "" when the event does not say.
	Identity string
	// ConfigurationSet names the provider's configuration set the message
	// was sent with, or "" when the event does not say.
	ConfigurationSet string
	// Mail is what the event says about the message itself, the same in
	// every event of one message.
	Mail Mail
	// Origin is who handed the message in and the pool it is sent from,
	// when Afluem queued it; empty otherwise.
	Origin Origin
	// Attempt is the delivery attempt of a delivered event, 1 for the
	// first, or 0 when the provider does not say.
	Attempt int
	// TLS is set on a delivered event whose session used TLS.
	TLS bool
}

// Origin is the source of a message, an API key or SMTP credential, and
// the IP pool it is sent from; each field is empty when not known.
type Origin struct {
	SourceType, SourceID, Pool string
}

// Mail is what a provider event says about the message it concerns. Each
// field is empty when the event does not say.
type Mail struct {
	// From is the envelope sender.
	From string
	// Subject is the Subject header as the provider decoded it.
	Subject string
	// HeaderMessageID is the Message-ID header.
	HeaderMessageID string
	// SentAt is when the provider accepted the message.
	SentAt time.Time
	// Headers are the message headers in order, when the provider
	// includes them.
	Headers []Header
}

// Header is one message header.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Message is one message handed to a Transport.
type Message struct {
	ID   string
	From string
	To   []string
	// Raw is the RFC 5322 message, header and body.
	Raw []byte
}

// Transport sends messages through a provider. Send returns the reply
// and a nil error when the provider accepted m, and a *SendError when it
// did not; any other error is a failure to reach the provider, which the
// caller retries.
type Transport interface {
	Name() string
	Send(ctx context.Context, m Message) (Reply, error)
}

// EventSource reads a provider's events and hands each to emit. emit
// returns only after the event is stored, so a source acknowledges an
// event to its provider only after emit returns nil. Run returns when ctx
// is done or the source cannot continue.
type EventSource interface {
	Name() string
	Run(ctx context.Context, emit func(context.Context, Event) error) error
}
