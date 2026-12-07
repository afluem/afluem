package sendgrid

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/afluem/afluem/internal/webhooks"
)

// Headers of SendGrid's Signed Event Webhook.
const (
	SignatureHeader = "X-Twilio-Email-Event-Webhook-Signature"
	TimestampHeader = "X-Twilio-Email-Event-Webhook-Timestamp"
)

// Format renders Afluem's events as SendGrid's Event Webhook: a JSON array
// of one event, signed as SendGrid's Signed Event Webhook, an ECDSA P-256
// signature over the timestamp and the body, so SendGrid's EventWebhook
// helpers verify it with the endpoint's verification key.
type Format struct{}

var _ webhooks.Format = Format{}

// eventNames are SendGrid's event names of Afluem's. Afluem has no event
// for SendGrid's processed and dropped.
var eventNames = map[string]string{
	"message.delivered":    "delivered",
	"message.deferred":     "deferred",
	"message.returned":     "bounce",
	"message.complained":   "spamreport",
	"message.unsubscribed": "unsubscribe",
	webhooks.TypeOpened:    "open",
	webhooks.TypeClicked:   "click",
}

// Name is sendgrid.
func (Format) Name() string { return Name }

// Carries every Afluem event type.
func (Format) Carries(eventType string) bool { return eventNames[eventType] != "" }

// NewSecret is a P-256 key pair: the PKCS #8 private key in base64, which
// the instance seals and signs with, and the public key in base64 DER,
// the verification key SendGrid shows under Mail Settings.
func (Format) NewSecret() (string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("sendgrid: key: %w", err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", fmt.Errorf("sendgrid: key: %w", err)
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", fmt.Errorf("sendgrid: key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(private), base64.StdEncoding.EncodeToString(public), nil
}

type urlOffset struct {
	Index int    `json:"index"`
	Type  string `json:"type"`
}

type event struct {
	Email          string     `json:"email"`
	Timestamp      int64      `json:"timestamp"`
	SMTPID         string     `json:"smtp-id,omitempty"`
	Event          string     `json:"event"`
	SGEventID      string     `json:"sg_event_id"`
	SGMessageID    string     `json:"sg_message_id"`
	Response       string     `json:"response,omitempty"`
	Reason         string     `json:"reason,omitempty"`
	Status         string     `json:"status,omitempty"`
	Type           string     `json:"type,omitempty"`
	URL            string     `json:"url,omitempty"`
	URLOffset      *urlOffset `json:"url_offset,omitempty"`
	UserAgent      string     `json:"useragent,omitempty"`
	IP             string     `json:"ip,omitempty"`
	SGMachineOpen  *bool      `json:"sg_machine_open,omitempty"`
	BounceCategory string     `json:"bounce_classification,omitempty"`
}

// Body is SendGrid's event array of e, with one event.
func (Format) Body(e webhooks.Event) ([]byte, error) {
	name := eventNames[e.Type]
	if name == "" {
		return nil, fmt.Errorf("sendgrid has no event for %s", e.Type)
	}
	d := e.Data
	out := event{
		Email: d.Recipient, Timestamp: e.Timestamp.Unix(), SMTPID: d.HeaderMessageID, Event: name,
		SGEventID: d.EventID, SGMessageID: d.MessageID,
	}
	reply := ""
	if d.Reply != nil {
		reply = strconv.Itoa(d.Reply.Code)
		if d.Reply.Text != "" {
			reply += " " + d.Reply.Text
		}
	}
	switch e.Type {
	case "message.delivered", "message.deferred":
		out.Response = reply
	case "message.returned":
		out.Type, out.Reason, out.BounceCategory = "bounce", reply, d.Category
		if d.Reply != nil {
			out.Status = d.Reply.Enhanced
		}
	case webhooks.TypeOpened:
		out.UserAgent, out.IP = d.UserAgent, d.IP
		machine := d.Machine != ""
		out.SGMachineOpen = &machine
	case webhooks.TypeClicked:
		out.URL, out.UserAgent, out.IP = d.URL, d.UserAgent, d.IP
		if d.Link != nil {
			out.URLOffset = &urlOffset{Index: *d.Link, Type: "html"}
		}
	}
	return json.Marshal([]event{out})
}

// Sign is the X-Twilio-Email-Event-Webhook-Signature of body sent at
// timestamp: the base64 DER ECDSA signature of the SHA-256 of the
// timestamp followed by the body, under the base64 PKCS #8 private key.
func Sign(secret, timestamp string, body []byte) (string, error) {
	der, err := base64.StdEncoding.DecodeString(secret)
	if err != nil {
		return "", fmt.Errorf("sendgrid: key: %w", err)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return "", fmt.Errorf("sendgrid: key: %w", err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return "", errors.New("sendgrid: key: not an ECDSA key")
	}
	sum := sha256.Sum256(append([]byte(timestamp), body...))
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return "", fmt.Errorf("sendgrid: sign: %w", err)
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// Headers are X-Twilio-Email-Event-Webhook-Timestamp and
// X-Twilio-Email-Event-Webhook-Signature.
func (Format) Headers(_, secret string, at time.Time, body []byte) ([]webhooks.Header, error) {
	ts := strconv.FormatInt(at.Unix(), 10)
	sig, err := Sign(secret, ts, body)
	if err != nil {
		return nil, err
	}
	return []webhooks.Header{{Name: TimestampHeader, Value: ts}, {Name: SignatureHeader, Value: sig}}, nil
}
