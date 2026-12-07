package mailgun

import (
	"encoding/base64"
	"math"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/messages"
	"github.com/afluem/afluem/internal/store"
)

// item is a Mailgun event, as the events API lists it and a webhook
// carries it in event-data.
type item struct {
	ID              string          `json:"id"`
	Event           string          `json:"event"`
	Timestamp       float64         `json:"timestamp"`
	LogLevel        string          `json:"log-level"`
	Severity        string          `json:"severity,omitempty"`
	Reason          string          `json:"reason,omitempty"`
	Recipient       string          `json:"recipient"`
	RecipientDomain string          `json:"recipient-domain"`
	Envelope        envelope        `json:"envelope"`
	Message         itemMessage     `json:"message"`
	DeliveryStatus  *deliveryStatus `json:"delivery-status,omitempty"`
	URL             string          `json:"url,omitempty"`
	IP              string          `json:"ip,omitempty"`
	ClientInfo      *clientInfo     `json:"client-info,omitempty"`
	Tags            []string        `json:"tags"`
	UserVariables   map[string]any  `json:"user-variables"`
}

type envelope struct {
	Sender    string `json:"sender,omitempty"`
	Targets   string `json:"targets"`
	Transport string `json:"transport"`
}

type itemMessage struct {
	Headers map[string]string `json:"headers"`
}

type deliveryStatus struct {
	Code         int    `json:"code"`
	EnhancedCode string `json:"enhanced-code,omitempty"`
	Message      string `json:"message"`
	Description  string `json:"description"`
	MXHost       string `json:"mx-host,omitempty"`
}

type clientInfo struct {
	UserAgent string `json:"user-agent"`
}

// Mailgun's event names and failure severities.
const (
	eventAccepted     = "accepted"
	eventDelivered    = "delivered"
	eventFailed       = "failed"
	eventOpened       = "opened"
	eventClicked      = "clicked"
	eventUnsubscribed = "unsubscribed"
	eventComplained   = "complained"
	severityTemporary = "temporary"
	severityPermanent = "permanent"
)

// newItem is an event of a message to recipient from from, with the
// level Mailgun gives its name and severity.
func newItem(id, event, severity string, at time.Time, recipient, from, subject, messageID string) item {
	level := "info"
	switch {
	case severity == severityTemporary || event == eventComplained:
		level = "warn"
	case severity == severityPermanent:
		level = "error"
	}
	_, domain, _ := strings.Cut(recipient, "@")
	headers := map[string]string{"to": recipient, "message-id": bare(messageID)}
	if from != "" {
		headers["from"] = from
	}
	if subject != "" {
		headers["subject"] = subject
	}
	return item{
		ID: id, Event: event, Severity: severity, LogLevel: level, Timestamp: math.Round(float64(at.UnixMicro())) / 1e6,
		Recipient: recipient, RecipientDomain: strings.ToLower(domain), Envelope: envelope{Sender: from, Targets: recipient, Transport: "smtp"},
		Message: itemMessage{Headers: headers}, Tags: []string{}, UserVariables: map[string]any{},
	}
}

// bare is a Message-ID without its angle brackets, as Mailgun's events
// carry it.
func bare(id string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(id), "<"), ">")
}

// outcome is the event and severity of a message's state; accepted for a
// message still queued.
func outcome(state string) (string, string) {
	switch delivery.State(state) {
	case delivery.StateDelivered:
		return eventDelivered, ""
	case delivery.StateDeferred:
		return eventFailed, severityTemporary
	case delivery.StateBounced, delivery.StateRejected:
		return eventFailed, severityPermanent
	case delivery.StateComplained:
		return eventComplained, ""
	case delivery.StateUnsubscribed:
		return eventUnsubscribed, ""
	}
	return eventAccepted, ""
}

// statesOf are the message states whose events are of the names; nil
// selects every state.
func statesOf(names []string, severity string) []string {
	var out []string
	for _, name := range names {
		switch name {
		case eventAccepted:
			return nil
		case eventDelivered:
			out = append(out, string(delivery.StateDelivered))
		case eventFailed:
			if severity != severityPermanent {
				out = append(out, string(delivery.StateDeferred))
			}
			if severity != severityTemporary {
				out = append(out, string(delivery.StateBounced), string(delivery.StateRejected))
			}
		case eventComplained:
			out = append(out, string(delivery.StateComplained))
		case eventUnsubscribed:
			out = append(out, string(delivery.StateUnsubscribed))
		}
	}
	return out
}

// rowItems are the events of a stored message: accepted when it was
// queued, and the event of its state once it has one.
func rowItems(m store.ListMessagesNewestRow) []item {
	id := m.ID.String()
	recipient, from, subject, messageID := m.Recipient, store.Deref(m.FromAddress), store.Deref(m.Subject), store.Deref(m.HeaderMessageID)
	out := []item{newItem(id+"-accepted", eventAccepted, "", m.CreatedAt.Time, recipient, from, subject, messageID)}
	event, severity := outcome(m.State)
	if event == eventAccepted {
		return out
	}
	at := m.LastEventAt.Time
	if m.LastReplyAt.Valid {
		at = m.LastReplyAt.Time
	}
	it := newItem(id+"-"+event, event, severity, at, recipient, from, subject, messageID)
	if m.LastReplyCode != nil {
		it.DeliveryStatus = &deliveryStatus{Code: int(*m.LastReplyCode), EnhancedCode: store.Deref(m.LastReplyEnhanced)}
	}
	switch severity {
	case severityPermanent:
		it.Reason = "bounce"
	case severityTemporary:
		it.Reason = "generic"
	}
	return append(out, it)
}

// MaxEvents is the most messages a page of events reads, as Mailgun's
// limit.
const MaxEvents = 300

// eventFilters are the events API's filters Afluem reads; the others
// Mailgun takes answer 501.
var eventFilters = []string{"begin", "end", "ascending", "limit", "event", "message-id", "recipient", "severity", "offset"}

// eventQuery is a page of the events API.
type eventQuery struct {
	values     url.Values
	begin, end time.Time
	ascending  bool
	limit      int
	offset     int
	events     []string
	severity   string
	messageID  string
	recipient  string
}

// date reads Mailgun's RFC 2822 date or Unix time.
func date(v string) (time.Time, bool) {
	if f, err := strconv.ParseFloat(v, 64); err == nil {
		return time.UnixMicro(int64(f * 1e6)), true
	}
	t, err := mail.ParseDate(v)
	return t, err == nil
}

func (h handler) eventQuery(values url.Values, now time.Time) (eventQuery, error) {
	for name := range values {
		if !slices.Contains(eventFilters, name) {
			return eventQuery{}, h.unsupported("the events filter " + name)
		}
	}
	q := eventQuery{values: values, begin: time.Unix(0, 0), end: now.Add(time.Minute), limit: 100}
	if v := values.Get("begin"); v != "" {
		t, ok := date(v)
		if !ok {
			return q, invalid("begin must be an RFC 2822 date or a Unix time")
		}
		q.begin = t
	}
	if v := values.Get("end"); v != "" {
		t, ok := date(v)
		if !ok {
			return q, invalid("end must be an RFC 2822 date or a Unix time")
		}
		q.end = t
	}
	if q.end.Before(q.begin) {
		q.begin, q.end = q.end, q.begin
	}
	switch values.Get("ascending") {
	case "yes":
		q.ascending = true
	case "", "no":
	default:
		return q, invalid("ascending must be yes or no")
	}
	if v := values.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxEvents {
			return q, invalid("limit must be 1 to 300")
		}
		q.limit = n
	}
	if v := values.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > math.MaxInt32-MaxEvents {
			return q, invalid("the page is not one this API answered")
		}
		q.offset = n
	}
	for name := range strings.SplitSeq(values.Get("event"), " OR ") {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		if !slices.Contains([]string{eventAccepted, eventDelivered, eventFailed, eventOpened, eventClicked, eventUnsubscribed, eventComplained}, name) {
			return q, invalid("event must be accepted, delivered, failed, opened, clicked, unsubscribed or complained, or several joined by OR")
		}
		if name == eventOpened || name == eventClicked {
			return q, h.unsupported("the events of type " + name + ": read opens and clicks through webhooks")
		}
		q.events = append(q.events, name)
	}
	switch q.severity = values.Get("severity"); q.severity {
	case "", severityTemporary, severityPermanent:
	default:
		return q, invalid("severity must be temporary or permanent")
	}
	q.messageID, q.recipient = bare(values.Get("message-id")), strings.TrimSpace(values.Get("recipient"))
	return q, nil
}

// wants reports whether q keeps it.
func (q eventQuery) wants(it item) bool {
	if len(q.events) > 0 && !slices.Contains(q.events, it.Event) {
		return false
	}
	if q.severity != "" && it.Severity != q.severity {
		return false
	}
	return q.recipient == "" || strings.EqualFold(it.Recipient, q.recipient)
}

// page is the URL of q's page from offset, ascending or not, as Mailgun's
// paging links name a page: its last path segment.
func (q eventQuery) page(r *http.Request, offset int, ascending bool) string {
	v := url.Values{}
	for name, vs := range q.values {
		v[name] = vs
	}
	v.Set("offset", strconv.Itoa(offset))
	v.Set("ascending", "no")
	if ascending {
		v.Set("ascending", "yes")
	}
	scheme := "https"
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
		scheme = "http"
	}
	return scheme + "://" + r.Host + compat.Prefix + Name + "/v3/" + r.PathValue("domain") + "/events/" + base64.RawURLEncoding.EncodeToString([]byte(v.Encode()))
}

func (h handler) listEvents(w http.ResponseWriter, r *http.Request) {
	if !h.Manage(w, r, "listEvents", false) {
		return
	}
	domain, ok := h.domain(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	if page := r.PathValue("page"); page != "" {
		b, err := base64.RawURLEncoding.DecodeString(page)
		if err == nil {
			values, err = url.ParseQuery(string(b))
		}
		if err != nil || !values.Has("offset") {
			h.Fail(w, r, invalid("the page is not one this API answered"))
			return
		}
	}
	q, err := h.eventQuery(values, time.Now())
	if err != nil {
		h.Fail(w, r, err)
		return
	}
	term := q.messageID
	if term == "" {
		term = q.recipient
	}
	rows, _, err := messages.Page(r.Context(), h.Pool, messages.Filter{
		From: q.begin, To: q.end, SendingDomains: []string{domain}, States: statesOf(q.events, q.severity), Term: term, OldestFirst: q.ascending,
	}, q.offset, q.limit)
	if err != nil {
		h.Fail(w, r, err)
		return
	}
	items := []item{}
	for _, m := range rows {
		its := rowItems(m)
		if !q.ascending {
			slices.Reverse(its)
		}
		for _, it := range its {
			if q.wants(it) {
				items = append(items, it)
			}
		}
	}
	compat.WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"paging": map[string]string{
			"first":    q.page(r, 0, q.ascending),
			"last":     q.page(r, 0, !q.ascending),
			"next":     q.page(r, q.offset+q.limit, q.ascending),
			"previous": q.page(r, max(0, q.offset-q.limit), q.ascending),
		},
	})
}
