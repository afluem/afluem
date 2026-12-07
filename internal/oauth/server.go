package oauth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/store"
)

const (
	// AccessTokenPrefix starts every access token the instance issues, so
	// /mcp tells it from an API key.
	AccessTokenPrefix = "aflo_"
	// RefreshTokenPrefix starts every refresh token.
	RefreshTokenPrefix = "aflr_"
	// ClientIDPrefix starts the id of every client registered over RFC 7591.
	ClientIDPrefix = "cli_"

	// CodeLifetime, AccessLifetime and RefreshLifetime are how long a
	// code and each token work.
	CodeLifetime    = 10 * time.Minute
	AccessLifetime  = time.Hour
	RefreshLifetime = 30 * 24 * time.Hour

	// MaxUnusedClients bounds the clients nobody authorized within
	// auth.UnusedClient: registration needs no credentials.
	MaxUnusedClients = 1000
)

var (
	// ErrUnknownClient means no client has the id.
	ErrUnknownClient = errors.New("oauth: this client is not registered with the instance")
	// ErrRedirect means the client did not register the redirect URI.
	ErrRedirect = errors.New("oauth: this redirect URI is not registered for the client")
	// ErrInvalidCode means a code is unknown, used, expired or was issued
	// for another client, redirect URI or verifier.
	ErrInvalidCode = errors.New("oauth: the code is unknown, used, expired or was issued for another client, redirect URI or verifier")
	// ErrInvalidRefresh means a refresh token is unknown, used, expired,
	// revoked or was issued for another client.
	ErrInvalidRefresh = errors.New("oauth: the refresh token is unknown, used, expired, revoked or was issued for another client")
	// ErrInvalidAccess means an access token is unknown, expired or revoked.
	ErrInvalidAccess = errors.New("oauth: the access token is unknown, expired or revoked")
	// ErrOtherClient means a token was issued to another client.
	ErrOtherClient = errors.New("oauth: the token was issued to another client")
	// ErrTooManyClients means too many clients registered that nobody allowed.
	ErrTooManyClients = errors.New("oauth: too many clients registered that nobody allowed; try again later")
	// ErrNoGrant means no grant in force has the id.
	ErrNoGrant = errors.New("oauth: no connected MCP client has this id")
	// ErrNotAuthorizer means a member disconnects a client someone else
	// authorized.
	ErrNotAuthorizer = errors.New("oauth: only the person who authorized the client or an admin may disconnect it")
)

// Tokens are a new access token and refresh token of a grant.
type Tokens struct {
	Access, Refresh, Scope string
}

// Client answers the client clientID whose redirect URI redirectURI is.
func Client(ctx context.Context, db store.DBTX, clientID, redirectURI string) (store.OauthClient, error) {
	c, err := store.New(db).GetOAuthClient(ctx, clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.OauthClient{}, ErrUnknownClient
	}
	if err != nil {
		return store.OauthClient{}, fmt.Errorf("oauth: client: %w", err)
	}
	if !RedirectMatches(c.RedirectUris, redirectURI) {
		return store.OauthClient{}, ErrRedirect
	}
	return c, nil
}

// Loopback reports whether host is this machine.
func Loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// RedirectMatches says whether given is one of the registered redirect
// URIs; a loopback one matches on any port (RFC 8252 section 7.3).
func RedirectMatches(registered []string, given string) bool {
	if slices.Contains(registered, given) {
		return true
	}
	g, err := url.Parse(given)
	if err != nil || g.Scheme != "http" || !Loopback(g.Hostname()) {
		return false
	}
	for _, r := range registered {
		u, err := url.Parse(r)
		if err == nil && u.Scheme == "http" && u.Hostname() == g.Hostname() && u.EscapedPath() == g.EscapedPath() && u.RawQuery == g.RawQuery && g.Fragment == "" {
			return true
		}
	}
	return false
}

// Register adds a public client and answers its id; registration needs
// no credentials, so at most MaxUnusedClients nobody authorized are kept.
func Register(ctx context.Context, pool *pgxpool.Pool, name string, redirectURIs []string, now time.Time) (string, error) {
	secret, _, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	id := ClientIDPrefix + secret[:22]
	err = inTx(ctx, pool, func(q *store.Queries) error {
		unused, err := q.CountUnusedOAuthClients(ctx, store.Time(now.Add(-auth.UnusedClient)))
		if err != nil {
			return err
		}
		if unused >= MaxUnusedClients {
			return ErrTooManyClients
		}
		return q.InsertOAuthClient(ctx, store.InsertOAuthClientParams{ID: id, Name: name, RedirectUris: redirectURIs, CreatedAt: store.Time(now)})
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// IssueCode stores a code of clientID for user, bound to the redirect
// URI and the PKCE challenge, and answers it.
func IssueCode(ctx context.Context, db store.DBTX, clientID string, user pgtype.UUID, redirectURI, challenge, scope string, now time.Time) (string, error) {
	code, hash, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	if err := store.New(db).InsertOAuthCode(ctx, store.InsertOAuthCodeParams{
		CodeHash: hash, ClientID: clientID, UserID: user, RedirectUri: redirectURI,
		CodeChallenge: challenge, Scope: scope, ExpiresAt: store.Time(now.Add(CodeLifetime)),
	}); err != nil {
		return "", fmt.Errorf("oauth: code: %w", err)
	}
	return code, nil
}

// Exchange turns a code into the first tokens of a grant, after checking
// the client, the redirect URI and the PKCE verifier. The code is deleted
// as it is read, before those checks, so a failed exchange also uses it
// up. The grant replaces any other of the same client and person.
func Exchange(ctx context.Context, pool *pgxpool.Pool, code, clientID, redirectURI, verifier string, now time.Time) (Tokens, error) {
	c, err := store.New(pool).TakeOAuthCode(ctx, auth.TokenHash(code))
	if errors.Is(err, pgx.ErrNoRows) {
		return Tokens{}, ErrInvalidCode
	}
	if err != nil {
		return Tokens{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !c.ExpiresAt.Time.After(now) || c.ClientID != clientID || c.RedirectUri != redirectURI ||
		subtle.ConstantTimeCompare([]byte(challenge), []byte(c.CodeChallenge)) != 1 {
		return Tokens{}, ErrInvalidCode
	}
	var out Tokens
	err = inTx(ctx, pool, func(q *store.Queries) error {
		revoked, err := q.RevokeOAuthGrantsOf(ctx, store.RevokeOAuthGrantsOfParams{ClientID: c.ClientID, UserID: c.UserID, At: store.Time(now)})
		if err != nil {
			return err
		}
		if err := q.DeleteOAuthGrantTokens(ctx, revoked); err != nil {
			return err
		}
		g, err := q.InsertOAuthGrant(ctx, store.InsertOAuthGrantParams{ClientID: c.ClientID, UserID: c.UserID, Scope: c.Scope, CreatedAt: store.Time(now)})
		if err != nil {
			return err
		}
		out, err = issue(ctx, q, g.ID, g.Scope, now)
		return err
	})
	return out, err
}

// Refresh rotates a refresh token: the one sent is marked used and a new
// pair is issued. A refresh token sent a second time means it leaked, so
// the whole grant is revoked (OAuth 2.0 Security BCP, section 4.14.2).
func Refresh(ctx context.Context, pool *pgxpool.Pool, refreshToken, clientID string, now time.Time) (Tokens, error) {
	var (
		out    Tokens
		reused bool
	)
	err := inTx(ctx, pool, func(q *store.Queries) error {
		t, err := q.GetOAuthRefreshForUpdate(ctx, auth.TokenHash(refreshToken))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidRefresh
		}
		if err != nil {
			return err
		}
		if t.ClientID != clientID || t.RevokedAt.Valid || !t.ExpiresAt.Time.After(now) {
			return ErrInvalidRefresh
		}
		if t.UsedAt.Valid {
			reused = true
			if err := q.RevokeOAuthGrant(ctx, store.RevokeOAuthGrantParams{ID: t.GrantID, At: store.Time(now)}); err != nil {
				return err
			}
			return q.DeleteOAuthGrantTokens(ctx, []pgtype.UUID{t.GrantID})
		}
		if err := q.MarkOAuthTokenUsed(ctx, store.MarkOAuthTokenUsedParams{TokenHash: auth.TokenHash(refreshToken), At: store.Time(now)}); err != nil {
			return err
		}
		out, err = issue(ctx, q, t.GrantID, t.Scope, now)
		return err
	})
	if err == nil && reused {
		return Tokens{}, ErrInvalidRefresh
	}
	return out, err
}

// issue stores a new access token and refresh token of a grant, by hash.
func issue(ctx context.Context, q *store.Queries, grant pgtype.UUID, scope string, now time.Time) (Tokens, error) {
	access, _, err := auth.NewToken()
	if err != nil {
		return Tokens{}, err
	}
	refresh, _, err := auth.NewToken()
	if err != nil {
		return Tokens{}, err
	}
	t := Tokens{Access: AccessTokenPrefix + access, Refresh: RefreshTokenPrefix + refresh, Scope: scope}
	for _, p := range []store.InsertOAuthTokenParams{
		{TokenHash: auth.TokenHash(t.Access), GrantID: grant, Kind: "access", ExpiresAt: store.Time(now.Add(AccessLifetime))},
		{TokenHash: auth.TokenHash(t.Refresh), GrantID: grant, Kind: "refresh", ExpiresAt: store.Time(now.Add(RefreshLifetime))},
	} {
		if err := q.InsertOAuthToken(ctx, p); err != nil {
			return Tokens{}, err
		}
	}
	return t, nil
}

// Revoke ends the grant of an access or refresh token of clientID (RFC
// 7009): both of its tokens stop working. An unknown token is no error.
func Revoke(ctx context.Context, pool *pgxpool.Pool, token, clientID string, now time.Time) error {
	return inTx(ctx, pool, func(q *store.Queries) error {
		g, err := q.GetOAuthTokenGrant(ctx, auth.TokenHash(token))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if g.ClientID != clientID {
			return ErrOtherClient
		}
		if err := q.RevokeOAuthGrant(ctx, store.RevokeOAuthGrantParams{ID: g.GrantID, At: store.Time(now)}); err != nil {
			return err
		}
		return q.DeleteOAuthGrantTokens(ctx, []pgtype.UUID{g.GrantID})
	})
}

// Access answers the grant of an access token that is not expired and
// whose grant is not revoked, and records that the grant was used.
func Access(ctx context.Context, db store.DBTX, token string, now time.Time) (store.GetOAuthAccessRow, error) {
	if !strings.HasPrefix(token, AccessTokenPrefix) {
		return store.GetOAuthAccessRow{}, ErrInvalidAccess
	}
	q := store.New(db)
	row, err := q.GetOAuthAccess(ctx, auth.TokenHash(token))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !row.ExpiresAt.Time.After(now)) {
		return store.GetOAuthAccessRow{}, ErrInvalidAccess
	}
	if err != nil {
		return store.GetOAuthAccessRow{}, fmt.Errorf("oauth: access: %w", err)
	}
	if err := q.TouchOAuthGrant(ctx, store.TouchOAuthGrantParams{ID: row.GrantID, At: store.Time(now)}); err != nil {
		return store.GetOAuthAccessRow{}, fmt.Errorf("oauth: access: %w", err)
	}
	return row, nil
}

// Grants answers how many grants are in force at now, not revoked and
// with a token that has not expired, and limit of them from offset,
// newest first.
func Grants(ctx context.Context, db store.DBTX, offset, limit int, now time.Time) (int, []store.ListOAuthGrantsRow, error) {
	q := store.New(db)
	total, err := q.CountOAuthGrants(ctx, store.Time(now))
	if err != nil {
		return 0, nil, fmt.Errorf("oauth: count grants: %w", err)
	}
	rows, err := q.ListOAuthGrants(ctx, store.ListOAuthGrantsParams{
		Now: store.Time(now), RowLimit: int32(limit), RowOffset: int32(min(offset, int(total))), //nolint:gosec // G115: callers page at most 100 rows and offset at most the count
	})
	if err != nil {
		return 0, nil, fmt.Errorf("oauth: list grants: %w", err)
	}
	return int(total), rows, nil
}

// Disconnect revokes the grant id and deletes its tokens; only the
// person who authorized it or an admin may.
func Disconnect(ctx context.Context, pool *pgxpool.Pool, id string, user store.User, now time.Time) error {
	var gid pgtype.UUID
	if err := gid.Scan(id); err != nil {
		return ErrNoGrant
	}
	return inTx(ctx, pool, func(q *store.Queries) error {
		g, err := q.GetOAuthGrant(ctx, gid)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && g.RevokedAt.Valid) {
			return ErrNoGrant
		}
		if err != nil {
			return fmt.Errorf("oauth: disconnect: %w", err)
		}
		if g.UserID != user.ID && !auth.Admin(user) {
			return ErrNotAuthorizer
		}
		if err := q.RevokeOAuthGrant(ctx, store.RevokeOAuthGrantParams{ID: g.ID, At: store.Time(now)}); err != nil {
			return fmt.Errorf("oauth: disconnect: %w", err)
		}
		return q.DeleteOAuthGrantTokens(ctx, []pgtype.UUID{g.ID})
	})
}

// inTx runs f in one transaction and commits when it returns nil.
func inTx(ctx context.Context, pool *pgxpool.Pool, f func(*store.Queries) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return f(store.New(tx)) })
}
