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
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/secrets"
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
// The provider maps the code to its own error name.
type Error struct {
	Status     int
	Code       string
	Detail     string
	RetryAfter int
}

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
	// Fetch downloads attachments a request names by URL; nil uses
	// webhooks.SafeClient, which refuses private addresses.
	Fetch *http.Client
	// Docs is the base URL of the docs, without a trailing slash, for
	// the link in a 501 answer.
	Docs string
	Log  *slog.Logger
}

// FetchClient is d.Fetch or webhooks.SafeClient(false).
func (d Deps) FetchClient() *http.Client {
	if d.Fetch != nil {
		return d.Fetch
	}
	return webhooks.SafeClient(false)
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

// NotImplemented answers 501 in p's shape for a route or option Afluem
// does not implement, naming it and linking the coverage page.
func NotImplemented(p Provider, d Deps, w http.ResponseWriter, r *http.Request, what string) {
	if what == "" {
		what = r.Method + " " + strings.TrimPrefix(r.URL.Path, Prefix+p.Name())
	}
	p.WriteError(w, r, Error{
		Status: http.StatusNotImplemented, Code: CodeNotImplemented,
		Detail: "Afluem does not implement " + what + " of the " + p.Name() + " API; see " + d.Docs + CoveragePage + " for what it covers",
	})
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
