package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/clientip"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/ratelimit"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/statuswriter"
)

// Body limits of the public API, checked before a body is decoded.
const (
	// BodyLimit is the most bytes of a request body any operation but
	// SendEmail reads, and MCP and OAuth requests too.
	BodyLimit = 1 << 20
	// SendBodyLimit is SendEmail's: a message of queue.MaxSize sent as
	// base64 attachments grows by a third, plus 1 MiB for the rest of
	// the request.
	SendBodyLimit = queue.MaxSize*4/3 + 1<<20
)

// Per-client limits of one edge process, by client address. They stop a
// client from guessing passwords, codes or keys and from flooding the
// endpoints that check a secret or send mail, and never touch a
// signed-in console or an API key in use.
var (
	// refusedLimit counts the 401 and 429 answers the API gives an
	// address: after 20, one every 3 seconds, and every request from the
	// address is refused while it has none left. A wrong password, an
	// unknown API key and an expired session each cost one.
	refusedLimit = limitOf{20, 3 * time.Second}
	// operationLimits bound the operations that check a secret or send
	// mail.
	operationLimits = map[string]limitOf{
		"LogIn":        {10, 6 * time.Second},
		"SignUp":       {20, 30 * time.Second},
		"VerifySignUp": {10, 6 * time.Second},
	}
	// oauthLimits bound the OAuth endpoints anyone may call.
	oauthLimits = map[string]limitOf{
		"oauth_register": {10, 6 * time.Minute},
		"oauth_token":    {60, time.Second},
	}
)

type limitOf struct {
	burst int
	every time.Duration
}

// limits holds the per-client state of one handler.
type limits struct {
	refused    *ratelimit.Limiter
	operations map[string]*ratelimit.Limiter
	oauth      map[string]*ratelimit.Limiter
}

func newLimits(now func() time.Time) *limits {
	limiter := func(o limitOf) *ratelimit.Limiter {
		l := ratelimit.NewLimiter(o.burst, o.every)
		l.Now = now
		return l
	}
	l := &limits{
		refused:    limiter(refusedLimit),
		operations: map[string]*ratelimit.Limiter{},
		oauth:      map[string]*ratelimit.Limiter{},
	}
	for op, o := range operationLimits {
		l.operations[op] = limiter(o)
	}
	for name, o := range oauthLimits {
		l.oauth[name] = limiter(o)
	}
	return l
}

// refuse answers 429 with Retry-After for the limit named name.
func refuse(w http.ResponseWriter, r *http.Request, name string, wait time.Duration, detail string) {
	metrics.RateLimited.WithLabelValues(name).Inc()
	w.Header().Set("Retry-After", strconv.Itoa(seconds(wait)))
	WriteProblem(w, r, http.StatusTooManyRequests, "", fmt.Sprintf("%s; try again in %d seconds", detail, seconds(wait)))
}

func seconds(d time.Duration) int { return max(int(math.Ceil(d.Seconds())), 1) }

// sizeOf names a body limit in MiB for an error message.
func sizeOf(limit int64) string {
	return strconv.FormatFloat(float64(limit)/(1<<20), 'f', -1, 64) + " MiB"
}

func tooLarge(limit int64) string {
	return "the request body is larger than the " + sizeOf(limit) + " this operation takes"
}

// isSendEmail reports whether r is SendEmail, the operation an API key
// authenticates.
func isSendEmail(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.TrimSuffix(r.URL.Path, "/") == "/v1/emails"
}

// bodyLimit is the most bytes of r's body the API reads.
func bodyLimit(r *http.Request) int64 {
	if isSendEmail(r) {
		return SendBodyLimit
	}
	return BodyLimit
}

// errNoKey is SendEmail without an active API key.
var errNoKey = errors.New("send an active API key as Authorization: Bearer <key>")

// authenticate checks the credentials r presents, before its body is
// read: the API key of SendEmail, or the session cookie of any other
// operation. It returns r with the accepted key or user in its context.
// SendEmail without an accepted key is errNoKey; any other request
// without a valid session passes without a user, and the operations that
// need one answer 401.
func (s Server) authenticate(r *http.Request) (*http.Request, error) {
	ctx := r.Context()
	note := requestlog.NoteOf(ctx)
	if isSendEmail(r) {
		note.MarkSend()
		note.SetSource(requestlog.SourceAPIKey)
		note.SetOperation("sendEmail")
		metrics.SetRoute(ctx, "sendEmail")
		header := r.Header.Get("Authorization")
		if header == "" {
			return r, errNoKey
		}
		key, err := apikeys.Authenticate(ctx, s.pool, header, time.Now())
		if errors.Is(err, apikeys.ErrUnauthorized) {
			return r, errNoKey
		}
		if err != nil {
			return r, fmt.Errorf("authenticate: %w", err)
		}
		note.SetActor(requestlog.Actor{Type: requestlog.ActorAPIKey, ID: key.ID.String(), Name: key.Name})
		return r.WithContext(context.WithValue(ctx, apiKeyContext{}, key)), nil
	}
	token := ""
	if c, err := r.Cookie(auth.CookieName); err == nil {
		token = c.Value
	}
	if token == "" && s.instance.Session == nil {
		return r, nil
	}
	user, err := s.session(ctx, r, token)
	if errors.Is(err, errSignedOut) {
		return r, nil
	}
	if err != nil {
		return r, fmt.Errorf("session: %w", err)
	}
	note.SetActor(requestlog.Actor{Type: requestlog.ActorUser, ID: user.ID.String(), Name: user.Email})
	return r.WithContext(context.WithValue(ctx, userContext{}, user)), nil
}

// limitBody answers 413 when r declares a body over limit, and otherwise
// makes reading past limit fail, which the API answers with 413 too.
func limitBody(w http.ResponseWriter, r *http.Request, limit int64) bool {
	if r.ContentLength > limit {
		w.Header().Set("Connection", "close")
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "", tooLarge(limit))
		return false
	}
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	return true
}

// guard runs before the API decodes a request: it caps the body,
// authenticates the request once, answers 401 to SendEmail without an
// accepted key before reading its body, and refuses an address that has
// used up refusedLimit.
func (s Server) guard(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientip.Key(r)
		if !limitBody(w, r, bodyLimit(r)) {
			return
		}
		if wait := s.limits.refused.Wait(ip); wait > 0 {
			refuse(w, r, "refused", wait, "too many refused requests from this address, such as wrong passwords or API keys")
			return
		}
		sw := &statuswriter.Writer{ResponseWriter: w}
		r, err := s.authenticate(r)
		switch {
		case errors.Is(err, errNoKey):
			sw.Header().Set("WWW-Authenticate", `Bearer realm="afluem"`)
			WriteProblem(sw, r, http.StatusUnauthorized, "", errNoKey.Error())
		case err != nil:
			log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			WriteProblem(sw, r, http.StatusInternalServerError, "", "")
		default:
			next.ServeHTTP(sw, r)
		}
		if code := sw.Status(); code == http.StatusUnauthorized || code == http.StatusTooManyRequests {
			s.limits.refused.Take(ip)
		}
	})
}

// limited applies operationLimits per client address.
func limited(srv Server) StrictMiddlewareFunc {
	return func(f StrictHandlerFunc, operationID string) StrictHandlerFunc {
		limiter := srv.limits.operations[operationID]
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			if limiter != nil {
				if ok, wait := limiter.Allow(clientip.Key(r)); !ok {
					metrics.RateLimited.WithLabelValues(operationID).Inc()
					return nil, tooMany{detail: fmt.Sprintf("too many attempts from this address; try again in %d seconds", seconds(wait)), retryAfter: seconds(wait)}
				}
			}
			return f(ctx, w, r, request)
		}
	}
}

// oauthLimited applies the oauth limit name per client address to h.
func (s Server) oauthLimited(name string, h http.HandlerFunc) http.HandlerFunc {
	limiter := s.limits.oauth[name]
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodOptions {
			if ok, wait := limiter.Allow(clientip.Key(r)); !ok {
				metrics.RateLimited.WithLabelValues(name).Inc()
				w.Header().Set("Retry-After", strconv.Itoa(seconds(wait)))
				writeOAuth(w, http.StatusTooManyRequests, map[string]string{
					"error": "too_many_requests", "error_description": fmt.Sprintf("too many requests from this address; try again in %d seconds", seconds(wait)),
				})
				return
			}
		}
		if !limitBody(w, r, BodyLimit) {
			return
		}
		h(w, r)
	}
}

// isTooLarge reports whether err comes from reading past a body limit.
func isTooLarge(err error) (int64, bool) {
	var e *http.MaxBytesError
	if errors.As(err, &e) {
		return e.Limit, true
	}
	return 0, false
}
