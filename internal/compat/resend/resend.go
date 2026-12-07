// Package resend serves the Resend API under /compat/resend/, so code
// that uses an official Resend SDK sends through Afluem with only its base
// URL and API key changed. Mail goes through sending.Send, domains through
// internal/domains and keys through internal/apikeys; every other route
// answers 501 in Resend's error shape. Its webhook format renders Afluem's
// events as Resend's, signed the way Resend signs them.
package resend

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/webhooks"
)

// Name is the provider's path segment.
const Name = "resend"

// Provider is the Resend API.
type Provider struct{}

var _ compat.Provider = Provider{}

// Name is resend.
func (Provider) Name() string { return Name }

// Credential reads the key from Authorization: Bearer, as Resend's SDKs
// send it.
func (Provider) Credential(r *http.Request) (string, bool) {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if h == "" {
		return "", false
	}
	scheme, key, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(key) == "" {
		return "", false
	}
	return strings.TrimSpace(key), true
}

// Sends reports whether r is POST /emails or POST /emails/batch.
func (Provider) Sends(r *http.Request) bool {
	_, rest, _ := compat.Split(r.URL.Path)
	rest = strings.TrimSuffix(rest, "/")
	return r.Method == http.MethodPost && (rest == "/emails" || rest == "/emails/batch")
}

// Format is the Resend webhook format.
func (Provider) Format() webhooks.Format { return Format{} }

// errorBody is Resend's error shape.
type errorBody struct {
	StatusCode int    `json:"statusCode"`
	Message    string `json:"message"`
	Name       string `json:"name"`
}

// names are Resend's error names for Afluem's codes and statuses.
var names = map[string]string{
	compat.CodeMissingKey:     "missing_api_key",
	compat.CodeInvalidKey:     "invalid_api_key",
	compat.CodeRestrictedKey:  "restricted_api_key",
	compat.CodeNotImplemented: "not_implemented",
	compat.CodeRateLimited:    "rate_limit_exceeded",
	compat.CodeValidation:     "validation_error",
	compat.CodeNotFound:       "not_found",
	compat.CodeAdminRequired:  "invalid_access",
	codeIdempotencyKey:        "invalid_idempotency_key",
	codeIdempotencyReused:     "invalid_idempotent_request",
	codeIdempotencyBusy:       "concurrent_idempotent_requests",
	codeAttachment:            "invalid_attachment",
}

// Codes of this package, mapped by names.
const (
	codeIdempotencyKey    = "resend_invalid_idempotency_key"
	codeIdempotencyReused = "resend_invalid_idempotent_request"
	codeIdempotencyBusy   = "resend_concurrent_idempotent_requests"
	codeAttachment        = "resend_invalid_attachment"
)

// WriteError writes e as Resend does: statusCode, message and name, with
// Resend's statuses for its key errors and 422 for a refused request.
func (Provider) WriteError(w http.ResponseWriter, _ *http.Request, e compat.Error) {
	status, name := e.Status, names[e.Code]
	switch e.Code {
	case compat.CodeInvalidKey:
		status = http.StatusForbidden
	case codeIdempotencyReused, codeIdempotencyBusy:
		status = http.StatusConflict
	}
	if name == "" {
		switch status {
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			status, name = http.StatusUnprocessableEntity, "validation_error"
		case http.StatusRequestEntityTooLarge:
			name = "validation_error"
		case http.StatusUnauthorized:
			name = "missing_api_key"
		case http.StatusForbidden:
			name = "invalid_access"
		case http.StatusNotFound:
			name = "not_found"
		case http.StatusMethodNotAllowed:
			name = "method_not_allowed"
		case http.StatusTooManyRequests:
			name = "rate_limit_exceeded"
		case http.StatusNotImplemented:
			name = "not_implemented"
		case http.StatusServiceUnavailable:
			name = "application_error"
		default:
			status, name = http.StatusInternalServerError, "internal_server_error"
		}
	}
	message := e.Detail
	if message == "" {
		message = http.StatusText(status)
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	writeJSON(w, status, errorBody{StatusCode: status, Message: message, Name: name})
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

func (h handler) invalid(w http.ResponseWriter, r *http.Request, detail string) {
	h.fail(w, r, compat.Error{Status: http.StatusUnprocessableEntity, Code: compat.CodeValidation, Detail: detail})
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

// Handler serves the routes the official Resend SDKs call for sending and
// reading mail, domains and API keys.
func (Provider) Handler(d compat.Deps) http.Handler {
	h := handler{d: d}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /emails", h.sendEmail)
	mux.HandleFunc("POST /emails/batch", h.sendBatch)
	mux.HandleFunc("GET /emails/{id}", h.getEmail)
	mux.HandleFunc("PATCH /emails/{id}", h.notImplemented("updateEmail"))
	mux.HandleFunc("POST /emails/{id}/cancel", h.notImplemented("cancelEmail"))
	mux.HandleFunc("GET /domains", h.listDomains)
	mux.HandleFunc("POST /domains", h.createDomain)
	mux.HandleFunc("GET /domains/{id}", h.getDomain)
	mux.HandleFunc("PATCH /domains/{id}", h.updateDomain)
	mux.HandleFunc("POST /domains/{id}/verify", h.verifyDomain)
	mux.HandleFunc("DELETE /domains/{id}", h.notImplemented("removeDomain"))
	mux.HandleFunc("GET /api-keys", h.listAPIKeys)
	mux.HandleFunc("POST /api-keys", h.createAPIKey)
	mux.HandleFunc("DELETE /api-keys/{id}", h.removeAPIKey)
	mux.HandleFunc("/", h.notImplemented("unsupported"))
	return mux
}
