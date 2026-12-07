package postmark

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/messages"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/sending"
)

// MaxBatch is the most messages POST /email/batch takes, as Postmark's.
const MaxBatch = 500

// DefaultStream is Postmark's default transactional message stream; it
// sends from the default IP pool.
const DefaultStream = "outbound"

// defaultPool is the name of the instance's default IP pool.
const defaultPool = "default"

// MaxTag is the longest Tag Postmark takes.
const MaxTag = 1000

type header struct {
	Name  string `json:"Name"`
	Value string `json:"Value"`
}

type attachment struct {
	Name        string  `json:"Name"`
	Content     *string `json:"Content"`
	ContentType string  `json:"ContentType"`
	ContentID   *string `json:"ContentID"`
}

// email is Postmark's POST /email body.
type email struct {
	From          string            `json:"From"`
	To            string            `json:"To"`
	Cc            string            `json:"Cc"`
	Bcc           string            `json:"Bcc"`
	Subject       string            `json:"Subject"`
	Tag           string            `json:"Tag"`
	HTMLBody      string            `json:"HtmlBody"`
	TextBody      string            `json:"TextBody"`
	ReplyTo       string            `json:"ReplyTo"`
	Headers       []header          `json:"Headers"`
	TrackOpens    *bool             `json:"TrackOpens"`
	TrackLinks    string            `json:"TrackLinks"`
	Metadata      map[string]string `json:"Metadata"`
	Attachments   []attachment      `json:"Attachments"`
	MessageStream string            `json:"MessageStream"`
}

// sent is Postmark's answer to one message: ErrorCode 0 when it was
// queued.
type sent struct {
	To          string `json:"To,omitempty"`
	SubmittedAt string `json:"SubmittedAt,omitempty"`
	MessageID   string `json:"MessageID,omitempty"`
	ErrorCode   int    `json:"ErrorCode"`
	Message     string `json:"Message"`
}

// fail is an error of one message, in the shape the route answers it.
type fail struct{ e compat.Error }

func (f fail) Error() string { return f.e.Detail }

func invalid(detail string) error {
	return fail{e: compat.Error{Status: http.StatusUnprocessableEntity, Code: compat.CodeValidation, Detail: detail}}
}

var trackLinks = map[string]bool{"": true, "None": true, "HtmlAndText": true, "HtmlOnly": true, "TextOnly": true}

// recipients splits a comma-separated address field.
func recipients(field, v string) ([]string, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	parser := mail.AddressParser{WordDecoder: new(mime.WordDecoder)}
	list, err := parser.ParseList(v)
	if err != nil {
		return nil, invalid("Invalid '" + field + "' address: '" + v + "'.")
	}
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.String()
	}
	return out, nil
}

// toEmail checks the fields Afluem takes differently from Postmark and
// returns the email sending.Send takes.
func toEmail(e email) (sending.Email, error) {
	to, err := recipients("To", e.To)
	if err != nil {
		return sending.Email{}, err
	}
	cc, err := recipients("Cc", e.Cc)
	if err != nil {
		return sending.Email{}, err
	}
	bcc, err := recipients("Bcc", e.Bcc)
	if err != nil {
		return sending.Email{}, err
	}
	replyTo, err := recipients("ReplyTo", e.ReplyTo)
	if err != nil {
		return sending.Email{}, err
	}
	if len(to)+len(cc)+len(bcc) == 0 {
		return sending.Email{}, invalid("Zero recipients specified")
	}
	if e.HTMLBody == "" && e.TextBody == "" {
		return sending.Email{}, invalid("Provide either email TextBody or HtmlBody or both.")
	}
	if len(e.Tag) > MaxTag {
		return sending.Email{}, invalid(fmt.Sprintf("Tag must be at most %d characters.", MaxTag))
	}
	if !trackLinks[e.TrackLinks] {
		return sending.Email{}, invalid("TrackLinks must be None, HtmlAndText, HtmlOnly or TextOnly.")
	}
	out := sending.Email{
		From: e.From, To: to, Cc: cc, Bcc: bcc, ReplyTo: replyTo, Subject: e.Subject,
		HTML: e.HTMLBody, Text: e.TextBody, Transactional: true,
	}
	if e.MessageStream != "" && e.MessageStream != DefaultStream {
		out.Pool = e.MessageStream
	}
	if len(e.Headers) > 0 {
		out.Headers = make(map[string]string, len(e.Headers))
		for _, h := range e.Headers {
			out.Headers[h.Name] = h.Value
		}
	}
	budget := queue.MaxSize
	for i, a := range e.Attachments {
		if a.Content == nil || a.Name == "" {
			return sending.Email{}, invalid(fmt.Sprintf("Attachments[%d]: Name and Content are required.", i))
		}
		b, err := base64.StdEncoding.DecodeString(*a.Content)
		if err != nil {
			return sending.Email{}, invalid(fmt.Sprintf("Attachments[%d]: Content must be base64.", i))
		}
		if len(b) > budget {
			return sending.Email{}, fail{e: compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: "The attachments are larger than 10 MB."}}
		}
		budget -= len(b)
		f := sending.Attachment{Filename: a.Name, ContentType: a.ContentType, Content: b}
		if a.ContentID != nil {
			f.ContentID = strings.TrimPrefix(*a.ContentID, "cid:")
		}
		out.Attachments = append(out.Attachments, f)
	}
	return out, nil
}

// send sends one message through sending.Send and answers Postmark's
// result of it.
func (h handler) send(ctx context.Context, e email) (sent, error) {
	caller, _ := compat.CallerOf(ctx)
	m, err := toEmail(e)
	if err != nil {
		return sent{}, err
	}
	now := time.Now()
	res, err := sending.Send(ctx, h.d.Enqueuer, sending.Request{Key: caller.Key, Email: m}, now)
	if err != nil {
		return sent{}, failure(err, res, m.Pool)
	}
	for _, q := range res.Data {
		requestlog.NoteOf(ctx).AddMessages(q.ID)
	}
	return sent{To: e.To, SubmittedAt: now.UTC().Format(time.RFC3339Nano), MessageID: res.Data[0].ID, Message: "OK"}, nil
}

// failure is the Postmark error of a send error; an error it does not
// know stays as it is, for the route to answer 500.
func failure(err error, res queue.Submitted, pool string) error {
	switch {
	case errors.Is(err, queue.ErrAllSuppressed):
		addrs := make([]string, len(res.Suppressed))
		for i, s := range res.Suppressed {
			addrs[i] = s.To
		}
		return fail{e: compat.Error{Status: http.StatusUnprocessableEntity, Code: codeInactive,
			Detail: "You tried to send to recipient(s) that have been marked as inactive. Found inactive addresses: " + strings.Join(addrs, ", ") +
				". Inactive recipients are ones that have generated a hard bounce, a spam complaint, or a manual suppression."}}
	case errors.Is(err, ips.ErrPoolNotFound):
		return fail{e: compat.Error{Status: http.StatusUnprocessableEntity, Code: codeStreamNotFound,
			Detail: "The stream provided does not exist on this server: MessageStream names an Afluem IP pool, and there is no pool named " + pool + "."}}
	case errors.Is(err, sending.ErrUnavailable):
		return fail{e: compat.Error{Status: http.StatusServiceUnavailable, Code: codeServiceUnavailable, Detail: err.Error()}}
	}
	f, ok := sending.FailureOf(err, pool)
	if !ok {
		return err
	}
	code := compat.CodeValidation
	if f.Status == http.StatusTooManyRequests {
		code = compat.CodeRateLimited
	}
	return fail{e: compat.Error{Status: f.Status, Code: code, Detail: f.Detail, RetryAfter: f.RetryAfter}}
}

// read reads the body, answering 413 past the guard's limit.
func (h handler) read(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.fail(w, r, compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: "The request exceeded the size limit."})
		} else {
			h.fail(w, r, compat.Error{Status: http.StatusUnprocessableEntity, Code: codeInvalidJSON, Detail: "The request body could not be read."})
		}
		return nil, false
	}
	return b, true
}

func (h handler) sendEmail(w http.ResponseWriter, r *http.Request) {
	compat.Operation(r.Context(), Name, "sendEmail")
	body, ok := h.read(w, r)
	if !ok {
		return
	}
	var e email
	if err := json.Unmarshal(body, &e); err != nil {
		h.fail(w, r, compat.Error{Status: http.StatusUnprocessableEntity, Code: codeInvalidJSON, Detail: "Invalid JSON: " + err.Error()})
		return
	}
	res, err := h.send(r.Context(), e)
	if f, ok := errors.AsType[fail](err); ok {
		h.fail(w, r, f.e)
		return
	}
	if err != nil {
		h.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// sendBatch answers 200 with one result per message, as Postmark does:
// a refused message carries its ErrorCode and Message, the others are
// queued.
func (h handler) sendBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	compat.Operation(ctx, Name, "sendEmailBatch")
	body, ok := h.read(w, r)
	if !ok {
		return
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(body, &raws); err != nil {
		h.fail(w, r, compat.Error{Status: http.StatusUnprocessableEntity, Code: codeInvalidJSON, Detail: "Invalid JSON: the body must be an array of messages."})
		return
	}
	if len(raws) > MaxBatch {
		h.fail(w, r, compat.Error{Status: http.StatusUnprocessableEntity, Code: codeBatchTooLarge, Detail: fmt.Sprintf("You may only send up to %d messages in a single batched request.", MaxBatch)})
		return
	}
	out := make([]sent, 0, len(raws))
	for _, raw := range raws {
		var e email
		if err := json.Unmarshal(raw, &e); err != nil {
			out = append(out, sent{ErrorCode: errInvalidJSON, Message: "Invalid JSON: " + err.Error()})
			continue
		}
		res, err := h.send(ctx, e)
		if f, ok := errors.AsType[fail](err); ok {
			_, code := codeOf(f.e)
			out = append(out, sent{To: e.To, ErrorCode: code, Message: f.e.Detail})
			continue
		}
		if err != nil {
			h.internal(w, r, err)
			return
		}
		out = append(out, res)
	}
	writeJSON(w, http.StatusOK, out)
}

type recipient struct {
	Email string `json:"Email"`
	Name  string `json:"Name"`
}

type messageEvent struct {
	Recipient  string            `json:"Recipient"`
	Type       string            `json:"Type"`
	ReceivedAt string            `json:"ReceivedAt"`
	Details    map[string]string `json:"Details"`
}

// details is Postmark's GET /messages/outbound/{id}/details answer.
type details struct {
	MessageID     string            `json:"MessageID"`
	Tag           string            `json:"Tag"`
	To            []recipient       `json:"To"`
	Cc            []recipient       `json:"Cc"`
	Bcc           []recipient       `json:"Bcc"`
	Recipients    []string          `json:"Recipients"`
	ReceivedAt    string            `json:"ReceivedAt"`
	From          string            `json:"From"`
	Subject       string            `json:"Subject"`
	Attachments   []string          `json:"Attachments"`
	Status        string            `json:"Status"`
	TrackOpens    bool              `json:"TrackOpens"`
	TrackLinks    string            `json:"TrackLinks"`
	Metadata      map[string]string `json:"Metadata"`
	MessageStream string            `json:"MessageStream"`
	Sandboxed     bool              `json:"Sandboxed"`
	Body          string            `json:"Body"`
	MessageEvents []messageEvent    `json:"MessageEvents"`
}

// status is Postmark's Status of a message: Queued until the receiving
// server answers for good, Sent after.
func status(m messages.Message) string {
	switch delivery.State(m.State) {
	case delivery.StateDelivered, delivery.StateBounced, delivery.StateRejected, delivery.StateComplained, delivery.StateUnsubscribed:
		return "Sent"
	}
	return "Queued"
}

// events are the delivery, transient delay or bounce of m, from its last
// reply, then its opens and clicks.
func events(m messages.Message) []messageEvent {
	out := []messageEvent{}
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	if m.LastReplyCode != nil && m.LastReplyAt.Valid {
		reply := strconv.Itoa(int(*m.LastReplyCode))
		if m.LastReplyEnhanced != nil {
			reply += " " + *m.LastReplyEnhanced
		}
		server := ""
		if len(m.Sessions) > 0 {
			server = m.Sessions[len(m.Sessions)-1].Mx
		}
		switch delivery.State(m.State) {
		case delivery.StateDeferred:
			out = append(out, messageEvent{m.Recipient, "Transient", at(m.LastReplyAt.Time), map[string]string{"DeliveryMessage": reply, "DestinationServer": server, "DestinationIP": ""}})
		case delivery.StateBounced, delivery.StateRejected:
			out = append(out, messageEvent{m.Recipient, "Bounced", at(m.LastReplyAt.Time), map[string]string{"Summary": reply, "BounceID": ""}})
		case delivery.StateDelivered, delivery.StateComplained, delivery.StateUnsubscribed:
			out = append(out, messageEvent{m.Recipient, "Delivered", at(m.LastReplyAt.Time), map[string]string{"DeliveryMessage": reply, "DestinationServer": server, "DestinationIP": ""}})
		}
	}
	if m.Engagement != nil {
		for _, e := range m.Engagement.Events {
			switch e.Type {
			case "opened":
				out = append(out, messageEvent{m.Recipient, "Opened", at(e.At.Time), map[string]string{"Summary": "Email opened"}})
			case "clicked":
				link := ""
				if e.Url != nil {
					link = *e.Url
				}
				out = append(out, messageEvent{m.Recipient, "LinkClicked", at(e.At.Time), map[string]string{"Summary": "Link clicked", "Link": link, "ClickLocation": "HTML"}})
			}
		}
	}
	return out
}

func (h handler) getMessage(w http.ResponseWriter, r *http.Request) {
	compat.Operation(r.Context(), Name, "getOutboundMessageDetails")
	if e := compat.Manage(r.Context(), false); e != nil {
		h.fail(w, r, *e)
		return
	}
	id := r.PathValue("id")
	m, err := messages.Get(r.Context(), h.d.Pool, id)
	if errors.Is(err, messages.ErrNotFound) {
		h.fail(w, r, compat.Error{Status: http.StatusUnprocessableEntity, Code: compat.CodeNotFound, Detail: "This message was not found: " + id + "."})
		return
	}
	if err != nil {
		h.internal(w, r, err)
		return
	}
	hs := map[string]string{}
	var list []delivery.Header
	if len(m.Headers) > 0 && json.Unmarshal(m.Headers, &list) == nil {
		for _, hd := range list {
			if _, seen := hs[strings.ToLower(hd.Name)]; !seen {
				hs[strings.ToLower(hd.Name)] = hd.Value
			}
		}
	}
	dec := new(mime.WordDecoder)
	subject, err := dec.DecodeHeader(hs["subject"])
	if err != nil {
		subject = hs["subject"]
	}
	from := hs["from"]
	if from == "" && m.FromAddress != nil {
		from = *m.FromAddress
	}
	if subject == "" && m.Subject != nil {
		subject = *m.Subject
	}
	stream := DefaultStream
	if m.IpPoolName != nil && *m.IpPoolName != "" && *m.IpPoolName != defaultPool {
		stream = *m.IpPoolName
	}
	out := details{
		MessageID: m.ID.String(), To: recipientList(hs["to"]), Cc: recipientList(hs["cc"]), Bcc: []recipient{},
		Recipients: []string{m.Recipient}, ReceivedAt: m.CreatedAt.Time.UTC().Format(time.RFC3339Nano), From: from, Subject: subject,
		Attachments: []string{}, Status: status(m), TrackLinks: "None", Metadata: map[string]string{}, MessageStream: stream,
		MessageEvents: events(m),
	}
	if len(out.To) == 0 {
		out.To = []recipient{{Email: m.Recipient}}
	}
	writeJSON(w, http.StatusOK, out)
}

// recipientList splits a header's addresses into Postmark's recipients.
func recipientList(v string) []recipient {
	out := []recipient{}
	if v == "" {
		return out
	}
	parser := mail.AddressParser{WordDecoder: new(mime.WordDecoder)}
	list, err := parser.ParseList(v)
	if err != nil {
		return append(out, recipient{Email: v})
	}
	for _, a := range list {
		out = append(out, recipient{Email: a.Address, Name: a.Name})
	}
	return out
}
