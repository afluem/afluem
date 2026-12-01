// Package ses is the Amazon SES provider plugin: it parses the events SES
// publishes and reads them from the SQS queue of a connection in Observe
// mode. It never sends mail and never changes anything in AWS; its only
// write is deleting a message from its own queue after the event is stored.
package ses

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/bounce"

	"github.com/afluem/afluem/internal/delivery"
)

// Name is the provider name events carry in delivery.Event.Source.
const Name = "ses"

// ErrNotEvent reports a queue message that is not an SES event, an SNS
// notification carrying one, or an EventBridge event carrying one.
var ErrNotEvent = errors.New("ses: not an SES event")

// MaxBodyBytes is the largest message body Parse reads, the SQS limit.
const MaxBodyBytes = 1 << 20

const maxEnvelopes = 2

type envelope struct {
	Type             string          `json:"Type"`
	Message          *string         `json:"Message"`
	DetailType       string          `json:"detail-type"`
	Detail           json.RawMessage `json:"detail"`
	EventType        string          `json:"eventType"`
	NotificationType string          `json:"notificationType"`
}

type recipientStatus struct {
	EmailAddress   string `json:"emailAddress"`
	Action         string `json:"action"`
	Status         string `json:"status"`
	DiagnosticCode string `json:"diagnosticCode"`
}

type sesEvent struct {
	EventType        string `json:"eventType"`
	NotificationType string `json:"notificationType"`
	Mail             struct {
		Timestamp   string              `json:"timestamp"`
		MessageID   string              `json:"messageId"`
		Destination []string            `json:"destination"`
		SourceArn   string              `json:"sourceArn"`
		Tags        map[string][]string `json:"tags"`
		Source      string              `json:"source"`
		Headers     []delivery.Header   `json:"headers"`
		Common      struct {
			Subject   string `json:"subject"`
			MessageID string `json:"messageId"`
		} `json:"commonHeaders"`
	} `json:"mail"`
	Bounce *struct {
		BounceType        string            `json:"bounceType"`
		BounceSubType     string            `json:"bounceSubType"`
		BouncedRecipients []recipientStatus `json:"bouncedRecipients"`
		Timestamp         string            `json:"timestamp"`
		RemoteMtaIP       string            `json:"remoteMtaIp"`
	} `json:"bounce"`
	Complaint *struct {
		ComplainedRecipients []struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"complainedRecipients"`
		Timestamp             string `json:"timestamp"`
		ComplaintFeedbackType string `json:"complaintFeedbackType"`
	} `json:"complaint"`
	Delivery *struct {
		Timestamp    string   `json:"timestamp"`
		Recipients   []string `json:"recipients"`
		SMTPResponse string   `json:"smtpResponse"`
		RemoteMtaIP  string   `json:"remoteMtaIp"`
	} `json:"delivery"`
	DeliveryDelay *struct {
		Timestamp         string            `json:"timestamp"`
		DelayType         string            `json:"delayType"`
		DelayedRecipients []recipientStatus `json:"delayedRecipients"`
		RemoteMtaIP       string            `json:"remoteMtaIp"`
	} `json:"deliveryDelay"`
	Reject *struct {
		Reason string `json:"reason"`
	} `json:"reject"`
	Failure *struct {
		ErrorMessage string `json:"errorMessage"`
	} `json:"failure"`
}

// Parse reads one queue message body and returns its events for the
// connection, one per recipient. The body is an SES event publishing
// record (eventType) or an SES notification (notificationType), either as
// is (SNS raw delivery), inside an SNS envelope (Type Notification, the
// record in Message) or inside an EventBridge event (detail-type, the
// record in detail).
//
// Send, Delivery, Bounce, Complaint, DeliveryDelay, Reject and Rendering
// Failure become events. Open, Click and Subscription return no events and
// no error. Anything else, including an SNS subscription confirmation,
// returns an error wrapping ErrNotEvent; errors name fields and types,
// never addresses.
func Parse(body []byte, connectionID string) ([]delivery.Event, error) {
	if len(body) > MaxBodyBytes {
		return nil, fmt.Errorf("%w: body is %d bytes, limit %d", ErrNotEvent, len(body), MaxBodyBytes)
	}
	for range maxEnvelopes + 1 {
		var env envelope
		if err := json.Unmarshal(body, &env); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNotEvent, err)
		}
		switch {
		case env.EventType != "" || env.NotificationType != "":
			return parseRecord(body, connectionID)
		case env.Type == "Notification" && env.Message != nil:
			body = []byte(*env.Message)
		case env.Type != "":
			return nil, fmt.Errorf("%w: SNS message type %q", ErrNotEvent, env.Type)
		case env.DetailType != "" && len(env.Detail) > 0:
			body = env.Detail
		default:
			return nil, fmt.Errorf("%w: no eventType, notificationType, SNS Type or EventBridge detail", ErrNotEvent)
		}
	}
	return nil, fmt.Errorf("%w: more than %d nested envelopes", ErrNotEvent, maxEnvelopes)
}

func parseRecord(body []byte, connectionID string) ([]delivery.Event, error) {
	var r sesEvent
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotEvent, err)
	}
	kind := cmp.Or(r.EventType, r.NotificationType)
	if r.Mail.MessageID == "" {
		return nil, fmt.Errorf("%w: %s without mail.messageId", ErrNotEvent, kind)
	}
	b := builder{connectionID: connectionID, kind: kind, messageID: r.Mail.MessageID}
	b.region, b.identity = identityOf(r.Mail.SourceArn)
	b.mail = delivery.Mail{From: r.Mail.Source, Subject: r.Mail.Common.Subject, HeaderMessageID: r.Mail.Common.MessageID, Headers: r.Mail.Headers}
	if sent, err := time.Parse(time.RFC3339Nano, r.Mail.Timestamp); err == nil {
		b.mail.SentAt = sent.UTC()
	}
	if sets := r.Mail.Tags["ses:configuration-set"]; len(sets) > 0 {
		b.configurationSet = sets[0]
	}
	switch kind {
	case "Send":
		return b.each(r.Mail.Destination, r.Mail.Timestamp, func(*delivery.Event, int) {}, delivery.TypeAccepted)
	case "Delivery":
		if r.Delivery == nil {
			return nil, b.missing("delivery")
		}
		d := r.Delivery
		reply := replyOf(d.SMTPResponse, d.RemoteMtaIP)
		addrs := d.Recipients
		if len(addrs) == 0 {
			addrs = r.Mail.Destination
		}
		return b.each(addrs, d.Timestamp, func(e *delivery.Event, _ int) {
			e.Reply = reply
		}, delivery.TypeDelivered)
	case "Bounce":
		if r.Bounce == nil {
			return nil, b.missing("bounce")
		}
		bo := r.Bounce
		return b.statuses(bo.BouncedRecipients, bo.Timestamp, bo.RemoteMtaIP, bounce.ActionFailed, delivery.TypeBounced, func(e *delivery.Event) {
			e.BounceType, e.BounceSubType = bo.BounceType, bo.BounceSubType
		})
	case "DeliveryDelay":
		if r.DeliveryDelay == nil {
			return nil, b.missing("deliveryDelay")
		}
		dd := r.DeliveryDelay
		return b.statuses(dd.DelayedRecipients, dd.Timestamp, dd.RemoteMtaIP, bounce.ActionDelayed, delivery.TypeDeferred, func(e *delivery.Event) {
			e.BounceSubType = dd.DelayType
		})
	case "Complaint":
		if r.Complaint == nil {
			return nil, b.missing("complaint")
		}
		c := r.Complaint
		addrs := make([]string, len(c.ComplainedRecipients))
		for i, cr := range c.ComplainedRecipients {
			addrs[i] = cr.EmailAddress
		}
		return b.each(addrs, c.Timestamp, func(e *delivery.Event, _ int) {
			e.FeedbackType = c.ComplaintFeedbackType
		}, delivery.TypeComplained)
	case "Reject":
		reason := ""
		if r.Reject != nil {
			reason = r.Reject.Reason
		}
		return b.each(r.Mail.Destination, r.Mail.Timestamp, func(e *delivery.Event, _ int) {
			e.Reply.Text = reason
		}, delivery.TypeRejected)
	case "Rendering Failure":
		text := ""
		if r.Failure != nil {
			text = r.Failure.ErrorMessage
		}
		return b.each(r.Mail.Destination, r.Mail.Timestamp, func(e *delivery.Event, _ int) {
			e.Reply.Text = text
		}, delivery.TypeRejected)
	case "Open", "Click", "Subscription":
		return nil, nil
	}
	return nil, fmt.Errorf("%w: unsupported event type %q", ErrNotEvent, kind)
}

type builder struct {
	connectionID     string
	kind             string
	messageID        string
	region           string
	identity         string
	configurationSet string
	mail             delivery.Mail
}

// identityOf returns the region and the identity name of an SES identity
// ARN, arn:aws:ses:<region>:<account>:identity/<name>, or "" for each
// part it cannot read.
func identityOf(arn string) (region, identity string) {
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) != 6 || parts[0] != "arn" || parts[2] != "ses" {
		return "", ""
	}
	name, ok := strings.CutPrefix(parts[5], "identity/")
	if !ok {
		return parts[3], ""
	}
	return parts[3], name
}

func (b builder) missing(field string) error {
	return fmt.Errorf("%w: %s without %s", ErrNotEvent, b.kind, field)
}

func (b builder) each(addrs []string, timestamp string, fill func(*delivery.Event, int), typ delivery.Type) ([]delivery.Event, error) {
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: %s without recipients", ErrNotEvent, b.kind)
	}
	at, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return nil, fmt.Errorf("%w: %s timestamp is not RFC 3339", ErrNotEvent, b.kind)
	}
	events := make([]delivery.Event, 0, len(addrs))
	for i, addr := range addrs {
		rcpt := strings.ToLower(strings.TrimSpace(addr))
		if rcpt == "" {
			return nil, fmt.Errorf("%w: %s recipient %d is empty", ErrNotEvent, b.kind, i+1)
		}
		e := delivery.Event{
			Key:               key(b.messageID, b.kind, rcpt, timestamp),
			Source:            Name,
			ConnectionID:      b.connectionID,
			At:                at.UTC(),
			ProviderMessageID: b.messageID,
			Recipient:         rcpt,
			Type:              typ,
			Region:            b.region,
			Identity:          b.identity,
			ConfigurationSet:  b.configurationSet,
			Mail:              b.mail,
		}
		fill(&e, i)
		events = append(events, e)
	}
	return events, nil
}

func (b builder) statuses(rs []recipientStatus, timestamp, remoteMTA string, action bounce.Action, typ delivery.Type, fill func(*delivery.Event)) ([]delivery.Event, error) {
	addrs := make([]string, len(rs))
	for i, r := range rs {
		addrs[i] = r.EmailAddress
	}
	return b.each(addrs, timestamp, func(e *delivery.Event, i int) {
		e.Reply, e.Classification = classify(rs[i], action, remoteMTA)
		fill(e)
	}, typ)
}

func key(messageID, kind, recipient, timestamp string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{Name, messageID, kind, recipient, timestamp}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func replyOf(text, remoteMTA string) delivery.Reply {
	out := delivery.Reply{Text: text, RemoteMTA: remoteMTA}
	if r, err := bounce.ParseReply(text); err == nil {
		out.Code, out.Text = r.Code, r.Text()
		if !r.Status.IsZero() {
			out.Enhanced = r.Status.String()
		}
	}
	return out
}

func classify(rs recipientStatus, defaultAction bounce.Action, remoteMTA string) (delivery.Reply, delivery.Classification) {
	rcpt := bounce.Recipient{Action: bounce.Action(cmp.Or(strings.ToLower(rs.Action), string(defaultAction)))}
	if st, err := bounce.ParseStatus(strings.TrimSpace(rs.Status)); err == nil {
		rcpt.Status = st
	}
	reply := delivery.Reply{Text: rs.DiagnosticCode, RemoteMTA: remoteMTA}
	typ, text, ok := strings.Cut(rs.DiagnosticCode, ";")
	if !ok {
		typ, text = "smtp", rs.DiagnosticCode
	}
	text = strings.TrimSpace(text)
	if strings.EqualFold(strings.TrimSpace(typ), "smtp") {
		if r, err := bounce.ParseReply(text); err == nil {
			rcpt.Diagnostic = bounce.Diagnostic{Type: "smtp", Text: text, Reply: &r}
			reply.Code, reply.Text = r.Code, r.Text()
			if !r.Status.IsZero() {
				reply.Enhanced = r.Status.String()
			}
		}
	}
	if reply.Enhanced == "" && !rcpt.Status.IsZero() {
		reply.Enhanced = rcpt.Status.String()
	}
	res := rcpt.Classify()
	c := delivery.Classification{
		Failure:      res.Failure,
		Category:     res.Category,
		Retry:        res.Retry,
		Suppression:  res.Suppression,
		RulesVersion: res.RulesVersion,
	}
	for _, ev := range res.Basis {
		if ev.Source != bounce.SourceDSNAction && ev.Source != bounce.SourceStage && strings.Contains(ev.Value, ".") {
			c.Code = ev.Value
			break
		}
	}
	if c.Code == "" && res.Category != bounce.CategoryUnknown && reply.Code != 0 {
		c.Code = strconv.Itoa(reply.Code)
	}
	return reply, c
}
