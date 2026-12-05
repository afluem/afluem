package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/store"
)

const (
	// AccessTokenPrefix starts every OAuth access token, so /mcp tells it
	// from an API key.
	AccessTokenPrefix = "aflo_"
	// ConsentPath is the console page where a person allows or denies a
	// client.
	ConsentPath = "/authorize"

	oauthCodeLifetime   = 10 * time.Minute
	oauthAccessLifetime = time.Hour
)

// pkceChallenge is a base64url SHA-256 (RFC 7636 section 4.2).
var pkceChallenge = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// pkceVerifier is the verifier's alphabet and length (RFC 7636 section 4.1).
var pkceVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

// oauthError is an error of RFC 6749 section 4.1.2.1 or 5.2.
type oauthError struct {
	code, description string
}

func (e oauthError) Error() string { return e.code + ": " + e.description }

// authRequest is an authorization request after its client and redirect
// URI are known to be registered.
type authRequest struct {
	clientID, redirectURI, challenge, method, scope, resource, state string
}

// registered answers the client of an authorization request whose
// redirect URI it registered; anything else must never be redirected to.
func registered(ctx context.Context, q *store.Queries, clientID, redirectURI string) (store.OauthClient, error) {
	if clientID == "" || redirectURI == "" {
		return store.OauthClient{}, badRequest("client_id and redirect_uri are required")
	}
	c, err := q.GetOAuthClient(ctx, clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.OauthClient{}, badRequest("this client is not registered with the instance")
	}
	if err != nil {
		return store.OauthClient{}, fmt.Errorf("oauth client: %w", err)
	}
	if !slices.Contains(c.RedirectUris, redirectURI) {
		return store.OauthClient{}, badRequest("this redirect URI is not registered for the client")
	}
	return c, nil
}

// check answers the error to redirect with for a request of a registered
// client, or nil: PKCE with S256, the scope mcp, the resource /mcp.
func (r authRequest) check(publicURL string) error {
	switch {
	case r.method != "S256":
		return oauthError{"invalid_request", "code_challenge_method must be S256"}
	case !pkceChallenge.MatchString(r.challenge):
		return oauthError{"invalid_request", "code_challenge must be a base64url SHA-256"}
	case r.scope != "" && r.scope != MCPScope:
		return oauthError{"invalid_scope", "the only scope is mcp"}
	case r.resource != "" && strings.TrimSuffix(r.resource, "/") != origin(publicURL)+"/mcp":
		return oauthError{"invalid_target", "the only resource is " + origin(publicURL) + "/mcp"}
	}
	return nil
}

// redirectTo is the client's redirect URI with params, the state and the
// issuer (RFC 9207) added to any query it registered.
func redirectTo(redirectURI, state, issuer string, params url.Values) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return redirectURI
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", issuer)
	u.RawQuery = q.Encode()
	return u.String()
}

func (e oauthError) params() url.Values {
	return url.Values{"error": {e.code}, "error_description": {e.description}}
}

// OAuth serves the authorization server under /oauth/: authorize sends
// the browser to the console's consent page, and token exchanges a code
// for an access token.
func OAuth(d Deps) http.Handler {
	srv, log := newServer(d)
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/authorize", srv.authorize)
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) { srv.token(w, r, log) })
	return mux
}

// authorize checks an authorization request (RFC 6749 section 4.1.1) and
// sends the browser on: to the consent page with the request, back to the
// client with an error, or, for an unknown client or redirect URI, to the
// consent page with only the error.
func (s Server) authorize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := r.URL.Query()
	req := authRequest{
		clientID: p.Get("client_id"), redirectURI: p.Get("redirect_uri"), challenge: p.Get("code_challenge"),
		method: p.Get("code_challenge_method"), scope: p.Get("scope"), resource: p.Get("resource"), state: p.Get("state"),
	}
	if _, err := registered(r.Context(), store.New(s.pool), req.clientID, req.redirectURI); err != nil {
		var bad badRequest
		if !errors.As(err, &bad) {
			http.Error(w, "authorization unavailable", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, ConsentPath+"?"+url.Values{"error": {"invalid_client"}}.Encode(), http.StatusFound)
		return
	}
	issuer := origin(s.instance.PublicURL)
	if p.Get("response_type") != "code" {
		e := oauthError{"unsupported_response_type", "response_type must be code"}
		http.Redirect(w, r, redirectTo(req.redirectURI, req.state, issuer, e.params()), http.StatusFound)
		return
	}
	if err := req.check(s.instance.PublicURL); err != nil {
		var e oauthError
		errors.As(err, &e)
		http.Redirect(w, r, redirectTo(req.redirectURI, req.state, issuer, e.params()), http.StatusFound)
		return
	}
	next := url.Values{"client_id": {req.clientID}, "redirect_uri": {req.redirectURI}, "code_challenge": {req.challenge}, "code_challenge_method": {req.method}}
	for k, v := range map[string]string{"scope": req.scope, "resource": req.resource, "state": req.state} {
		if v != "" {
			next.Set(k, v)
		}
	}
	http.Redirect(w, r, ConsentPath+"?"+next.Encode(), http.StatusFound)
}

// GetOAuthConsent answers the client of an authorization request for the
// consent page.
func (s Server) GetOAuthConsent(ctx context.Context, req GetOAuthConsentRequestObject) (GetOAuthConsentResponseObject, error) {
	c, err := registered(ctx, store.New(s.pool), req.Params.ClientId, req.Params.RedirectUri)
	if err != nil {
		return nil, err
	}
	return GetOAuthConsent200JSONResponse{ClientId: c.ID, ClientName: c.Name, RedirectUri: req.Params.RedirectUri, Scope: MCPScope}, nil
}

// AnswerOAuthConsent issues a code for the signed-in person when they
// allow the client, and answers where the browser goes next.
func (s Server) AnswerOAuthConsent(ctx context.Context, req AnswerOAuthConsentRequestObject) (AnswerOAuthConsentResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("a body is required")
	}
	q := store.New(s.pool)
	if _, err := registered(ctx, q, b.ClientId, b.RedirectUri); err != nil {
		return nil, err
	}
	r := authRequest{
		clientID: b.ClientId, redirectURI: b.RedirectUri, challenge: b.CodeChallenge, method: string(b.CodeChallengeMethod),
		scope: deref(b.Scope), resource: deref(b.Resource), state: deref(b.State),
	}
	issuer := origin(s.instance.PublicURL)
	answer := func(params url.Values) AnswerOAuthConsentResponseObject {
		return AnswerOAuthConsent200JSONResponse{RedirectTo: redirectTo(r.redirectURI, r.state, issuer, params)}
	}
	if err := r.check(s.instance.PublicURL); err != nil {
		var e oauthError
		errors.As(err, &e)
		return answer(e.params()), nil
	}
	if !b.Allow {
		return answer(oauthError{"access_denied", "the person denied access"}.params()), nil
	}
	user := sessionUser(ctx)
	code, hash, err := auth.NewToken()
	if err != nil {
		return nil, fmt.Errorf("oauth consent: %w", err)
	}
	now := time.Now()
	if err := q.DeleteExpiredOAuthCodes(ctx, ts(now)); err != nil {
		return nil, fmt.Errorf("oauth consent: %w", err)
	}
	if err := q.InsertOAuthCode(ctx, store.InsertOAuthCodeParams{
		CodeHash: hash, ClientID: r.clientID, UserID: user.ID, RedirectUri: r.redirectURI,
		CodeChallenge: r.challenge, Scope: MCPScope, ExpiresAt: ts(now.Add(oauthCodeLifetime)),
	}); err != nil {
		return nil, fmt.Errorf("oauth consent: %w", err)
	}
	return answer(url.Values{"code": {code}}), nil
}

// tokenAnswer is the access token response of RFC 6749 section 5.1.
type tokenAnswer struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope"`
}

func writeOAuth(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeOAuthError(w http.ResponseWriter, e oauthError) {
	status := http.StatusBadRequest
	if e.code == "invalid_client" {
		status = http.StatusUnauthorized
	}
	writeOAuth(w, status, map[string]string{"error": e.code, "error_description": e.description})
}

// token exchanges an authorization code for an access token (RFC 6749
// section 4.1.3) after checking the client, the redirect URI and the PKCE
// verifier. A code is deleted as it is read, before those checks, so a
// failed exchange also uses it up.
func (s Server) token(w http.ResponseWriter, r *http.Request, log *slog.Logger) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, oauthError{"invalid_request", "send the parameters as application/x-www-form-urlencoded"})
		return
	}
	f := r.PostForm
	if f.Get("grant_type") != "authorization_code" {
		writeOAuthError(w, oauthError{"unsupported_grant_type", "grant_type must be authorization_code"})
		return
	}
	code, clientID, redirectURI, verifier := f.Get("code"), f.Get("client_id"), f.Get("redirect_uri"), f.Get("code_verifier")
	if clientID == "" {
		writeOAuthError(w, oauthError{"invalid_client", "client_id is required"})
		return
	}
	if code == "" || redirectURI == "" || !pkceVerifier.MatchString(verifier) {
		writeOAuthError(w, oauthError{"invalid_request", "code, redirect_uri and a code_verifier of 43 to 128 characters are required"})
		return
	}
	if res := f.Get("resource"); res != "" && strings.TrimSuffix(res, "/") != origin(s.instance.PublicURL)+"/mcp" {
		writeOAuthError(w, oauthError{"invalid_target", "the only resource is " + origin(s.instance.PublicURL) + "/mcp"})
		return
	}
	answer, err := s.exchange(r.Context(), code, clientID, redirectURI, verifier, time.Now())
	var e oauthError
	if errors.As(err, &e) {
		writeOAuthError(w, e)
		return
	}
	if err != nil {
		log.ErrorContext(r.Context(), "oauth token", "error", err)
		writeOAuth(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeOAuth(w, http.StatusOK, answer)
}

func (s Server) exchange(ctx context.Context, code, clientID, redirectURI, verifier string, now time.Time) (tokenAnswer, error) {
	invalid := oauthError{"invalid_grant", "the code is unknown, used, expired or was issued for another client, redirect URI or verifier"}
	c, err := store.New(s.pool).TakeOAuthCode(ctx, auth.TokenHash(code))
	if errors.Is(err, pgx.ErrNoRows) {
		return tokenAnswer{}, invalid
	}
	if err != nil {
		return tokenAnswer{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !c.ExpiresAt.Time.After(now) || c.ClientID != clientID || c.RedirectUri != redirectURI ||
		subtle.ConstantTimeCompare([]byte(challenge), []byte(c.CodeChallenge)) != 1 {
		return tokenAnswer{}, invalid
	}
	secret, _, err := auth.NewToken()
	if err != nil {
		return tokenAnswer{}, err
	}
	token := AccessTokenPrefix + secret
	var answer tokenAnswer
	err = inTx(ctx, s.pool, func(q *store.Queries) error {
		g, err := q.InsertOAuthGrant(ctx, store.InsertOAuthGrantParams{ClientID: c.ClientID, UserID: c.UserID, Scope: c.Scope, CreatedAt: ts(now)})
		if err != nil {
			return err
		}
		if err := q.InsertOAuthToken(ctx, store.InsertOAuthTokenParams{TokenHash: auth.TokenHash(token), GrantID: g.ID, Kind: "access", ExpiresAt: ts(now.Add(oauthAccessLifetime))}); err != nil {
			return err
		}
		answer = tokenAnswer{AccessToken: token, TokenType: "Bearer", ExpiresIn: int(oauthAccessLifetime / time.Second), Scope: g.Scope}
		return nil
	})
	return answer, err
}

// inTx runs f in one transaction and commits when it returns nil.
func inTx(ctx context.Context, pool *pgxpool.Pool, f func(*store.Queries) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := f(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
