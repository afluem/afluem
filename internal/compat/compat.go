// Package compat serves the APIs of other email providers under
// /compat/<provider>/ on the API host, so code that uses a provider's
// official SDK switches to Afluem by changing only its base URL and API
// key. Each provider is a subpackage (resend, ...) that parses the
// provider's requests into the domain functions /v1 calls, sending.Send
// for mail, and answers in the provider's shapes; internal/compat/all
// lists them. httpapi.Compat authenticates every request in its guard
// before a body is read: the provider says where its key travels
// (Credential), and the handler finds the Caller in the context.
package compat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/mail"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/messages"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/sending"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

// Prefix is the path every compatible API is served under.
const Prefix = "/compat/"

// Provider is one provider's API.
type Provider interface {
	// Name is the path segment after Prefix and the prefix of the
	// request log's operations: resend.
	Name() string
	// Credential returns the API key r carries in the provider's auth
	// slot, and whether r carries one at all.
	Credential(r *http.Request) (key string, present bool)
	// Sends reports whether r carries mail, so it takes the send body
	// limit and the request log keeps its body only when the recorder
	// keeps sent bodies.
	Sends(r *http.Request) bool
	// Handler serves the provider's routes, with paths relative to
	// Prefix+Name(); a route it does not cover answers NotImplemented.
	Handler(d Deps) http.Handler
	// WriteError writes e in the provider's error shape.
	WriteError(w http.ResponseWriter, r *http.Request, e Error)
	// Format is the provider's webhook format, nil when it has none yet.
	Format() webhooks.Format
}

// Error is an error a compatible API answers: its HTTP status, a code
// (an Afluem problem code or one of the codes below; empty for the
// status's general one), the detail and Retry-After seconds (0 for none).
// The provider maps the code to its own error name. Its fields match
// sending.Failure, so a Failure converts to an Error.
type Error struct {
	Status     int
	Code       string
	Detail     string
	RetryAfter int
}

func (e Error) Error() string { return e.Detail }

// Codes of the errors the guard and the shared helpers answer.
const (
	// CodeMissingKey: the request carries no key in the provider's slot.
	CodeMissingKey = "missing_api_key"
	// CodeInvalidKey: the key is not an active Afluem API key.
	CodeInvalidKey = "invalid_api_key"
	// CodeRestrictedKey: a sending_access key called a management route.
	CodeRestrictedKey = "restricted_api_key"
	// CodeNotImplemented: Afluem does not implement the route or option.
	CodeNotImplemented = "not_implemented"
	// CodeRateLimited: the client or the key is over a limit.
	CodeRateLimited = "rate_limited"
	// CodeValidation: the request is malformed or refused as invalid.
	CodeValidation = "validation_error"
	// CodeNotFound: no such resource.
	CodeNotFound = "not_found"
	// CodeAdminRequired: the key's owner is not an admin.
	CodeAdminRequired = "admin_required"
)

// Deps are what the compatible APIs read and call.
type Deps struct {
	Pool *pgxpool.Pool
	// Enqueuer queues mail; nil answers 503 to a send.
	Enqueuer *queue.Enqueuer
	// Secrets seals DKIM keys; nil answers 503 to adding a domain.
	Secrets *secrets.Box
	// Hostname is AFLUEM_HOSTNAME.
	Hostname string
	// DNS checks the records of domains.
	DNS domains.Resolver
	// Fetch downloads attachments a request names by URL.
	Fetch *http.Client
	// Docs is the base URL of the docs, without a trailing slash, for
	// the link in a 501 answer.
	Docs string
	Log  *slog.Logger
}

// CoveragePage is the docs page that lists what each compatible API
// covers.
const CoveragePage = "/guides/compatibility/"

// Caller is who made a request: the API key, and the person who created
// it when that person still exists.
type Caller struct {
	Key  store.ApiKey
	User *store.User
}

// FullAccess reports whether the key may call management routes.
func (c Caller) FullAccess() bool { return c.Key.Permission == apikeys.FullAccess }

// Admin reports whether the key acts as an admin.
func (c Caller) Admin() bool { return c.User != nil && auth.Admin(*c.User) }

type callerKey struct{}

// WithCaller returns ctx carrying c.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// CallerOf returns the caller the guard accepted.
func CallerOf(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(callerKey{}).(Caller)
	return c, ok
}

// Manage checks that the caller may call a management route as its
// owner: a full_access key whose creator still exists, an admin when
// admin is set.
func Manage(ctx context.Context, admin bool) *Error {
	c, ok := CallerOf(ctx)
	switch {
	case !ok:
		return &Error{Status: http.StatusUnauthorized, Code: CodeMissingKey, Detail: "send an Afluem API key"}
	case !c.FullAccess():
		return &Error{Status: http.StatusUnauthorized, Code: CodeRestrictedKey, Detail: "this API key has sending_access and only sends email; create a key with full_access to manage domains and API keys"}
	case c.User == nil:
		return &Error{Status: http.StatusForbidden, Code: CodeAdminRequired, Detail: "the person who created this API key no longer exists; create a new key"}
	case admin && !c.Admin():
		return &Error{Status: http.StatusForbidden, Code: CodeAdminRequired, Detail: "only an admin's API key may do this; ask the admin of this instance"}
	}
	return nil
}

// Operation names the request in the request log and the HTTP metrics:
// provider.op, such as resend.sendEmail.
func Operation(ctx context.Context, provider, op string) {
	name := provider + "." + op
	requestlog.NoteOf(ctx).SetOperation(name)
	metrics.SetRoute(ctx, name)
}

// NotImplemented is the 501 Error of a route or option of provider that
// Afluem does not implement, naming what and linking the coverage page
// under docs.
func NotImplemented(provider, docs, what string) Error {
	return Error{
		Status: http.StatusNotImplemented, Code: CodeNotImplemented,
		Detail: "Afluem does not implement " + what + " of the " + provider + " API; see " + docs + CoveragePage + " for what it covers",
	}
}

// Routes is what every provider's route handlers share: the provider,
// whose error shape they answer in, and the Deps they call.
type Routes struct {
	Provider Provider
	Deps
}

// Fail answers err: an Error in the provider's shape, any other error
// logged and answered as a 500.
func (rt Routes) Fail(w http.ResponseWriter, r *http.Request, err error) {
	e, ok := errors.AsType[Error](err)
	if !ok {
		rt.Log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		e = Error{Status: http.StatusInternalServerError}
	}
	rt.Provider.WriteError(w, r, e)
}

// Unimplemented is a route that names the operation op and answers 501.
func (rt Routes) Unimplemented(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		Operation(r.Context(), rt.Provider.Name(), op)
		what := r.Method + " " + strings.TrimPrefix(r.URL.Path, Prefix+rt.Provider.Name())
		rt.Fail(w, r, NotImplemented(rt.Provider.Name(), rt.Docs, what))
	}
}

// Manage names the operation op and checks that the caller may call a
// management route, answering the refusal when it may not; see Manage.
func (rt Routes) Manage(w http.ResponseWriter, r *http.Request, op string, admin bool) bool {
	Operation(r.Context(), rt.Provider.Name(), op)
	if e := Manage(r.Context(), admin); e != nil {
		rt.Fail(w, r, *e)
		return false
	}
	return true
}

// WriteJSON answers status with v as JSON.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Bearer returns the key of an Authorization: Bearer header, and whether
// r carries one.
func Bearer(r *http.Request) (string, bool) {
	scheme, key, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	key = strings.TrimSpace(key)
	if !ok || !strings.EqualFold(scheme, "Bearer") || key == "" {
		return "", false
	}
	return key, true
}

// ReadBody reads r's body. Past the guard's limit the error is a 413
// Error, and a body that cannot be read a 400 one.
func ReadBody(r *http.Request) ([]byte, error) {
	b, err := io.ReadAll(r.Body)
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, Error{Status: http.StatusRequestEntityTooLarge, Code: CodeValidation, Detail: "the request body is too large"}
	}
	if err != nil {
		return nil, Error{Status: http.StatusBadRequest, Code: CodeValidation, Detail: "the request body could not be read"}
	}
	return b, nil
}

// SendError is the Error of an error of sending.Send or sending.SendRaw
// that queued res, sending to pool: the code of a 429 is
// CodeRateLimited, and every suppressed recipient is named. An error the
// API answers as an internal one is returned as it is.
func SendError(err error, res queue.Submitted, pool string) error {
	f, ok := sending.FailureOf(err, pool)
	if !ok {
		return err
	}
	e := Error(f)
	if errors.Is(err, queue.ErrAllSuppressed) {
		e.Detail = "every recipient is suppressed: " + sending.SuppressedList(res.Suppressed)
	}
	if e.Status == http.StatusTooManyRequests {
		e.Code = CodeRateLimited
	}
	return e
}

// Headers are the stored headers of m by lowercase name, the first value
// of each name; nil when m has none stored.
func Headers(m messages.Message) map[string]string {
	var list []delivery.Header
	if len(m.Headers) == 0 || json.Unmarshal(m.Headers, &list) != nil {
		return nil
	}
	out := make(map[string]string, len(list))
	for _, h := range list {
		name := strings.ToLower(h.Name)
		if _, seen := out[name]; !seen {
			out[name] = h.Value
		}
	}
	return out
}

// DecodeHeader decodes the RFC 2047 words of a header value; a value
// with malformed words is returned as it is.
func DecodeHeader(v string) string {
	s, err := new(mime.WordDecoder).DecodeHeader(v)
	if err != nil {
		return v
	}
	return s
}

// Addresses parses a comma-separated address list, decoding RFC 2047
// names; an empty or blank list is nil.
func Addresses(v string) ([]*mail.Address, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	parser := mail.AddressParser{WordDecoder: new(mime.WordDecoder)}
	return parser.ParseList(v)
}

// Split returns the provider name and the rest of a path under Prefix.
func Split(path string) (string, string, bool) {
	rest, ok := strings.CutPrefix(path, Prefix)
	if !ok {
		return "", "", false
	}
	name, tail, _ := strings.Cut(rest, "/")
	return name, "/" + tail, name != ""
}
