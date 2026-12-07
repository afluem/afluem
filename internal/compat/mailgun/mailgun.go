// Package mailgun serves the Mailgun API under /compat/mailgun/, so code
// that uses an official Mailgun SDK sends through Afluem with only its
// base URL and API key changed. Messages, form fields or raw MIME, go
// through internal/sending; events are read from internal/messages and
// the bounces, unsubscribes and complaints tables from
// internal/suppressions. Every other route answers 501 in Mailgun's
// error shape. Its webhook format renders Afluem's events as Mailgun's,
// signed in the body as Mailgun signs them.
package mailgun

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/webhooks"
)

// Name is the provider's path segment.
const Name = "mailgun"

// Provider is the Mailgun API.
type Provider struct{}

var _ compat.Provider = Provider{}

// Name is mailgun.
func (Provider) Name() string { return Name }

// Credential reads the key from HTTP Basic auth, the password of the user
// api, as Mailgun's SDKs send it.
func (Provider) Credential(r *http.Request) (string, bool) {
	_, key, ok := r.BasicAuth()
	key = strings.TrimSpace(key)
	return key, ok && key != ""
}

// Sends reports whether r is POST /v3/{domain}/messages or
// /v3/{domain}/messages.mime.
func (Provider) Sends(r *http.Request) bool {
	_, rest, _ := compat.Split(r.URL.Path)
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	return r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "v3" &&
		(parts[2] == "messages" || parts[2] == "messages.mime")
}

// Format is the Mailgun webhook format.
func (Provider) Format() webhooks.Format { return Format{} }

// WriteError writes e as Mailgun does, {"message": ...}, with Mailgun's
// statuses: 401 for a missing or unknown key and 400 for a refused
// request.
func (Provider) WriteError(w http.ResponseWriter, _ *http.Request, e compat.Error) {
	status := e.Status
	switch {
	case e.Code == compat.CodeMissingKey || e.Code == compat.CodeInvalidKey:
		status = http.StatusUnauthorized
	case e.Code == compat.CodeRestrictedKey || e.Code == compat.CodeAdminRequired:
		status = http.StatusForbidden
	case status == http.StatusUnprocessableEntity:
		status = http.StatusBadRequest
	case status < 400 || status > 599:
		status = http.StatusInternalServerError
	}
	message := e.Detail
	if message == "" {
		message = http.StatusText(status)
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	writeJSON(w, status, map[string]string{"message": message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// handler holds what the routes call.
type handler struct {
	d     compat.Deps
	known func(context.Context, string) (bool, error)
}

func (h handler) fail(w http.ResponseWriter, r *http.Request, e compat.Error) {
	Provider{}.WriteError(w, r, e)
}

func (h handler) internal(w http.ResponseWriter, r *http.Request, err error) {
	h.d.Log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	h.fail(w, r, compat.Error{Status: http.StatusInternalServerError})
}

func (h handler) invalid(w http.ResponseWriter, r *http.Request, detail string) {
	h.fail(w, r, compat.Error{Status: http.StatusBadRequest, Code: compat.CodeValidation, Detail: detail})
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

// domain is the path's domain, answering 404 when the instance has no
// sending domain of that name.
func (h handler) domain(w http.ResponseWriter, r *http.Request) (string, bool) {
	name, err := domains.Normalize(r.PathValue("domain"))
	if err != nil {
		h.fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: "Domain not found: " + r.PathValue("domain")})
		return "", false
	}
	ok, err := h.known(r.Context(), name)
	if err != nil {
		h.internal(w, r, err)
		return "", false
	}
	if !ok {
		h.fail(w, r, compat.Error{Status: http.StatusNotFound, Code: compat.CodeNotFound, Detail: "Domain not found: " + name})
		return "", false
	}
	return name, true
}

// Handler serves the routes the official Mailgun SDKs call to send mail,
// read its events and manage the suppression tables.
func (Provider) Handler(d compat.Deps) http.Handler {
	h := handler{d: d, known: domains.Known(d.Pool)}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v3/{domain}/messages", h.sendMessage)
	mux.HandleFunc("POST /v3/{domain}/messages.mime", h.sendMIME)
	mux.HandleFunc("GET /v3/{domain}/events", h.listEvents)
	mux.HandleFunc("GET /v3/{domain}/events/{page}", h.listEvents)
	mux.HandleFunc("GET /v3/{domain}/{table}", h.listSuppressions)
	mux.HandleFunc("POST /v3/{domain}/{table}", h.createSuppression)
	mux.HandleFunc("GET /v3/{domain}/{table}/{address}", h.getSuppression)
	mux.HandleFunc("DELETE /v3/{domain}/{table}/{address}", h.removeSuppression)
	mux.HandleFunc("/", h.notImplemented("unsupported"))
	return mux
}
