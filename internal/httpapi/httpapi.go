// Package httpapi implements the public API described in api/openapi.yaml.
// api.gen.go is generated from that file by oapi-codegen; run `just gen`
// after changing it.
package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/oauth"
	"github.com/afluem/afluem/internal/queue"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/version"
)

// Deps are what the API reads and calls.
type Deps struct {
	// Pool is the database.
	Pool *pgxpool.Pool
	// Requests records each request to /v1 and /mcp; nil records none.
	Requests *requestlog.Recorder
	// AWS opens the read-only clients of provider accounts.
	AWS connection.AWS
	// Principal is the AWS principal that assumes the roles of connections.
	Principal *connection.Principal
	// Log receives the errors behind 500 answers; nil discards them.
	Log *slog.Logger
	// GiveUpAfter is how long the instance retries a message it sends
	// before it fails; zero means 72 hours.
	GiveUpAfter time.Duration
	// ReportsRetention is how far back custom reports read; zero is
	// AFLUEM_REPORTS_RETENTION's default.
	ReportsRetention time.Duration
	// RetryBase and RetryMax are the first and the longest wait between
	// two tries of a message.
	RetryBase, RetryMax time.Duration
	// Hostname is AFLUEM_HOSTNAME, empty when it is not set.
	Hostname string
	// StartedAt is when the process started.
	StartedAt time.Time
	// Now is the clock of the per-client rate limits; nil is time.Now.
	Now func() time.Time
	// IPs allocates the instance's sending addresses on Amazon EC2; nil
	// answers 503 to Add IP.
	IPs ips.Cloud
	// Secrets seals DKIM keys; nil answers 503 to Add domain.
	Secrets *secrets.Box
	// DNS checks the records of domains; nil uses the system resolver.
	DNS domains.Resolver
	// Enqueuer queues mail, a test send ahead of the queue; nil answers
	// 503 to Send test.
	Enqueuer *queue.Enqueuer
	// Warmup is the schedule an address in its warm-up follows.
	Warmup ips.Warmup
	// PublicURL is AFLUEM_PUBLIC_URL; its scheme decides whether the
	// session cookie is Secure and its host is an allowed Origin.
	PublicURL string
	// OAuth are the configured sign-in providers by name: github, google.
	OAuth map[string]oauth.Provider
	// WebhookClient sends Redeliver requests; nil uses webhooks.SafeClient.
	WebhookClient *http.Client
	// WebhookAllowPrivate lets endpoints and Redeliver use private
	// addresses.
	WebhookAllowPrivate bool
	// CompatFetch downloads the attachments a compatible API's request
	// names by URL; nil uses webhooks.SafeClient, which refuses private
	// addresses.
	CompatFetch *http.Client
	// Session resolves the signed-in user of a request; nil reads the
	// session cookie from the database.
	Session func(*http.Request) (store.User, error)
}

// Server implements the generated StrictServerInterface.
type Server struct {
	pool      *pgxpool.Pool
	aws       connection.AWS
	principal *connection.Principal
	checker   *connection.Checker
	giveUp    time.Duration
	instance  Deps
	limits    *limits
}

var _ StrictServerInterface = Server{}

// GetHealth reports that the API is serving.
func (Server) GetHealth(context.Context, GetHealthRequestObject) (GetHealthResponseObject, error) {
	return GetHealth200JSONResponse{Status: HealthStatusOk, Version: version.String()}, nil
}

// badRequest is a parameter the generated code accepts but the contract
// does not: an enum value or a number out of range.
type badRequest string

func (e badRequest) Error() string { return string(e) }

// problem is an error answered with its status, code and detail; an
// empty code is the general code of the status.
type problem struct {
	status int
	code   string
	detail string
}

// tooMany is answered 429 with Retry-After in seconds.
type tooMany struct {
	detail     string
	retryAfter int
}

func (e tooMany) Error() string { return e.detail }

func (e problem) Error() string { return e.detail }

// answer is how the API answers an error: its status, problem code,
// detail and Retry-After seconds (0 for none).
type answer struct {
	status     int
	code       string
	detail     string
	retryAfter int
}

// answerOf is the answer to an error the API answers as is: a problem,
// tooMany or badRequest. Any other error is not, ok is false, and the API
// answers 500.
func answerOf(err error) (a answer, ok bool) {
	if p, ok := errors.AsType[problem](err); ok {
		return answer{status: p.status, code: cmp.Or(p.code, codeOf(p.status)), detail: p.detail}, true
	}
	if t, ok := errors.AsType[tooMany](err); ok {
		return answer{status: http.StatusTooManyRequests, code: codeOf(http.StatusTooManyRequests), detail: t.detail, retryAfter: t.retryAfter}, true
	}
	if b, ok := errors.AsType[badRequest](err); ok {
		return answer{status: http.StatusBadRequest, code: codeOf(http.StatusBadRequest), detail: b.Error()}, true
	}
	return answer{status: http.StatusInternalServerError, code: codeOf(http.StatusInternalServerError)}, false
}

// Problem codes more precise than the general code of their status.
const (
	codeAdminRequired     = "admin_required"
	codeOriginRefused     = "origin_refused"
	codeSignUpClosed      = "signup_closed"
	codePoolNotFound      = "pool_not_found"
	codePoolNameTaken     = "pool_name_taken"
	codePoolNotEmpty      = "pool_not_empty"
	codeNoLiveNode        = "no_live_node"
	codeNoReadyAddress    = "no_ready_address"
	codeQueuePaused       = "queue_paused"
	codeAlreadySuppressed = "already_suppressed"
	codeDomainExists      = "domain_exists"
	codeSecretKeyMissing  = "secret_key_missing"
)

// codeOf is the general problem code of an HTTP status.
func codeOf(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request"
	case http.StatusUnauthorized:
		return "unauthenticated"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusConflict:
		return "conflict"
	case http.StatusRequestEntityTooLarge:
		return "payload_too_large"
	case http.StatusUnprocessableEntity:
		return "unprocessable"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusNotImplemented:
		return "not_implemented"
	case http.StatusBadGateway:
		return "upstream_failed"
	case http.StatusServiceUnavailable:
		return "unavailable"
	}
	return "internal_error"
}

func notFound(detail string) error      { return problem{http.StatusNotFound, "", detail} }
func conflict(detail string) error      { return problem{http.StatusConflict, "", detail} }
func unprocessable(detail string) error { return problem{http.StatusUnprocessableEntity, "", detail} }

func check(ok bool, msg string) error {
	if ok {
		return nil
	}
	return badRequest(msg)
}

func checkEnum[T interface{ Valid() bool }](v *T, msg string) error {
	return check(v == nil || (*v).Valid(), msg)
}

func checkEnums[T interface{ Valid() bool }](vs *[]T, msg string) error {
	if vs != nil {
		for _, v := range *vs {
			if !v.Valid() {
				return badRequest(msg)
			}
		}
	}
	return nil
}

func checkLimit(limit *int) error {
	return check(limit == nil || (*limit >= 1 && *limit <= 100), "limit must be between 1 and 100")
}

func checkQ(q *string) error {
	return check(q == nil || len([]rune(*q)) <= 200, "q must be at most 200 characters")
}

func checkWindow(window *Window) error {
	return checkEnum(window, "window must be one of 1h, 24h, 7d")
}

// maxRange is the longest fixed range the stats and the message list take.
const maxRange = 7 * 24 * time.Hour

func checkRange(window *Window, start, end *time.Time) error {
	if start == nil && end == nil {
		return nil
	}
	if start == nil || end == nil {
		return badRequest("start and end go together")
	}
	if window != nil {
		return badRequest("use window or start and end, not both")
	}
	if !start.Before(*end) {
		return badRequest("start must be before end")
	}
	if end.Sub(*start) > maxRange || time.Since(*start) > maxRange {
		return badRequest("a range must be at most 7 days long and within the last 7 days")
	}
	return nil
}

const (
	msgSort   = "sort must be created_at or -created_at"
	msgStatus = "status must be sent, delivered, deferred or returned"
	msgReason = "reason must be hard_bounce, complaint or manual"
)

// New returns the API handler over d, with RFC 9457 problem details for
// malformed requests, handler errors and paths the API does not define.
func New(d Deps) http.Handler {
	srv, log := newServer(d)
	api := HandlerWithOptions(NewStrictHandlerWithOptions(srv, []StrictMiddlewareFunc{sessions(srv), limited(srv), noting}, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			if limit, ok := isTooLarge(err); ok {
				WriteProblem(w, r, http.StatusRequestEntityTooLarge, "", tooLarge(limit))
				return
			}
			WriteProblem(w, r, http.StatusBadRequest, "", err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			a, ok := answerOf(err)
			if !ok {
				log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			}
			if a.retryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(a.retryAfter))
			}
			WriteProblem(w, r, a.status, a.code, a.detail)
		},
	}), StdHTTPServerOptions{
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, "", err.Error())
		},
	})
	return requestlog.Capture(d.Requests, requestlog.SourceConsole, srv.guard(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pw := &probe{ResponseWriter: w}
		api.ServeHTTP(pw, r)
		if pw.routeErr != 0 {
			WriteProblem(w, r, pw.routeErr, "", "")
		}
	})))
}

// unlogged are the operations the request log leaves out: reading the log
// itself, which the console does while it shows it.
var unlogged = map[string]bool{"ListRequestLogs": true, "GetRequestLog": true}

// noting names the operation of a recorded request, as the contract does.
func noting(f StrictHandlerFunc, operationID string) StrictHandlerFunc {
	op := strings.ToLower(operationID[:1]) + operationID[1:]
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		note := requestlog.NoteOf(ctx)
		if unlogged[operationID] {
			note.Skip()
		}
		note.SetOperation(op)
		metrics.SetRoute(ctx, op)
		return f(ctx, w, r, request)
	}
}

// probe turns the router's plain-text 404 and 405 into problem details;
// responses from the API handlers pass through unchanged.
type probe struct {
	http.ResponseWriter
	routeErr int
	written  bool
}

func (p *probe) WriteHeader(code int) {
	if !p.written && (code == http.StatusNotFound || code == http.StatusMethodNotAllowed) &&
		p.Header().Get("Content-Type") == "text/plain; charset=utf-8" {
		p.routeErr = code
		return
	}
	p.written = true
	p.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach Flush and deadlines.
func (p *probe) Unwrap() http.ResponseWriter { return p.ResponseWriter }

func (p *probe) Write(b []byte) (int, error) {
	if p.routeErr != 0 {
		return len(b), nil
	}
	p.written = true
	return p.ResponseWriter.Write(b)
}

// WriteProblem writes an RFC 9457 problem details response; an empty code
// is the general code of the status.
func WriteProblem(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Problem{
		Type:     "about:blank",
		Title:    http.StatusText(status),
		Status:   status,
		Code:     cmp.Or(code, codeOf(status)),
		Detail:   store.Text(detail),
		Instance: store.Text(r.URL.Path),
	})
}

func newServer(d Deps) (Server, *slog.Logger) {
	log := d.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	giveUp := d.GiveUpAfter
	if giveUp == 0 {
		giveUp = 72 * time.Hour
	}
	return Server{pool: d.Pool, aws: d.AWS, principal: d.Principal, giveUp: giveUp, instance: d, limits: newLimits(d.Now),
		checker: &connection.Checker{Pool: d.Pool, AWS: d.AWS, Principal: d.Principal, Log: log}}, log
}
