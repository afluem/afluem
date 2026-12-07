package webhooks

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Format is the shape and signature of the requests an endpoint receives:
// Afluem's own, or a provider's, so the provider's verification code and
// event handlers work unchanged. Deliveries store the Afluem payload; the
// endpoint's format renders it at each try.
type Format interface {
	// Name is the value of the endpoint's format, such as resend.
	Name() string
	// Carries reports whether the format has an event for the Afluem event
	// type; an endpoint never receives a type its format does not carry.
	Carries(eventType string) bool
	// NewSecret makes the signing secret of a new endpoint: the secret
	// the instance seals and signs with, and the value the API shows once,
	// the same for a shared secret, a public key for a key pair.
	NewSecret() (secret, shown string, err error)
	// Body is the request body of e.
	Body(e Event) ([]byte, error)
	// Headers are the headers that sign body, the delivery id's try at
	// at, with secret; Content-Type and User-Agent are the sender's.
	Headers(id, secret string, at time.Time, body []byte) ([]Header, error)
}

// BodySigner is a Format whose signature travels in the body, such as
// Mailgun's: the sender sends SignedBody, the delivery id's try at at
// signed with secret, in place of Body, before it asks Headers.
type BodySigner interface {
	SignedBody(e Event, id, secret string, at time.Time) ([]byte, error)
}

// Event is a stored delivery's payload, the afluem format, parsed.
type Event struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      EventData `json:"data"`
	// Payload is the stored JSON itself.
	Payload []byte `json:"-"`
}

// EventData is the data of an event: the message fields of every type,
// the reply of a delivery, deferral or return, and the link, client and
// machine of an open or click.
type EventData struct {
	EventID         string `json:"event_id"`
	MessageID       string `json:"message_id"`
	Recipient       string `json:"recipient"`
	From            string `json:"from,omitempty"`
	Subject         string `json:"subject,omitempty"`
	HeaderMessageID string `json:"header_message_id,omitempty"`
	Reply           *Reply `json:"reply,omitempty"`
	Category        string `json:"category,omitempty"`
	BounceType      string `json:"bounce_type,omitempty"`
	FeedbackType    string `json:"feedback_type,omitempty"`
	URL             string `json:"url,omitempty"`
	Link            *int   `json:"link,omitempty"`
	UserAgent       string `json:"user_agent,omitempty"`
	IP              string `json:"ip,omitempty"`
	Machine         string `json:"machine,omitempty"`
}

// Reply is the SMTP reply of a delivery event.
type Reply struct {
	Code     int    `json:"code"`
	Enhanced string `json:"enhanced,omitempty"`
	Text     string `json:"text,omitempty"`
	Server   string `json:"server,omitempty"`
}

// ParseEvent reads a stored payload.
func ParseEvent(payload []byte) (Event, error) {
	var e Event
	if err := json.Unmarshal(payload, &e); err != nil {
		return Event{}, fmt.Errorf("webhooks: payload: %w", err)
	}
	e.Payload = payload
	return e, nil
}

// Types are the Afluem event types, in the order the API lists them.
var Types = []string{
	"message.delivered", "message.deferred", "message.returned", "message.complained",
	"message.unsubscribed", TypeOpened, TypeClicked,
}

// FormatAfluem is the instance's own format.
const FormatAfluem = "afluem"

var formats = struct {
	sync.RWMutex
	byName map[string]Format
}{byName: map[string]Format{FormatAfluem: Afluem{}}}

// Register adds a format; a second format with the same name panics.
// Provider packages register theirs from internal/compat/all.
func Register(f Format) {
	formats.Lock()
	defer formats.Unlock()
	if _, ok := formats.byName[f.Name()]; ok {
		panic("webhooks: format " + f.Name() + " registered twice")
	}
	formats.byName[f.Name()] = f
}

// FormatOf returns the format named name.
func FormatOf(name string) (Format, bool) {
	formats.RLock()
	defer formats.RUnlock()
	f, ok := formats.byName[name]
	return f, ok
}

// FormatNames lists the registered formats by name.
func FormatNames() []string {
	formats.RLock()
	defer formats.RUnlock()
	out := make([]string, 0, len(formats.byName))
	for name := range formats.byName {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// carrying lists the formats that carry eventType, so fan-out queues it
// only to endpoints in one of them.
func carrying(eventType string) []string {
	formats.RLock()
	defer formats.RUnlock()
	out := []string{}
	for name, f := range formats.byName {
		if f.Carries(eventType) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// NewSharedSecret is a Standard Webhooks secret: whsec_ and 32 random
// bytes in base64, shown as it is.
func NewSharedSecret() (string, string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("webhooks: secret: %w", err)
	}
	secret := "whsec_" + base64.StdEncoding.EncodeToString(b)
	return secret, secret, nil
}

// Afluem is the instance's own format: the stored payload, signed under
// the Standard Webhooks scheme with webhook-id, webhook-timestamp and
// webhook-signature.
type Afluem struct{}

// Name is afluem.
func (Afluem) Name() string { return FormatAfluem }

// Carries every event type.
func (Afluem) Carries(eventType string) bool { return slices.Contains(Types, eventType) }

// NewSecret is NewSharedSecret.
func (Afluem) NewSecret() (string, string, error) { return NewSharedSecret() }

// Body is the stored payload.
func (Afluem) Body(e Event) ([]byte, error) { return e.Payload, nil }

// Headers sign body under Standard Webhooks.
func (Afluem) Headers(id, secret string, at time.Time, body []byte) ([]Header, error) {
	return StandardHeaders("webhook-", id, secret, at, body)
}

// StandardHeaders are the id, timestamp and signature headers of the
// Standard Webhooks scheme under prefix: webhook- for Standard Webhooks,
// svix- for Svix, which signs the same way.
func StandardHeaders(prefix, id, secret string, at time.Time, body []byte) ([]Header, error) {
	sig, err := Sign(secret, id, at.Unix(), body)
	if err != nil {
		return nil, err
	}
	return []Header{
		{prefix + "id", id}, {prefix + "timestamp", strconv.FormatInt(at.Unix(), 10)}, {prefix + "signature", sig},
	}, nil
}

// BodyOf is the body an endpoint in format receives for a stored payload.
func BodyOf(format string, payload []byte) ([]byte, error) {
	f, ok := FormatOf(format)
	if !ok {
		return nil, fmt.Errorf("webhooks: unknown format %q", format)
	}
	e, err := ParseEvent(payload)
	if err != nil {
		return nil, err
	}
	return f.Body(e)
}
