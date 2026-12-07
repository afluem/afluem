// Package sendgrid serves the SendGrid v3 API under /compat/sendgrid/, so
// code that uses an official SendGrid SDK sends through Afluem with only
// its base URL and API key changed. Mail goes through sending.Send, one
// message per personalization; reading a message through
// internal/messages; the bounce, block, spam report and unsubscribe lists
// through internal/suppressions. Every other route answers 501 in
// SendGrid's error shape. Its webhook format renders Afluem's events as
// SendGrid's Event Webhook, signed as SendGrid's Signed Event Webhook.
package sendgrid

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/webhooks"
)

// Name is the provider's path segment.
const Name = "sendgrid"

// Provider is the SendGrid v3 API.
type Provider struct{}

var _ compat.Provider = Provider{}

// Name is sendgrid.
func (Provider) Name() string { return Name }

// Credential reads the key from Authorization: Bearer, as SendGrid's SDKs
// send it.
func (Provider) Credential(r *http.Request) (string, bool) {
	scheme, key, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	key = strings.TrimSpace(key)
	if !ok || !strings.EqualFold(scheme, "Bearer") || key == "" {
		return "", false
	}
	return key, true
}

// Sends reports whether r is POST /v3/mail/send.
func (Provider) Sends(r *http.Request) bool {
	_, rest, _ := compat.Split(r.URL.Path)
	return r.Method == http.MethodPost && strings.TrimSuffix(rest, "/") == "/v3/mail/send"
}

// Format is the SendGrid Event Webhook format.
func (Provider) Format() webhooks.Format { return Format{} }

// errorItem is one error of SendGrid's error shape; field and help are
// null when they do not apply.
type errorItem struct {
	Message string  `json:"message"`
	Field   *string `json:"field"`
	Help    *string `json:"help"`
}

type errorBody struct {
	Errors []errorItem `json:"errors"`
}

// WriteError writes e as SendGrid does: an errors array of one item, with
// SendGrid's statuses: 401 for a missing or wrong key, 403 for a key that
// may not call the route, 400 for a refused request.
func (Provider) WriteError(w http.ResponseWriter, _ *http.Request, e compat.Error) {
	status := e.Status
	switch {
	case e.Code == compat.CodeMissingKey, e.Code == compat.CodeInvalidKey:
		status = http.StatusUnauthorized
	case e.Code == compat.CodeRestrictedKey, e.Code == compat.CodeAdminRequired:
		status = http.StatusForbidden
	case status == http.StatusUnprocessableEntity:
		status = http.StatusBadRequest
	case status == 0:
		status = http.StatusInternalServerError
	}
	message := e.Detail
	if message == "" {
		message = strings.ToLower(http.StatusText(status))
	}
	item := errorItem{Message: message}
	if e.Code == compat.CodeNotImplemented {
		if _, link, ok := strings.Cut(e.Detail, "; see "); ok {
			help := strings.TrimSuffix(link, " for what it covers")
			item.Help = &help
		}
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	writeJSON(w, status, errorBody{Errors: []errorItem{item}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// handler holds what the routes call.
type handler struct {
	d compat.Deps
}

func (h handler) fail(w http.ResponseWriter, r *http.Request, e compat.Error) {
	Provider{}.WriteError(w, r, e)
}

func (h handler) internal(w http.ResponseWriter, r *http.Request, err error) {
	h.d.Log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	h.fail(w, r, compat.Error{Status: http.StatusInternalServerError})
}

// invalid answers 400 with the field the error is about, empty for none.
func (h handler) invalid(w http.ResponseWriter, field, message string) {
	item := errorItem{Message: message}
	if field != "" {
		item.Field = &field
	}
	writeJSON(w, http.StatusBadRequest, errorBody{Errors: []errorItem{item}})
}

func (h handler) notImplemented(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		compat.Operation(r.Context(), Name, op)
		compat.NotImplemented(Provider{}, h.d, w, r, "")
	}
}

// manage checks a management route's caller and names the operation.
func (h handler) manage(w http.ResponseWriter, r *http.Request, op string, admin bool) bool {
	compat.Operation(r.Context(), Name, op)
	if e := compat.Manage(r.Context(), admin); e != nil {
		h.fail(w, r, *e)
		return false
	}
	return true
}

// Handler serves the routes the official SendGrid SDKs call to send mail,
// read a message and manage the suppression lists Afluem keeps.
func (Provider) Handler(d compat.Deps) http.Handler {
	h := handler{d: d}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v3/mail/send", h.send)
	mux.HandleFunc("GET /v3/messages/{id}", h.getMessage)
	for _, l := range lists {
		mux.HandleFunc("GET /v3/suppression/"+l.path, h.list(l))
		mux.HandleFunc("GET /v3/suppression/"+l.path+"/{email}", h.get(l))
		mux.HandleFunc("DELETE /v3/suppression/"+l.path+"/{email}", h.remove(l))
	}
	mux.HandleFunc("POST /v3/asm/suppressions/global", h.addGlobal)
	mux.HandleFunc("GET /v3/asm/suppressions/global/{email}", h.getGlobal)
	mux.HandleFunc("DELETE /v3/asm/suppressions/global/{email}", h.removeGlobal)
	mux.HandleFunc("/", h.notImplemented("unsupported"))
	return mux
}
