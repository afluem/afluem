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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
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

	// RefreshTokenPrefix starts every OAuth refresh token.
	RefreshTokenPrefix = "aflr_"

	oauthCodeLifetime    = 10 * time.Minute
	oauthAccessLifetime  = time.Hour
	oauthRefreshLifetime = 30 * 24 * time.Hour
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
// redirect URI it registered (a loopback one on any port); anything else
// must never be redirected to.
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
	if !redirectMatches(c.RedirectUris, redirectURI) {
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
// the browser to the console's consent page, token exchanges a code or a
// refresh token for new tokens, revoke ends a grant and register adds a
// client.
func OAuth(d Deps) http.Handler {
	srv, log := newServer(d)
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/authorize", srv.authorize)
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) { srv.token(w, r, log) })
	mux.HandleFunc("/oauth/revoke", func(w http.ResponseWriter, r *http.Request) { srv.revoke(w, r, log) })
	mux.HandleFunc("/oauth/register", func(w http.ResponseWriter, r *http.Request) { srv.register(w, r, log) })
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
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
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

// oauthForm answers the form of a POST to the token or revocation
// endpoint, which any origin may call, or false once it has answered.
func oauthForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.WriteHeader(http.StatusNoContent)
		return nil, false
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, oauthError{"invalid_request", "send the parameters as application/x-www-form-urlencoded"})
		return nil, false
	}
	if r.PostForm.Get("client_id") == "" {
		writeOAuthError(w, oauthError{"invalid_client", "client_id is required"})
		return nil, false
	}
	return r.PostForm, true
}

// token answers the authorization_code grant (RFC 6749 section 4.1.3)
// and the refresh_token grant (section 6) with a new access token and a
// new refresh token.
func (s Server) token(w http.ResponseWriter, r *http.Request, log *slog.Logger) {
	f, ok := oauthForm(w, r)
	if !ok {
		return
	}
	if res := f.Get("resource"); res != "" && strings.TrimSuffix(res, "/") != origin(s.instance.PublicURL)+"/mcp" {
		writeOAuthError(w, oauthError{"invalid_target", "the only resource is " + origin(s.instance.PublicURL) + "/mcp"})
		return
	}
	var (
		answer tokenAnswer
		err    error
	)
	now := time.Now()
	switch f.Get("grant_type") {
	case "authorization_code":
		code, redirectURI, verifier := f.Get("code"), f.Get("redirect_uri"), f.Get("code_verifier")
		if code == "" || redirectURI == "" || !pkceVerifier.MatchString(verifier) {
			writeOAuthError(w, oauthError{"invalid_request", "code, redirect_uri and a code_verifier of 43 to 128 characters are required"})
			return
		}
		answer, err = s.exchange(r.Context(), code, f.Get("client_id"), redirectURI, verifier, now)
	case "refresh_token":
		if f.Get("refresh_token") == "" {
			writeOAuthError(w, oauthError{"invalid_request", "refresh_token is required"})
			return
		}
		if sc := f.Get("scope"); sc != "" && sc != MCPScope {
			writeOAuthError(w, oauthError{"invalid_scope", "the only scope is mcp"})
			return
		}
		answer, err = s.refresh(r.Context(), f.Get("refresh_token"), f.Get("client_id"), now)
	default:
		writeOAuthError(w, oauthError{"unsupported_grant_type", "grant_type must be authorization_code or refresh_token"})
		return
	}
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

// exchange turns a code into the first tokens of a grant, after checking
// the client, the redirect URI and the PKCE verifier. The code is deleted
// as it is read, before those checks, so a failed exchange also uses it
// up. The grant replaces any other of the same client and person.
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
	var answer tokenAnswer
	err = inTx(ctx, s.pool, func(q *store.Queries) error {
		if err := q.RevokeOAuthGrantsOf(ctx, store.RevokeOAuthGrantsOfParams{ClientID: c.ClientID, UserID: c.UserID, At: ts(now)}); err != nil {
			return err
		}
		if err := q.DeleteRevokedOAuthTokens(ctx, ts(now)); err != nil {
			return err
		}
		g, err := q.InsertOAuthGrant(ctx, store.InsertOAuthGrantParams{ClientID: c.ClientID, UserID: c.UserID, Scope: c.Scope, CreatedAt: ts(now)})
		if err != nil {
			return err
		}
		answer, err = issue(ctx, q, g.ID, g.Scope, now)
		return err
	})
	return answer, err
}

// refresh rotates a refresh token: the one sent is marked used and a new
// pair is issued. A refresh token sent a second time means it leaked, so
// the whole grant is revoked (OAuth 2.0 Security BCP, section 4.14.2).
func (s Server) refresh(ctx context.Context, refreshToken, clientID string, now time.Time) (tokenAnswer, error) {
	invalid := oauthError{"invalid_grant", "the refresh token is unknown, used, expired, revoked or was issued for another client"}
	var (
		answer tokenAnswer
		reused bool
	)
	err := inTx(ctx, s.pool, func(q *store.Queries) error {
		t, err := q.GetOAuthRefreshForUpdate(ctx, auth.TokenHash(refreshToken))
		if errors.Is(err, pgx.ErrNoRows) {
			return invalid
		}
		if err != nil {
			return err
		}
		if t.ClientID != clientID || t.RevokedAt.Valid || !t.ExpiresAt.Time.After(now) {
			return invalid
		}
		if t.UsedAt.Valid {
			reused = true
			if err := q.RevokeOAuthGrant(ctx, store.RevokeOAuthGrantParams{ID: t.GrantID, At: ts(now)}); err != nil {
				return err
			}
			return q.DeleteRevokedOAuthTokens(ctx, ts(now))
		}
		if err := q.MarkOAuthTokenUsed(ctx, store.MarkOAuthTokenUsedParams{TokenHash: auth.TokenHash(refreshToken), At: ts(now)}); err != nil {
			return err
		}
		answer, err = issue(ctx, q, t.GrantID, t.Scope, now)
		return err
	})
	if err == nil && reused {
		return tokenAnswer{}, invalid
	}
	return answer, err
}

// issue stores a new access token and refresh token of a grant, by hash.
func issue(ctx context.Context, q *store.Queries, grant pgtype.UUID, scope string, now time.Time) (tokenAnswer, error) {
	access, _, err := auth.NewToken()
	if err != nil {
		return tokenAnswer{}, err
	}
	refresh, _, err := auth.NewToken()
	if err != nil {
		return tokenAnswer{}, err
	}
	a := tokenAnswer{
		AccessToken: AccessTokenPrefix + access, TokenType: "Bearer", ExpiresIn: int(oauthAccessLifetime / time.Second),
		RefreshToken: RefreshTokenPrefix + refresh, Scope: scope,
	}
	for _, t := range []store.InsertOAuthTokenParams{
		{TokenHash: auth.TokenHash(a.AccessToken), GrantID: grant, Kind: "access", ExpiresAt: ts(now.Add(oauthAccessLifetime))},
		{TokenHash: auth.TokenHash(a.RefreshToken), GrantID: grant, Kind: "refresh", ExpiresAt: ts(now.Add(oauthRefreshLifetime))},
	} {
		if err := q.InsertOAuthToken(ctx, t); err != nil {
			return tokenAnswer{}, err
		}
	}
	return a, nil
}

// revoke ends the grant of an access or refresh token (RFC 7009): both
// of its tokens stop working. An unknown token is answered 200 as well.
func (s Server) revoke(w http.ResponseWriter, r *http.Request, log *slog.Logger) {
	f, ok := oauthForm(w, r)
	if !ok {
		return
	}
	token := f.Get("token")
	if token == "" {
		writeOAuthError(w, oauthError{"invalid_request", "token is required"})
		return
	}
	err := inTx(r.Context(), s.pool, func(q *store.Queries) error {
		g, err := q.GetOAuthTokenGrant(r.Context(), auth.TokenHash(token))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if g.ClientID != f.Get("client_id") {
			return oauthError{"invalid_client", "the token was issued to another client"}
		}
		now := time.Now()
		if err := q.RevokeOAuthGrant(r.Context(), store.RevokeOAuthGrantParams{ID: g.GrantID, At: ts(now)}); err != nil {
			return err
		}
		return q.DeleteRevokedOAuthTokens(r.Context(), ts(now))
	})
	var e oauthError
	if errors.As(err, &e) {
		writeOAuthError(w, e)
		return
	}
	if err != nil {
		log.ErrorContext(r.Context(), "oauth revoke", "error", err)
		writeOAuth(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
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
