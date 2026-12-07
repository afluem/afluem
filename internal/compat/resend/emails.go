package resend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/messages"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/sending"
)

// MaxBatch is the most emails POST /emails/batch takes, as Resend's.
const MaxBatch = 100

// list is a Resend field that takes one address or an array.
type list []string

func (l *list) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		*l = nil
		return nil
	}
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*l = list{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("must be a string or an array of strings")
	}
	*l = many
	return nil
}

type attachment struct {
	Content     *string `json:"content"`
	Filename    string  `json:"filename"`
	Path        string  `json:"path"`
	ContentType string  `json:"content_type"`
	ContentID   string  `json:"content_id"`
}

type tag struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// email is Resend's POST /emails body.
type email struct {
	From        string            `json:"from"`
	To          list              `json:"to"`
	Subject     string            `json:"subject"`
	Cc          list              `json:"cc"`
	Bcc         list              `json:"bcc"`
	ReplyTo     list              `json:"reply_to"`
	HTML        string            `json:"html"`
	Text        string            `json:"text"`
	Headers     map[string]string `json:"headers"`
	Attachments []attachment      `json:"attachments"`
	Tags        []tag             `json:"tags"`
	ScheduledAt *string           `json:"scheduled_at"`
	TopicID     *string           `json:"topic_id"`
	Template    json.RawMessage   `json:"template"`
}

var tagPart = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

// fail is an error of one email, in the shape the route answers it.
type fail struct{ e compat.Error }

func (f fail) Error() string { return f.e.Detail }

func invalid(detail string) error {
	return fail{e: compat.Error{Status: http.StatusUnprocessableEntity, Code: compat.CodeValidation, Detail: detail}}
}

// toEmail checks the fields Afluem takes differently from Resend and
// returns the email sending.Send takes, its attachments fetched.
func (h handler) toEmail(ctx context.Context, e email) (sending.Email, error) {
	if e.ScheduledAt != nil && *e.ScheduledAt != "" {
		return sending.Email{}, fail{e: compat.Error{Status: http.StatusNotImplemented, Code: compat.CodeNotImplemented,
			Detail: "Afluem does not schedule email: send without scheduled_at, at the time to send; see " + h.d.Docs + compat.CoveragePage}}
	}
	if len(bytes.TrimSpace(e.Template)) > 0 && !bytes.Equal(bytes.TrimSpace(e.Template), []byte("null")) {
		return sending.Email{}, fail{e: compat.Error{Status: http.StatusNotImplemented, Code: compat.CodeNotImplemented,
			Detail: "Afluem does not store templates: send html or text; see " + h.d.Docs + compat.CoveragePage}}
	}
	for i, t := range e.Tags {
		if !tagPart.MatchString(t.Name) || !tagPart.MatchString(t.Value) {
			return sending.Email{}, invalid(fmt.Sprintf("tags[%d]: name and value must be 1 to 256 ASCII letters, numbers, underscores or dashes", i))
		}
	}
	out := sending.Email{
		From: e.From, To: e.To, Cc: e.Cc, Bcc: e.Bcc, ReplyTo: e.ReplyTo, Subject: e.Subject,
		HTML: e.HTML, Text: e.Text, Headers: e.Headers, Transactional: true,
	}
	if e.TopicID != nil {
		out.Topic = *e.TopicID
	}
	budget := queue.MaxSize
	for i, a := range e.Attachments {
		f, err := h.attachment(ctx, i, a, budget)
		if err != nil {
			return sending.Email{}, err
		}
		budget -= len(f.Content)
		out.Attachments = append(out.Attachments, f)
	}
	return out, nil
}

// attachment decodes a's base64 content or downloads its path, at most
// budget bytes, through the fetch client, which refuses private
// addresses.
func (h handler) attachment(ctx context.Context, i int, a attachment, budget int) (sending.Attachment, error) {
	field := fmt.Sprintf("attachments[%d]", i)
	bad := func(detail string) error {
		return fail{e: compat.Error{Status: http.StatusUnprocessableEntity, Code: codeAttachment, Detail: field + ": " + detail}}
	}
	out := sending.Attachment{Filename: a.Filename, ContentType: a.ContentType, ContentID: a.ContentID}
	switch {
	case a.Content != nil && a.Path != "":
		return out, bad("send content or path, not both")
	case a.Content != nil:
		b, err := base64.StdEncoding.DecodeString(*a.Content)
		if err != nil {
			return out, bad("content must be base64")
		}
		if len(b) > budget {
			return out, fail{e: compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: "the attachments are larger than 10 MiB"}}
		}
		out.Content = b
	case a.Path != "":
		u, err := url.Parse(a.Path)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return out, bad("path must be an http or https URL")
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return out, bad("path must be an http or https URL")
		}
		resp, err := h.d.FetchClient().Do(req) //nolint:gosec // G704: the fetch client refuses private addresses at dial time
		if err != nil {
			return out, bad("path could not be downloaded; it must answer from a public address")
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return out, bad("path answered " + strconv.Itoa(resp.StatusCode) + ", not 200")
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, int64(budget)+1))
		if err != nil {
			return out, bad("path could not be downloaded")
		}
		if len(b) > budget {
			return out, fail{e: compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: "the attachments are larger than 10 MiB"}}
		}
		out.Content = b
		if out.Filename == "" {
			out.Filename = path.Base(u.Path)
		}
		if out.ContentType == "" && path.Ext(out.Filename) == "" {
			if kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err == nil {
				out.ContentType = kind
			}
		}
	default:
		return out, bad("content or path is required")
	}
	if out.Filename == "" || out.Filename == "/" || out.Filename == "." {
		return out, bad("filename is required")
	}
	return out, nil
}

// send sends one email through sending.Send.
func (h handler) send(ctx context.Context, e email, idem string, hash []byte) (queue.Submitted, error) {
	caller, _ := compat.CallerOf(ctx)
	m, err := h.toEmail(ctx, e)
	if err != nil {
		return queue.Submitted{}, err
	}
	res, err := sending.Send(ctx, h.d.Enqueuer, sending.Request{Key: caller.Key, Email: m, Idempotency: idem, Hash: hash}, time.Now())
	if err == nil {
		return res, nil
	}
	switch {
	case errors.Is(err, queue.ErrKeyReused):
		return res, fail{e: compat.Error{Status: http.StatusConflict, Code: codeIdempotencyReused, Detail: strings.TrimPrefix(err.Error(), "queue: ")}}
	case errors.Is(err, queue.ErrKeyBusy):
		return res, fail{e: compat.Error{Status: http.StatusConflict, Code: codeIdempotencyBusy, Detail: strings.TrimPrefix(err.Error(), "queue: ") + "; retry to read its answer"}}
	case errors.Is(err, queue.ErrAllSuppressed):
		return res, invalid("every recipient is suppressed: " + sending.SuppressedList(res.Suppressed))
	case errors.Is(err, queue.ErrUnknownDomain):
		return res, fail{e: compat.Error{Status: http.StatusForbidden, Code: compat.CodeValidation, Detail: err.Error()}}
	}
	f, ok := sending.FailureOf(err, "")
	if !ok {
		return res, err
	}
	code := f.Code
	if f.Status == http.StatusTooManyRequests {
		code = compat.CodeRateLimited
	}
	return res, fail{e: compat.Error{Status: f.Status, Code: code, Detail: f.Detail, RetryAfter: f.RetryAfter}}
}

func (h handler) answer(w http.ResponseWriter, r *http.Request, err error) {
	if f, ok := errors.AsType[fail](err); ok {
		h.fail(w, r, f.e)
		return
	}
	h.internal(w, r, err)
}

// read reads the body, answering 413 past the guard's limit.
func (h handler) read(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.fail(w, r, compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: "the request body is too large"})
		} else {
			h.invalid(w, r, "the request body could not be read")
		}
		return nil, false
	}
	return b, true
}

// idempotencyKey reads the Idempotency-Key header, answering 400 to a
// malformed one.
func (h handler) idempotencyKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	vs, ok := r.Header["Idempotency-Key"]
	if !ok {
		return "", true
	}
	key := strings.Join(vs, ",")
	if err := sending.CheckIdempotencyKey(key); err != nil {
		h.fail(w, r, compat.Error{Status: http.StatusBadRequest, Code: codeIdempotencyKey, Detail: err.Error()})
		return "", false
	}
	return key, true
}

func (h handler) sendEmail(w http.ResponseWriter, r *http.Request) {
	compat.Operation(r.Context(), Name, "sendEmail")
	idem, ok := h.idempotencyKey(w, r)
	if !ok {
		return
	}
	body, ok := h.read(w, r)
	if !ok {
		return
	}
	var e email
	if err := json.Unmarshal(body, &e); err != nil {
		h.invalid(w, r, "the body must be a JSON email: "+err.Error())
		return
	}
	hash := sha256.Sum256(body)
	res, err := h.send(r.Context(), e, idem, hash[:])
	if err != nil {
		h.answer(w, r, err)
		return
	}
	if !res.Replayed {
		for _, m := range res.Data {
			requestlog.NoteOf(r.Context()).AddMessages(m.ID)
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": res.Data[0].ID})
}

type batchError struct {
	Index   int    `json:"index"`
	Message string `json:"message"`
}

func (h handler) sendBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	compat.Operation(ctx, Name, "sendBatch")
	idem, ok := h.idempotencyKey(w, r)
	if !ok {
		return
	}
	mode := r.Header.Get("x-batch-validation")
	if mode != "" && mode != "strict" && mode != "permissive" {
		h.invalid(w, r, "x-batch-validation must be strict or permissive")
		return
	}
	permissive := mode == "permissive"
	body, ok := h.read(w, r)
	if !ok {
		return
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(body, &raws); err != nil {
		h.invalid(w, r, "the body must be a JSON array of emails")
		return
	}
	if len(raws) == 0 || len(raws) > MaxBatch {
		h.invalid(w, r, "a batch holds 1 to 100 emails")
		return
	}
	emails := make([]email, len(raws))
	errs := []batchError{}
	refused := map[int]bool{}
	for i, raw := range raws {
		err := json.Unmarshal(raw, &emails[i])
		if err == nil {
			err = h.check(ctx, emails[i])
		} else {
			err = invalid("the email must be a JSON object: " + err.Error())
		}
		if err == nil {
			continue
		}
		if !permissive {
			h.answer(w, r, prefixed(i, err))
			return
		}
		errs = append(errs, batchError{i, err.Error()})
		refused[i] = true
	}
	data := []map[string]string{}
	for i, e := range emails {
		if refused[i] {
			continue
		}
		key := ""
		if idem != "" {
			sum := sha256.Sum256([]byte(idem))
			key = "batch/" + strconv.Itoa(i) + "/" + hex.EncodeToString(sum[:])
		}
		hash := sha256.Sum256(raws[i])
		res, err := h.send(ctx, e, key, hash[:])
		if err != nil {
			if !permissive {
				h.answer(w, r, prefixed(i, err))
				return
			}
			if _, ok := errors.AsType[fail](err); !ok {
				h.internal(w, r, err)
				return
			}
			errs = append(errs, batchError{i, err.Error()})
			continue
		}
		if !res.Replayed {
			for _, m := range res.Data {
				requestlog.NoteOf(ctx).AddMessages(m.ID)
			}
		}
		data = append(data, map[string]string{"id": res.Data[0].ID})
	}
	if permissive {
		writeJSON(w, http.StatusOK, map[string]any{"data": data, "errors": errs})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

// check validates e without fetching its attachments or queuing it.
func (h handler) check(ctx context.Context, e email) error {
	files := e.Attachments
	e.Attachments = nil
	m, err := h.toEmail(ctx, e)
	if err != nil {
		return err
	}
	for i, a := range files {
		if a.Content == nil && a.Path == "" {
			return invalid(fmt.Sprintf("attachments[%d]: content or path is required", i))
		}
	}
	_, _, err = sending.Compose(m, time.Now())
	if bad, ok := errors.AsType[sending.Invalid](err); ok {
		return invalid(bad.Error())
	}
	return err
}

func prefixed(i int, err error) error {
	if f, ok := errors.AsType[fail](err); ok {
		f.e.Detail = fmt.Sprintf("emails[%d]: %s", i, f.e.Detail)
		return f
	}
	return err
}

// emailObject is Resend's GET /emails/{id} answer.
type emailObject struct {
	Object      string   `json:"object"`
	ID          string   `json:"id"`
	To          []string `json:"to"`
	From        string   `json:"from"`
	CreatedAt   string   `json:"created_at"`
	Subject     string   `json:"subject"`
	HTML        *string  `json:"html"`
	Text        *string  `json:"text"`
	Bcc         []string `json:"bcc"`
	Cc          []string `json:"cc"`
	ReplyTo     []string `json:"reply_to"`
	LastEvent   string   `json:"last_event"`
	ScheduledAt *string  `json:"scheduled_at"`
	MessageID   string   `json:"message_id"`
}

// lastEvent is Resend's last_event of a message: accepted is queued, a
// rejection a bounce, and a delivered message that was opened or clicked
// says so.
func lastEvent(m messages.Message) string {
	switch delivery.State(m.State) {
	case delivery.StateDeferred:
		return "delivery_delayed"
	case delivery.StateBounced, delivery.StateRejected:
		return "bounced"
	case delivery.StateComplained:
		return "complained"
	case delivery.StateDelivered, delivery.StateUnsubscribed:
		switch {
		case m.Engagement != nil && m.Engagement.Clicks > 0:
			return "clicked"
		case m.Engagement != nil && m.Engagement.Opens > 0:
			return "opened"
		}
		return "delivered"
	}
	return "queued"
}

func (h handler) getEmail(w http.ResponseWriter, r *http.Request) {
	if !h.manage(w, r, "getEmail", false) {
		return
	}
	id := r.PathValue("id")
	m, err := messages.Get(r.Context(), h.d.Pool, id)
	if errors.Is(err, messages.ErrNotFound) {
		h.fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: "no email " + id})
		return
	}
	if err != nil {
		h.internal(w, r, err)
		return
	}
	headers := map[string]string{}
	var list []delivery.Header
	if len(m.Headers) > 0 && json.Unmarshal(m.Headers, &list) == nil {
		for _, hd := range list {
			if _, seen := headers[strings.ToLower(hd.Name)]; !seen {
				headers[strings.ToLower(hd.Name)] = hd.Value
			}
		}
	}
	dec := new(mime.WordDecoder)
	decode := func(v string) string {
		if s, err := dec.DecodeHeader(v); err == nil {
			return s
		}
		return v
	}
	out := emailObject{
		Object: "email", ID: m.ID.String(), To: addressList(headers["to"]), From: strings.Join(addressList(headers["from"]), ", "),
		CreatedAt: m.CreatedAt.Time.UTC().Format(time.RFC3339Nano), Subject: decode(headers["subject"]),
		Cc: addressList(headers["cc"]), ReplyTo: addressList(headers["reply-to"]), LastEvent: lastEvent(m),
		MessageID: headers["message-id"],
	}
	if len(out.To) == 0 {
		out.To = []string{m.Recipient}
	}
	if out.From == "" && m.FromAddress != nil {
		out.From = *m.FromAddress
	}
	if out.Subject == "" && m.Subject != nil {
		out.Subject = *m.Subject
	}
	if out.MessageID == "" && m.HeaderMessageID != nil {
		out.MessageID = *m.HeaderMessageID
	}
	writeJSON(w, http.StatusOK, out)
}

// addressList splits a header's addresses; nil for an empty header.
func addressList(v string) []string {
	if v == "" {
		return nil
	}
	parser := mail.AddressParser{WordDecoder: new(mime.WordDecoder)}
	if as, err := parser.ParseList(v); err == nil {
		out := make([]string, len(as))
		for i, a := range as {
			out[i] = a.Address
			if a.Name != "" {
				out[i] = a.Name + " <" + a.Address + ">"
			}
		}
		return out
	}
	return []string{v}
}
