// Package postmark serves the Postmark API under /compat/postmark/, so
// code that uses an official Postmark library sends through Afluem with
// only its base URL and server token changed. Mail goes through
// sending.Send and a sent message is read through internal/messages;
// every other route answers 501 in Postmark's error shape. Its webhook
// format renders Afluem's events as Postmark's records, authenticated
// with HTTP basic auth as Postmark authenticates its webhooks.
package postmark

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/afluem/afluem/internal/compat"
	"github.com/afluem/afluem/internal/webhooks"
)

// Name is the provider's path segment.
const Name = "postmark"

// TokenHeader is where Postmark's server libraries send the token.
const TokenHeader = "X-Postmark-Server-Token"

// Provider is the Postmark API.
type Provider struct{}

var _ compat.Provider = Provider{}

// Name is postmark.
func (Provider) Name() string { return Name }

// Credential reads the key from X-Postmark-Server-Token.
func (Provider) Credential(r *http.Request) (string, bool) {
	key := strings.TrimSpace(r.Header.Get(TokenHeader))
	return key, key != ""
}

// Sends reports whether r is POST /email or POST /email/batch.
func (Provider) Sends(r *http.Request) bool {
	_, rest, _ := compat.Split(r.URL.Path)
	rest = strings.TrimSuffix(rest, "/")
	return r.Method == http.MethodPost && (rest == "/email" || rest == "/email/batch")
}

// Format is the Postmark webhook format.
func (Provider) Format() webhooks.Format { return Format{} }

// Postmark's API error codes the routes answer.
const (
	errBadToken        = 10
	errUnavailable     = 100
	errInternal        = 101
	errInvalidRequest  = 300
	errInvalidJSON     = 402
	errInactive        = 406
	errBatchTooLarge   = 410
	errNotSupported    = 615
	errMessageNotFound = 701
	errStreamNotFound  = 1235
	errRateLimited     = 429
)

// errorBody is Postmark's error shape.
type errorBody struct {
	ErrorCode int    `json:"ErrorCode"`
	Message   string `json:"Message"`
}

// codes are Postmark's error codes and statuses for Afluem's codes.
var codes = map[string]struct{ status, code int }{
	compat.CodeMissingKey:     {http.StatusUnauthorized, errBadToken},
	compat.CodeInvalidKey:     {http.StatusUnauthorized, errBadToken},
	compat.CodeRestrictedKey:  {http.StatusUnauthorized, errBadToken},
	compat.CodeAdminRequired:  {http.StatusUnauthorized, errBadToken},
	compat.CodeNotImplemented: {http.StatusNotImplemented, errNotSupported},
	compat.CodeRateLimited:    {http.StatusTooManyRequests, errRateLimited},
	compat.CodeValidation:     {http.StatusUnprocessableEntity, errInvalidRequest},
	compat.CodeNotFound:       {http.StatusUnprocessableEntity, errMessageNotFound},
	codeInvalidJSON:           {http.StatusUnprocessableEntity, errInvalidJSON},
	codeInactive:              {http.StatusUnprocessableEntity, errInactive},
	codeBatchTooLarge:         {http.StatusUnprocessableEntity, errBatchTooLarge},
	codeStreamNotFound:        {http.StatusUnprocessableEntity, errStreamNotFound},
	codeServiceUnavailable:    {http.StatusServiceUnavailable, errUnavailable},
	codeInternal:              {http.StatusInternalServerError, errInternal},
}

// Codes of this package, mapped by codes.
const (
	codeInvalidJSON        = "postmark_invalid_json"
	codeInactive           = "postmark_inactive_recipient"
	codeBatchTooLarge      = "postmark_batch_too_large"
	codeStreamNotFound     = "postmark_stream_not_found"
	codeServiceUnavailable = "postmark_unavailable"
	codeInternal           = "postmark_internal"
)

// codeOf is the status and Postmark error code e answers with.
func codeOf(e compat.Error) (int, int) {
	if c, ok := codes[e.Code]; ok {
		if e.Code == compat.CodeValidation && e.Status == http.StatusRequestEntityTooLarge {
			return http.StatusRequestEntityTooLarge, errInvalidRequest
		}
		return c.status, c.code
	}
	switch e.Status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusConflict:
		return http.StatusUnprocessableEntity, errInvalidRequest
	case http.StatusRequestEntityTooLarge:
		return http.StatusRequestEntityTooLarge, errInvalidRequest
	case http.StatusUnauthorized, http.StatusForbidden:
		return http.StatusUnauthorized, errBadToken
	case http.StatusNotFound:
		return http.StatusNotFound, errNotSupported
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return http.StatusNotImplemented, errNotSupported
	case http.StatusTooManyRequests:
		return http.StatusTooManyRequests, errRateLimited
	case http.StatusServiceUnavailable:
		return http.StatusServiceUnavailable, errUnavailable
	}
	return http.StatusInternalServerError, errInternal
}

// WriteError writes e as Postmark does: ErrorCode and Message, 401 for a
// token error and 422 for a refused request.
func (Provider) WriteError(w http.ResponseWriter, _ *http.Request, e compat.Error) {
	status, code := codeOf(e)
	message := e.Detail
	if message == "" {
		message = http.StatusText(status)
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	writeJSON(w, status, errorBody{ErrorCode: code, Message: message})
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
	h.fail(w, r, compat.Error{Status: http.StatusInternalServerError, Code: codeInternal})
}

func (h handler) notImplemented(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		compat.Operation(r.Context(), Name, op)
		compat.NotImplemented(Provider{}, h.d, w, r, "")
	}
}

// Handler serves the routes Postmark's server libraries call to send
// mail and read a sent message.
func (Provider) Handler(d compat.Deps) http.Handler {
	h := handler{d: d}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /email", h.sendEmail)
	mux.HandleFunc("POST /email/batch", h.sendBatch)
	mux.HandleFunc("GET /messages/outbound/{id}/details", h.getMessage)
	mux.HandleFunc("/", h.notImplemented("unsupported"))
	return mux
}
