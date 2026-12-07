package postmark

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/afluem/afluem/internal/webhooks"
)

// Format renders Afluem's events as Postmark's webhook records and
// authenticates each request with HTTP basic auth, the way Postmark
// authenticates its webhooks. The endpoint's secret is the credentials,
// user:password; Postmark takes them in the URL, Afluem generates them
// and shows them once.
type Format struct{}

var _ webhooks.Format = Format{}

// User is the basic auth user of every postmark endpoint.
const User = "afluem"

// recordTypes are Postmark's RecordType of Afluem's events; Postmark has
// no webhook for a deferral.
var recordTypes = map[string]string{
	"message.delivered":    "Delivery",
	"message.returned":     "Bounce",
	"message.complained":   "SpamComplaint",
	"message.unsubscribed": "SubscriptionChange",
	webhooks.TypeOpened:    "Open",
	webhooks.TypeClicked:   "Click",
}

// Name is postmark.
func (Format) Name() string { return Name }

// Carries every event type but message.deferred.
func (Format) Carries(eventType string) bool { return recordTypes[eventType] != "" }

// NewSecret is afluem:<password>, 32 random bytes in base64url.
func (Format) NewSecret() (string, string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("postmark: secret: %w", err)
	}
	secret := User + ":" + base64.RawURLEncoding.EncodeToString(b)
	return secret, secret, nil
}

// Headers are Authorization: Basic with the endpoint's credentials.
func (Format) Headers(_, secret string, _ time.Time, _ []byte) ([]webhooks.Header, error) {
	return []webhooks.Header{{Name: "Authorization", Value: "Basic " + base64.StdEncoding.EncodeToString([]byte(secret))}}, nil
}

type client struct {
	Name    string `json:"Name"`
	Company string `json:"Company"`
	Family  string `json:"Family"`
}

type geo struct {
	IP string `json:"IP,omitempty"`
}

// Postmark's bounce types for a return.
var (
	hardBounce = bounceKind{"HardBounce", 1, "Hard bounce", "The server was unable to deliver your message (ex: unknown user, mailbox not found).", true}
	softBounce = bounceKind{"SoftBounce", 4096, "Soft bounce/Undeliverable", "Unable to temporarily deliver this message.", false}
	unknown    = bounceKind{"Unknown", 2048, "Unknown type", "Unable to classify the bounce.", false}
	complaint  = bounceKind{"SpamComplaint", 100001, "Spam complaint", "The subscriber explicitly marked this message as spam.", true}
)

type bounceKind struct {
	typ         string
	code        int
	name        string
	description string
	inactive    bool
}

// bounceOf is Postmark's type of a return: the provider's label when it
// gave one, else HardBounce for a 5xx reply and SoftBounce for a 4xx one.
func bounceOf(d webhooks.EventData) bounceKind {
	switch {
	case d.BounceType == "Permanent":
		return hardBounce
	case d.BounceType == "Transient":
		return softBounce
	case d.Reply != nil && d.Reply.Code >= 500:
		return hardBounce
	case d.Reply != nil && d.Reply.Code >= 400:
		return softBounce
	}
	return unknown
}

// Body is Postmark's record of e. Afluem stores no Tag or Metadata, so
// Tag is empty and Metadata an empty object; MessageStream is outbound.
func (Format) Body(e webhooks.Event) ([]byte, error) {
	typ := recordTypes[e.Type]
	if typ == "" {
		return nil, fmt.Errorf("postmark has no record for %s", e.Type)
	}
	at := e.Timestamp.UTC().Format(time.RFC3339Nano)
	d := e.Data
	out := map[string]any{
		"RecordType": typ, "MessageID": d.MessageID, "MessageStream": DefaultStream, "Tag": "", "Metadata": map[string]string{}, "ServerID": 0,
	}
	reply := ""
	if d.Reply != nil {
		reply = d.Reply.Text
	}
	switch typ {
	case "Delivery":
		out["Recipient"], out["DeliveredAt"], out["Details"] = d.Recipient, at, reply
	case "Bounce", "SpamComplaint":
		k := complaint
		if typ == "Bounce" {
			k = bounceOf(d)
		}
		id, _ := strconv.ParseInt(d.EventID, 10, 64)
		for name, v := range map[string]any{
			"ID": id, "Type": k.typ, "TypeCode": k.code, "Name": k.name, "Description": k.description, "Details": reply,
			"Email": d.Recipient, "From": d.From, "BouncedAt": at, "DumpAvailable": false, "Inactive": k.inactive, "CanActivate": false,
			"Subject": d.Subject, "Content": "",
		} {
			out[name] = v
		}
	case "SubscriptionChange":
		for name, v := range map[string]any{
			"ChangedAt": at, "Recipient": d.Recipient, "Origin": "Recipient", "SuppressSending": true, "SuppressionReason": "ManualSuppression",
		} {
			out[name] = v
		}
	case "Open", "Click":
		for name, v := range map[string]any{
			"Recipient": d.Recipient, "ReceivedAt": at, "UserAgent": d.UserAgent, "Client": client{}, "OS": client{}, "Platform": "", "Geo": geo{IP: d.IP},
		} {
			out[name] = v
		}
		if typ == "Open" {
			out["FirstOpen"], out["ReadSeconds"] = false, 0
		} else {
			out["OriginalLink"], out["ClickLocation"] = d.URL, "HTML"
		}
	}
	return json.Marshal(out)
}
