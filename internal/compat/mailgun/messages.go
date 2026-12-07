package mailgun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/messages"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/sending"
)

// MaxBatch is the most recipients a batch send takes, as Mailgun's.
const MaxBatch = 1000

// MaxTags is the most o:tag values a message takes, as Mailgun's.
const MaxTags = 3

// queued is Mailgun's answer to a send.
const queued = "Queued. Thank you."

// fail is an error of a send, in the shape the route answers it.
type fail struct{ e compat.Error }

func (f fail) Error() string { return f.e.Detail }

func invalid(detail string) error {
	return fail{e: compat.Error{Status: http.StatusBadRequest, Code: compat.CodeValidation, Detail: detail}}
}

func (h handler) unsupported(what string) error {
	return fail{e: compat.Error{Status: http.StatusNotImplemented, Code: compat.CodeNotImplemented,
		Detail: "Afluem does not implement " + what + " of the mailgun API; see " + h.d.Docs + compat.CoveragePage + " for what it covers"}}
}

// form is a send's fields and files, from multipart/form-data or
// application/x-www-form-urlencoded.
type form struct {
	values url.Values
	files  map[string][]*multipart.FileHeader
}

// parse reads r's form, answering 413 past the guard's limit.
func (h handler) parse(w http.ResponseWriter, r *http.Request) (form, bool) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var err error
	out := form{}
	switch kind {
	case "multipart/form-data":
		if err = r.ParseMultipartForm(queue.MaxSize); err == nil { //nolint:gosec // G120: httpapi.Compat caps the body with http.MaxBytesReader at SendBodyLimit
			out = form{values: r.MultipartForm.Value, files: r.MultipartForm.File}
		}
	case "application/x-www-form-urlencoded":
		if err = r.ParseForm(); err == nil {
			out = form{values: r.PostForm}
		}
	default:
		h.invalid(w, r, "the body must be multipart/form-data or application/x-www-form-urlencoded")
		return form{}, false
	}
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			h.fail(w, r, compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: "the request body is too large"})
		} else {
			h.invalid(w, r, "the form could not be read: "+err.Error())
		}
		return form{}, false
	}
	return out, true
}

// list is the addresses of a repeated field whose values may each hold
// several, separated by commas.
func list(f form, field string) ([]string, error) {
	var out []string
	for _, v := range f.values[field] {
		if strings.TrimSpace(v) == "" {
			continue
		}
		as, err := mail.ParseAddressList(v)
		if err != nil {
			return nil, invalid(field + ": " + v + " is not a valid address list")
		}
		for _, a := range as {
			out = append(out, a.String())
		}
	}
	return out, nil
}

var (
	yesNo      = []string{"yes", "no", "true", "false"}
	clicks     = []string{"yes", "no", "true", "false", "htmlonly"}
	tagPattern = regexp.MustCompile(`^[\x20-\x7e]{1,128}$`)
)

// options checks the o: fields. Afluem signs every message, applies the
// domain's open and click tracking and keeps no tags, so it takes the
// options that ask for those and refuses the ones it cannot honor.
func (h handler) options(f form) error {
	names := make([]string, 0, len(f.values))
	for name := range f.values {
		if strings.HasPrefix(name, "o:") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		vs := f.values[name]
		one := strings.ToLower(strings.TrimSpace(vs[len(vs)-1]))
		switch name {
		case "o:tag":
			if len(vs) > MaxTags {
				return invalid("o:tag takes at most 3 tags")
			}
			for _, v := range vs {
				if !tagPattern.MatchString(v) {
					return invalid("o:tag must be 1 to 128 printable ASCII characters")
				}
			}
		case "o:tracking", "o:tracking-opens", "o:dkim", "o:require-tls", "o:skip-verification":
			if !slices.Contains(yesNo, one) {
				return invalid(name + " must be yes, no, true or false")
			}
		case "o:tracking-clicks":
			if !slices.Contains(clicks, one) {
				return invalid(name + " must be yes, no, true, false or htmlonly")
			}
		case "o:testmode":
			if !slices.Contains(yesNo, one) {
				return invalid(name + " must be yes, no, true or false")
			}
			if one == "yes" || one == "true" {
				return h.unsupported("o:testmode: Afluem delivers every message it accepts")
			}
		case "o:deliverytime", "o:deliverytime-optimize-period", "o:time-zone-localize":
			return h.unsupported(name + ": Afluem does not schedule email; send at the time to send")
		default:
			return h.unsupported("the option " + name)
		}
	}
	return nil
}

// templated reports whether f asks for a stored template.
func templated(f form) bool {
	if strings.TrimSpace(f.values.Get("template")) != "" {
		return true
	}
	for name := range f.values {
		if strings.HasPrefix(name, "t:") {
			return true
		}
	}
	return false
}

// message is a send of the form API: the email of each recipient, one
// email for all of them unless the form has recipient-variables.
type message struct {
	emails []sending.Email
}

// toMessage reads a form send into the emails sending.Send takes.
func (h handler) toMessage(f form) (message, error) {
	if templated(f) {
		return message{}, invalid("Afluem does not store templates: send html or text in place of template and t: options")
	}
	if f.values.Get("amp-html") != "" {
		return message{}, h.unsupported("amp-html")
	}
	if err := h.options(f); err != nil {
		return message{}, err
	}
	from := f.values.Get("from")
	if strings.TrimSpace(from) == "" {
		return message{}, invalid("from parameter is missing")
	}
	to, err := list(f, "to")
	if err != nil {
		return message{}, err
	}
	if len(to) == 0 {
		return message{}, invalid("to parameter is missing")
	}
	cc, err := list(f, "cc")
	if err != nil {
		return message{}, err
	}
	bcc, err := list(f, "bcc")
	if err != nil {
		return message{}, err
	}
	base := sending.Email{
		From: from, To: to, Cc: cc, Bcc: bcc, Subject: f.values.Get("subject"),
		Text: f.values.Get("text"), HTML: f.values.Get("html"), Headers: map[string]string{}, Transactional: true,
	}
	vars := map[string]string{}
	for name, vs := range f.values {
		switch {
		case strings.HasPrefix(name, "h:"):
			header := strings.TrimPrefix(name, "h:")
			if strings.EqualFold(header, "Reply-To") {
				base.ReplyTo = append(base.ReplyTo, vs...)
				continue
			}
			base.Headers[header] = vs[len(vs)-1]
		case strings.HasPrefix(name, "v:"):
			vars[strings.TrimPrefix(name, "v:")] = vs[len(vs)-1]
		}
	}
	if len(vars) > 0 {
		for header := range base.Headers {
			if strings.EqualFold(header, "X-Mailgun-Variables") {
				return message{}, invalid("send variables as v: fields or as h:X-Mailgun-Variables, not both")
			}
		}
		b, err := json.Marshal(vars)
		if err != nil {
			return message{}, err
		}
		base.Headers["X-Mailgun-Variables"] = string(b)
	}
	if base.Attachments, err = attachments(f); err != nil {
		return message{}, err
	}
	raw := f.values.Get("recipient-variables")
	if raw == "" {
		return message{emails: []sending.Email{base}}, nil
	}
	return batch(base, raw)
}

// batch is one email per recipient, each with its recipient variables
// substituted for %recipient.<name>% in the subject and bodies, as
// Mailgun's batch sending does.
func batch(base sending.Email, raw string) (message, error) {
	var byAddress map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &byAddress); err != nil {
		return message{}, invalid("recipient-variables must be a JSON object of each recipient's variables")
	}
	if len(base.Cc) > 0 || len(base.Bcc) > 0 {
		return message{}, invalid("cc and bcc are not taken with recipient-variables; add each recipient to to")
	}
	if len(base.To) > MaxBatch {
		return message{}, invalid("a batch send takes at most 1000 recipients")
	}
	lower := map[string]map[string]any{}
	for address, v := range byAddress {
		lower[strings.ToLower(address)] = v
	}
	out := message{}
	for _, to := range base.To {
		a, err := mail.ParseAddress(to)
		if err != nil {
			return message{}, invalid("to: " + to + " is not a valid address")
		}
		var pairs []string
		for name, value := range lower[strings.ToLower(a.Address)] {
			text, ok := value.(string)
			if !ok {
				b, _ := json.Marshal(value)
				text = string(b)
			}
			pairs = append(pairs, "%recipient."+name+"%", text)
		}
		replace := strings.NewReplacer(pairs...)
		e := base
		e.To = []string{to}
		e.Subject, e.Text, e.HTML = replace.Replace(base.Subject), replace.Replace(base.Text), replace.Replace(base.HTML)
		out.emails = append(out.emails, e)
	}
	return out, nil
}

// attachments reads the attachment and inline files; an inline file's
// Content-ID is its filename, as Mailgun's.
func attachments(f form) ([]sending.Attachment, error) {
	var out []sending.Attachment
	budget := queue.MaxSize
	for _, field := range []string{"attachment", "inline"} {
		if len(f.values[field]) > 0 {
			return nil, invalid(field + " must be a file of a multipart/form-data body")
		}
		for _, fh := range f.files[field] {
			file, err := fh.Open()
			if err != nil {
				return nil, invalid(field + ": " + fh.Filename + " could not be read")
			}
			b, err := io.ReadAll(io.LimitReader(file, int64(budget)+1))
			_ = file.Close()
			if err != nil {
				return nil, invalid(field + ": " + fh.Filename + " could not be read")
			}
			if len(b) > budget {
				return nil, fail{e: compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: "the attachments are larger than 10 MiB"}}
			}
			budget -= len(b)
			a := sending.Attachment{Filename: fh.Filename, Content: b}
			if a.Filename == "" {
				a.Filename = "file"
			}
			if kind, _, err := mime.ParseMediaType(fh.Header.Get("Content-Type")); err == nil && kind != "application/octet-stream" {
				a.ContentType = kind
			}
			if field == "inline" {
				a.ContentID = a.Filename
			}
			out = append(out, a)
		}
	}
	return out, nil
}

// sendFailure is the answer to an error of sending.Send or SendRaw.
func sendFailure(err error, res queue.Submitted) error {
	if _, ok := errors.AsType[fail](err); ok {
		return err
	}
	if errors.Is(err, queue.ErrAllSuppressed) {
		return invalid("every recipient is suppressed: " + sending.SuppressedList(res.Suppressed))
	}
	f, ok := sending.FailureOf(err, "")
	if !ok {
		return err
	}
	code := f.Code
	if f.Status == http.StatusTooManyRequests {
		code = compat.CodeRateLimited
	}
	return fail{e: compat.Error{Status: f.Status, Code: code, Detail: f.Detail, RetryAfter: f.RetryAfter}}
}

func (h handler) answer(w http.ResponseWriter, r *http.Request, err error) {
	if f, ok := errors.AsType[fail](err); ok {
		h.fail(w, r, f.e)
		return
	}
	h.internal(w, r, err)
}

// messageID is the Message-ID header of the queued message id, in angle
// brackets, the id Mailgun answers a send with.
func (h handler) messageID(ctx context.Context, id string) (string, error) {
	m, err := messages.Get(ctx, h.d.Pool, id)
	if err != nil {
		return "", fmt.Errorf("mailgun: message %s: %w", id, err)
	}
	if m.HeaderMessageID == nil || *m.HeaderMessageID == "" {
		return "<" + id + ">", nil
	}
	v := strings.TrimSpace(*m.HeaderMessageID)
	if !strings.HasPrefix(v, "<") {
		v = "<" + v + ">"
	}
	return v, nil
}

// queuedAnswer notes the queued messages in the request log and answers
// Mailgun's 200 with the Message-ID of the first.
func (h handler) queuedAnswer(w http.ResponseWriter, r *http.Request, ids []string) {
	for _, id := range ids {
		requestlog.NoteOf(r.Context()).AddMessages(id)
	}
	id, err := h.messageID(r.Context(), ids[0])
	if err != nil {
		h.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "message": queued})
}

func (h handler) sendMessage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	compat.Operation(ctx, Name, "sendMessage")
	if _, ok := h.domain(w, r); !ok {
		return
	}
	f, ok := h.parse(w, r)
	if !ok {
		return
	}
	m, err := h.toMessage(f)
	if err != nil {
		h.answer(w, r, err)
		return
	}
	now := time.Now()
	for _, e := range m.emails {
		if _, _, err := sending.Compose(e, now); err != nil {
			h.answer(w, r, sendFailure(err, queue.Submitted{}))
			return
		}
	}
	caller, _ := compat.CallerOf(ctx)
	var ids []string
	for _, e := range m.emails {
		res, err := sending.Send(ctx, h.d.Enqueuer, sending.Request{Key: caller.Key, Email: e}, now)
		if err != nil {
			h.answer(w, r, sendFailure(err, res))
			return
		}
		for _, a := range res.Data {
			ids = append(ids, a.ID)
		}
	}
	h.queuedAnswer(w, r, ids)
}

func (h handler) sendMIME(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	compat.Operation(ctx, Name, "sendMIME")
	if _, ok := h.domain(w, r); !ok {
		return
	}
	f, ok := h.parse(w, r)
	if !ok {
		return
	}
	if err := h.options(f); err != nil {
		h.answer(w, r, err)
		return
	}
	for name := range f.values {
		if strings.HasPrefix(name, "h:") || strings.HasPrefix(name, "v:") {
			h.answer(w, r, h.unsupported(name+" with messages.mime: write the header into the MIME message"))
			return
		}
	}
	to, err := list(f, "to")
	if err != nil {
		h.answer(w, r, err)
		return
	}
	if len(to) == 0 {
		h.invalid(w, r, "to parameter is missing")
		return
	}
	raw, err := mimeMessage(f)
	if err != nil {
		h.answer(w, r, err)
		return
	}
	caller, _ := compat.CallerOf(ctx)
	res, err := sending.SendRaw(ctx, h.d.Enqueuer, sending.Raw{Key: caller.Key, Message: raw, To: to})
	if err != nil {
		h.answer(w, r, sendFailure(err, res))
		return
	}
	ids := make([]string, len(res.Data))
	for i, a := range res.Data {
		ids[i] = a.ID
	}
	h.queuedAnswer(w, r, ids)
}

// mimeMessage is the message field, a file or a value as mailgun.js
// sends a string.
func mimeMessage(f form) ([]byte, error) {
	if files := f.files["message"]; len(files) > 0 {
		file, err := files[0].Open()
		if err != nil {
			return nil, invalid("message could not be read")
		}
		defer file.Close()
		b, err := io.ReadAll(io.LimitReader(file, int64(queue.MaxSize)+1))
		if err != nil {
			return nil, invalid("message could not be read")
		}
		return b, nil
	}
	if v := f.values.Get("message"); v != "" {
		return []byte(v), nil
	}
	return nil, invalid("message parameter is missing")
}
