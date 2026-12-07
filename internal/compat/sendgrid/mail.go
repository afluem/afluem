package sendgrid

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/sending"
)

// Limits of SendGrid's mail send.
const (
	MaxPersonalizations = 1000
	MaxRecipients       = 1000
	MaxCategories       = 10
	maxCategoryLen      = 255
	maxCustomArgs       = 10000
	maxBody             = 30 << 20
)

type address struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (a address) String() string {
	return (&mail.Address{Name: a.Name, Address: a.Email}).String()
}

type personalization struct {
	To                  []address         `json:"to"`
	Cc                  []address         `json:"cc"`
	Bcc                 []address         `json:"bcc"`
	From                *address          `json:"from"`
	Subject             *string           `json:"subject"`
	Headers             map[string]string `json:"headers"`
	Substitutions       map[string]string `json:"substitutions"`
	DynamicTemplateData json.RawMessage   `json:"dynamic_template_data"`
	CustomArgs          map[string]string `json:"custom_args"`
	SendAt              *int64            `json:"send_at"`
}

type content struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type attachment struct {
	Content     string `json:"content"`
	Type        string `json:"type"`
	Filename    string `json:"filename"`
	Disposition string `json:"disposition"`
	ContentID   string `json:"content_id"`
}

type setting struct {
	Enable bool `json:"enable"`
}

type asm struct {
	GroupID         int   `json:"group_id"`
	GroupsToDisplay []int `json:"groups_to_display"`
}

// message is SendGrid's POST /v3/mail/send body.
type message struct {
	Personalizations []personalization `json:"personalizations"`
	From             *address          `json:"from"`
	ReplyTo          *address          `json:"reply_to"`
	ReplyToList      []address         `json:"reply_to_list"`
	Subject          string            `json:"subject"`
	Content          []content         `json:"content"`
	Attachments      []attachment      `json:"attachments"`
	TemplateID       string            `json:"template_id"`
	Headers          map[string]string `json:"headers"`
	Categories       []string          `json:"categories"`
	CustomArgs       map[string]string `json:"custom_args"`
	SendAt           *int64            `json:"send_at"`
	BatchID          string            `json:"batch_id"`
	Sections         map[string]string `json:"sections"`
	Asm              *asm              `json:"asm"`
	IPPoolName       string            `json:"ip_pool_name"`
	MailSettings     struct {
		BypassListManagement        *setting `json:"bypass_list_management"`
		BypassUnsubscribeManagement *setting `json:"bypass_unsubscribe_management"`
		Footer                      *setting `json:"footer"`
		SandboxMode                 *setting `json:"sandbox_mode"`
		SpamCheck                   *setting `json:"spam_check"`
	} `json:"mail_settings"`
	TrackingSettings struct {
		SubscriptionTracking *setting `json:"subscription_tracking"`
		Ganalytics           *setting `json:"ganalytics"`
	} `json:"tracking_settings"`
}

// badField is a request SendGrid answers 400 to, about a field.
type badField struct {
	field, message string
}

func (b badField) Error() string { return b.message }

func bad(field, format string, args ...any) error {
	return badField{field: field, message: fmt.Sprintf(format, args...)}
}

// unsupported refuses an option Afluem does not implement, as a 400 that
// links the coverage page.
func (h handler) unsupported(field, what string) error {
	return bad(field, "Afluem does not support %s; see %s%s", what, h.d.Docs, compat.CoveragePage)
}

func enabled(s *setting) bool { return s != nil && s.Enable }

func addresses(field string, as []address) ([]string, error) {
	out := make([]string, 0, len(as))
	for i, a := range as {
		if strings.TrimSpace(a.Email) == "" {
			return nil, bad(fmt.Sprintf("%s.%d.email", field, i), "The email parameter is required.")
		}
		if _, err := mail.ParseAddress(a.Email); err != nil {
			return nil, bad(fmt.Sprintf("%s.%d.email", field, i), "Does not contain a valid address.")
		}
		out = append(out, a.String())
	}
	return out, nil
}

// future reports whether a send_at is later than now; SendGrid sends a
// past send_at at once.
func future(at *int64, now time.Time) bool {
	return at != nil && *at > now.Unix()
}

// emails checks m and returns one sending.Email per personalization.
func (h handler) emails(m message, now time.Time) ([]sending.Email, error) {
	switch {
	case len(m.Personalizations) == 0:
		return nil, bad("personalizations", "The personalizations field is required and must have at least one personalization.")
	case len(m.Personalizations) > MaxPersonalizations:
		return nil, bad("personalizations", "The personalizations field can have at most %d personalizations.", MaxPersonalizations)
	case m.TemplateID != "":
		return nil, h.unsupported("template_id", "templates: send the content")
	case future(m.SendAt, now):
		return nil, h.unsupported("send_at", "scheduled sends: send at the time to send")
	case m.BatchID != "":
		return nil, h.unsupported("batch_id", "batches of scheduled sends")
	case len(m.Sections) > 0:
		return nil, h.unsupported("sections", "sections")
	case enabled(m.MailSettings.Footer):
		return nil, h.unsupported("mail_settings.footer", "the footer setting: put the footer in the content")
	case enabled(m.MailSettings.SpamCheck):
		return nil, h.unsupported("mail_settings.spam_check", "the spam check setting")
	case enabled(m.TrackingSettings.SubscriptionTracking):
		return nil, h.unsupported("tracking_settings.subscription_tracking", "subscription tracking: put the unsubscribe link in the content")
	case enabled(m.TrackingSettings.Ganalytics):
		return nil, h.unsupported("tracking_settings.ganalytics", "Google Analytics tracking")
	case m.ReplyTo != nil && len(m.ReplyToList) > 0:
		return nil, bad("reply_to", "The reply_to and reply_to_list fields cannot both be set.")
	case len(m.Categories) > MaxCategories:
		return nil, bad("categories", "You cannot have more than %d categories per request.", MaxCategories)
	}
	for i, c := range m.Categories {
		if len(c) > maxCategoryLen {
			return nil, bad(fmt.Sprintf("categories.%d", i), "A category cannot be more than %d characters.", maxCategoryLen)
		}
	}
	var html, text string
	for i, c := range m.Content {
		field := fmt.Sprintf("content.%d", i)
		switch {
		case c.Value == "":
			return nil, bad(field+".value", "The content value must be a string at least one character in length.")
		case strings.EqualFold(c.Type, "text/plain"):
			text = c.Value
		case strings.EqualFold(c.Type, "text/html"):
			html = c.Value
		default:
			return nil, h.unsupported(field+".type", "content of type "+strconv.Quote(c.Type)+": send text/plain or text/html")
		}
	}
	if html == "" && text == "" {
		return nil, bad("content", "Unless a valid template_id is provided, the content parameter is required. There must be at least one defined content block.")
	}
	if m.ReplyTo != nil {
		m.ReplyToList = []address{*m.ReplyTo}
	}
	replyTo, err := addresses("reply_to_list", m.ReplyToList)
	if err != nil {
		return nil, err
	}
	files, err := attachments(m.Attachments)
	if err != nil {
		return nil, err
	}
	topic, transactional := "", enabled(m.MailSettings.BypassListManagement) || enabled(m.MailSettings.BypassUnsubscribeManagement)
	if m.Asm != nil {
		if m.Asm.GroupID <= 0 {
			return nil, bad("asm.group_id", "The asm.group_id must be a positive integer.")
		}
		topic = "asm-" + strconv.Itoa(m.Asm.GroupID)
	}
	args := len(argsJSON(m.CustomArgs))
	recipients := 0
	out := make([]sending.Email, 0, len(m.Personalizations))
	for i, p := range m.Personalizations {
		field := fmt.Sprintf("personalizations.%d", i)
		if len(p.To) == 0 {
			return nil, bad(field+".to", "The to array is required for all personalization objects, and must have at least one email object with a valid email address.")
		}
		if future(p.SendAt, now) {
			return nil, h.unsupported(field+".send_at", "scheduled sends: send at the time to send")
		}
		if args+len(argsJSON(p.CustomArgs)) > maxCustomArgs {
			return nil, bad(field+".custom_args", "The custom_args of a personalization and of the message cannot exceed %d bytes.", maxCustomArgs)
		}
		recipients += len(p.To) + len(p.Cc) + len(p.Bcc)
		if recipients > MaxRecipients {
			return nil, bad("personalizations", "The total number of recipients must be at most %d.", MaxRecipients)
		}
		e := sending.Email{
			ReplyTo: replyTo, Subject: m.Subject, HTML: html, Text: text, Attachments: files,
			Topic: topic, Transactional: transactional, Pool: m.IPPoolName, Headers: map[string]string{},
		}
		from := m.From
		if p.From != nil {
			from = p.From
		}
		if from == nil || strings.TrimSpace(from.Email) == "" {
			return nil, bad("from.email", "The from object must be provided for every email send. It is an object that requires the email parameter, but may also contain a name parameter.")
		}
		if _, err := mail.ParseAddress(from.Email); err != nil {
			return nil, bad("from.email", "The from email does not contain a valid address.")
		}
		e.From = from.String()
		if e.To, err = addresses(field+".to", p.To); err != nil {
			return nil, err
		}
		if e.Cc, err = addresses(field+".cc", p.Cc); err != nil {
			return nil, err
		}
		if e.Bcc, err = addresses(field+".bcc", p.Bcc); err != nil {
			return nil, err
		}
		if p.Subject != nil {
			e.Subject = *p.Subject
		}
		if strings.TrimSpace(e.Subject) == "" {
			return nil, bad("subject", "The subject is required. You can get around this requirement if every personalization has a subject defined.")
		}
		for k, v := range m.Headers {
			e.Headers[k] = v
		}
		for k, v := range p.Headers {
			e.Headers[k] = v
		}
		if len(p.Substitutions) > 0 {
			pairs := make([]string, 0, 2*len(p.Substitutions))
			for k, v := range p.Substitutions {
				pairs = append(pairs, k, v)
			}
			r := strings.NewReplacer(pairs...)
			e.Subject, e.HTML, e.Text = r.Replace(e.Subject), r.Replace(e.HTML), r.Replace(e.Text)
		}
		if _, _, err := sending.Compose(e, now); err != nil {
			if invalid, ok := errors.AsType[sending.Invalid](err); ok {
				return nil, bad(field, "%s", invalid.Error())
			}
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func argsJSON(args map[string]string) []byte {
	if len(args) == 0 {
		return nil
	}
	b, _ := json.Marshal(args)
	return b
}

func attachments(as []attachment) ([]sending.Attachment, error) {
	out := make([]sending.Attachment, 0, len(as))
	size := 0
	for i, a := range as {
		field := fmt.Sprintf("attachments.%d", i)
		b, err := base64.StdEncoding.DecodeString(a.Content)
		switch {
		case a.Content == "":
			return nil, bad(field+".content", "The attachment content is required.")
		case err != nil:
			return nil, bad(field+".content", "The attachment content must be base64 encoded.")
		case strings.TrimSpace(a.Filename) == "":
			return nil, bad(field+".filename", "The attachment filename parameter is required.")
		case a.Disposition != "" && a.Disposition != "attachment" && a.Disposition != "inline":
			return nil, bad(field+".disposition", "The disposition must be inline or attachment.")
		case a.Disposition == "inline" && a.ContentID == "":
			return nil, bad(field+".content_id", "The content_id parameter is required for an inline attachment.")
		}
		if size += len(b); size > queue.MaxSize {
			return nil, bad("attachments", "The attachments are larger than 10 MiB.")
		}
		f := sending.Attachment{Filename: a.Filename, ContentType: a.Type, Content: b}
		if a.Disposition == "inline" {
			f.ContentID = a.ContentID
		}
		out = append(out, f)
	}
	return out, nil
}

// read reads the body, gunzipped when the SDK compressed it, answering
// 413 past the guard's limit or the decompressed limit.
func (h handler) read(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	var body io.Reader = r.Body
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip") {
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			h.invalid(w, "", "The request body is not valid gzip.")
			return nil, false
		}
		defer z.Close()
		body = z
	}
	b, err := io.ReadAll(io.LimitReader(body, maxBody+1))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge), len(b) > maxBody:
		h.fail(w, r, compat.Error{Status: http.StatusRequestEntityTooLarge, Code: compat.CodeValidation, Detail: "The request body is too large."})
		return nil, false
	case err != nil:
		h.invalid(w, "", "The request body could not be read.")
		return nil, false
	}
	return b, true
}

// send answers POST /v3/mail/send: 202 with X-Message-Id, the id of the
// first queued message, or 200 in sandbox mode, which checks the request
// and queues nothing. Each personalization is one message; recipients a
// suppression record stops are dropped, as SendGrid drops them.
func (h handler) send(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	compat.Operation(ctx, Name, "sendMail")
	body, ok := h.read(w, r)
	if !ok {
		return
	}
	var m message
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&m); err != nil {
		h.invalid(w, "", "The request body must be a JSON mail send object: "+err.Error())
		return
	}
	now := time.Now()
	emails, err := h.emails(m, now)
	if err != nil {
		h.answer(w, r, err)
		return
	}
	if enabled(m.MailSettings.SandboxMode) {
		w.WriteHeader(http.StatusOK)
		return
	}
	caller, _ := compat.CallerOf(ctx)
	id := ""
	for i, e := range emails {
		res, err := sending.Send(ctx, h.d.Enqueuer, sending.Request{Key: caller.Key, Email: e}, now)
		if errors.Is(err, queue.ErrAllSuppressed) {
			continue
		}
		if err != nil {
			h.sendFailed(w, r, i, e, err)
			return
		}
		for _, a := range res.Data {
			requestlog.NoteOf(ctx).AddMessages(a.ID)
			if id == "" {
				id = a.ID
			}
		}
	}
	if id != "" {
		w.Header().Set("X-Message-Id", id)
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h handler) sendFailed(w http.ResponseWriter, r *http.Request, i int, e sending.Email, err error) {
	if errors.Is(err, queue.ErrUnknownDomain) {
		h.fail(w, r, compat.Error{Status: http.StatusForbidden, Detail: "The from address does not match a verified Sender Identity: " + err.Error()})
		return
	}
	f, ok := sending.FailureOf(err, e.Pool)
	if !ok {
		h.internal(w, r, err)
		return
	}
	if f.Status == http.StatusBadRequest || f.Status == http.StatusUnprocessableEntity {
		h.invalid(w, fmt.Sprintf("personalizations.%d", i), f.Detail)
		return
	}
	code := f.Code
	if f.Status == http.StatusTooManyRequests {
		code = compat.CodeRateLimited
	}
	h.fail(w, r, compat.Error{Status: f.Status, Code: code, Detail: f.Detail, RetryAfter: f.RetryAfter})
}

func (h handler) answer(w http.ResponseWriter, r *http.Request, err error) {
	if b, ok := errors.AsType[badField](err); ok {
		h.invalid(w, b.field, b.message)
		return
	}
	h.internal(w, r, err)
}
