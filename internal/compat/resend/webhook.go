package resend

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/afluem/afluem/internal/webhooks"
)

// Format renders Afluem's events as Resend's webhook events, signed as
// Resend signs them: Svix headers over the Standard Webhooks signature,
// which Resend's resend.webhooks.verify and the svix library check.
type Format struct{}

var _ webhooks.Format = Format{}

// eventNames are Resend's event types of Afluem's; Resend has none for
// message.unsubscribed.
var eventNames = map[string]string{
	"message.delivered":  "email.delivered",
	"message.deferred":   "email.delivery_delayed",
	"message.returned":   "email.bounced",
	"message.complained": "email.complained",
	webhooks.TypeOpened:  "email.opened",
	webhooks.TypeClicked: "email.clicked",
}

// Name is resend.
func (Format) Name() string { return Name }

// Carries every event type but message.unsubscribed.
func (Format) Carries(eventType string) bool { return eventNames[eventType] != "" }

// NewSecret is a whsec_ secret, the format Resend's verification takes.
func (Format) NewSecret() (string, string, error) { return webhooks.NewSharedSecret() }

type bounce struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	SubType string `json:"subType"`
}

type click struct {
	IPAddress string `json:"ipAddress"`
	Link      string `json:"link"`
	Timestamp string `json:"timestamp"`
	UserAgent string `json:"userAgent"`
}

type eventData struct {
	EmailID   string   `json:"email_id"`
	CreatedAt string   `json:"created_at"`
	From      string   `json:"from"`
	To        []string `json:"to"`
	Subject   string   `json:"subject"`
	Bounce    *bounce  `json:"bounce,omitempty"`
	Click     *click   `json:"click,omitempty"`
}

type event struct {
	Type      string    `json:"type"`
	CreatedAt string    `json:"created_at"`
	Data      eventData `json:"data"`
}

// bounceType is Resend's type of a return: the provider's label when it
// gave one, else Permanent for a 5xx reply and Transient for a 4xx one.
func bounceType(d webhooks.EventData) string {
	switch {
	case d.BounceType != "":
		return d.BounceType
	case d.Reply != nil && d.Reply.Code >= 500:
		return "Permanent"
	case d.Reply != nil && d.Reply.Code >= 400:
		return "Transient"
	}
	return "Undetermined"
}

// Body is Resend's event of e.
func (Format) Body(e webhooks.Event) ([]byte, error) {
	typ := eventNames[e.Type]
	if typ == "" {
		return nil, fmt.Errorf("resend has no event for %s", e.Type)
	}
	at := e.Timestamp.UTC().Format(time.RFC3339Nano)
	d := e.Data
	out := event{Type: typ, CreatedAt: at, Data: eventData{EmailID: d.MessageID, CreatedAt: at, From: d.From, To: []string{d.Recipient}, Subject: d.Subject}}
	switch e.Type {
	case "message.returned":
		b := &bounce{Type: bounceType(d), SubType: "General"}
		if d.Reply != nil {
			b.Message = d.Reply.Text
		}
		out.Data.Bounce = b
	case webhooks.TypeClicked:
		out.Data.Click = &click{IPAddress: d.IP, Link: d.URL, Timestamp: at, UserAgent: d.UserAgent}
	}
	return json.Marshal(out)
}

// Headers are svix-id, svix-timestamp and svix-signature.
func (Format) Headers(id, secret string, at time.Time, body []byte) ([]webhooks.Header, error) {
	return webhooks.StandardHeaders("svix-", id, secret, at, body)
}
