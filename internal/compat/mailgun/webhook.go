package mailgun

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/afluem/afluem/internal/webhooks"
)

// Format renders Afluem's events as Mailgun's webhook events, signed as
// Mailgun signs them: a signature object in the body, the HMAC-SHA256 of
// the timestamp and a random token under the endpoint's signing key, which
// Mailgun's documented verification code checks.
type Format struct{}

var (
	_ webhooks.Format     = Format{}
	_ webhooks.BodySigner = Format{}
)

// Name is mailgun.
func (Format) Name() string { return Name }

// Carries every Afluem event type.
func (Format) Carries(eventType string) bool {
	switch eventType {
	case "message.delivered", "message.deferred", "message.returned", "message.complained",
		"message.unsubscribed", webhooks.TypeOpened, webhooks.TypeClicked:
		return true
	}
	return false
}

// NewSecret is a signing key of 32 random bytes in hex, shown as it is.
func (Format) NewSecret() (string, string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("mailgun: signing key: %w", err)
	}
	key := hex.EncodeToString(b)
	return key, key, nil
}

// Sign is Mailgun's webhook signature: the hex HMAC-SHA256 of timestamp
// and token, concatenated, under key.
func Sign(key, timestamp, token string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(timestamp + token))
	return hex.EncodeToString(mac.Sum(nil))
}

type signature struct {
	Timestamp string `json:"timestamp"`
	Token     string `json:"token"`
	Signature string `json:"signature"`
}

type payload struct {
	Signature signature `json:"signature"`
	EventData item      `json:"event-data"`
}

// eventItem is Mailgun's event-data of e.
func eventItem(e webhooks.Event) (item, error) {
	d := e.Data
	var name, severity string
	switch e.Type {
	case "message.delivered":
		name = eventDelivered
	case "message.deferred":
		name, severity = eventFailed, severityTemporary
	case "message.returned":
		name, severity = eventFailed, severityPermanent
	case "message.complained":
		name = eventComplained
	case "message.unsubscribed":
		name = eventUnsubscribed
	case webhooks.TypeOpened:
		name = eventOpened
	case webhooks.TypeClicked:
		name = eventClicked
	default:
		return item{}, fmt.Errorf("mailgun has no event for %s", e.Type)
	}
	id := d.EventID
	if id == "" {
		id = d.MessageID + "-" + name
	}
	it := newItem(id, name, severity, e.Timestamp, d.Recipient, d.From, d.Subject, d.HeaderMessageID)
	if d.Reply != nil {
		it.DeliveryStatus = &deliveryStatus{Code: d.Reply.Code, EnhancedCode: d.Reply.Enhanced, Message: d.Reply.Text, MXHost: d.Reply.Server}
	}
	switch severity {
	case severityPermanent:
		it.Reason = "bounce"
	case severityTemporary:
		it.Reason = "generic"
	}
	if name == eventOpened || name == eventClicked {
		it.URL, it.IP = d.URL, d.IP
		it.ClientInfo = &clientInfo{UserAgent: d.UserAgent}
	}
	return it, nil
}

// Body is Mailgun's webhook body of e with an empty signature, as the
// delivery detail shows it.
func (Format) Body(e webhooks.Event) ([]byte, error) {
	it, err := eventItem(e)
	if err != nil {
		return nil, err
	}
	return json.Marshal(payload{EventData: it})
}

// SignedBody is Mailgun's webhook body of e, signed at at with a new
// token under secret.
func (Format) SignedBody(e webhooks.Event, _, secret string, at time.Time) ([]byte, error) {
	it, err := eventItem(e)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 25)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("mailgun: token: %w", err)
	}
	token, timestamp := hex.EncodeToString(b), strconv.FormatInt(at.Unix(), 10)
	return json.Marshal(payload{Signature: signature{Timestamp: timestamp, Token: token, Signature: Sign(secret, timestamp, token)}, EventData: it})
}

// Headers are none: the signature is in the body.
func (Format) Headers(string, string, time.Time, []byte) ([]webhooks.Header, error) {
	return nil, nil
}
