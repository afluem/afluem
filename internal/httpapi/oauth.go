package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/afluem/afluem/internal/oauth"
	"github.com/afluem/afluem/internal/store"
)

const (
	oauthCookie   = "afluem_oauth"
	oauthLifetime = 10 * time.Minute
)

// Error codes FinishOAuth passes to Log in.
const (
	oauthFailed     = "oauth_failed"
	noVerifiedEmail = "no_verified_email"
	signupClosed    = "signup_closed"
)

var errSignupClosed = errors.New("sign up is closed to this email")

func (s Server) redirectURI(provider string) string {
	return strings.TrimSuffix(s.instance.PublicURL, "/") + "/v1/auth/" + provider + "/callback"
}

func (s Server) oauthCookie(value string, maxAge int) *http.Cookie {
	c := s.cookie(value, maxAge) //nolint:gosec // G124: Secure follows AFLUEM_PUBLIC_URL, so http://localhost can sign in
	c.Name, c.Path = oauthCookie, "/v1/auth/"
	return c
}

// StartOAuth sends the browser to the provider with a state and a PKCE
// challenge, whose values wait in a short cookie.
func (s Server) StartOAuth(ctx context.Context, req StartOAuthRequestObject) (StartOAuthResponseObject, error) {
	name := string(req.Provider)
	p, ok := s.instance.OAuth[name]
	if !ok {
		return nil, notFound("sign-in with " + name + " is not configured on this instance")
	}
	state, err := oauth.Random()
	if err != nil {
		return nil, err
	}
	verifier, err := oauth.Random()
	if err != nil {
		return nil, err
	}
	if jar, ok := ctx.Value(cookieContext{}).(*cookieJar); ok {
		jar.set = append(jar.set, s.oauthCookie(name+"."+state+"."+verifier, int(oauthLifetime/time.Second)))
	}
	return StartOAuth302Response{Headers: StartOAuth302ResponseHeaders{Location: p.AuthCodeURL(state, verifier, s.redirectURI(name))}}, nil
}

func toLogin(code string) FinishOAuth302Response {
	return FinishOAuth302Response{Headers: FinishOAuth302ResponseHeaders{Location: "/login?" + url.Values{"error": {code}}.Encode()}}
}

// FinishOAuth checks the state, reads the provider's verified email and
// signs in the account it belongs to, creating it when the instance lets
// that email sign up.
func (s Server) FinishOAuth(ctx context.Context, req FinishOAuthRequestObject) (FinishOAuthResponseObject, error) {
	name := string(req.Provider)
	p, ok := s.instance.OAuth[name]
	if !ok {
		return nil, notFound("sign-in with " + name + " is not configured on this instance")
	}
	jar, _ := ctx.Value(cookieContext{}).(*cookieJar)
	if jar == nil {
		return toLogin(oauthFailed), nil
	}
	jar.set = append(jar.set, s.oauthCookie("", -1))
	parts := strings.Split(jar.oauth, ".")
	state := deref(req.Params.State)
	if len(parts) != 3 || parts[0] != name || state == "" || subtle.ConstantTimeCompare([]byte(parts[1]), []byte(state)) != 1 {
		return toLogin(oauthFailed), nil
	}
	if req.Params.Error != nil || deref(req.Params.Code) == "" {
		return toLogin(oauthFailed), nil
	}
	token, err := p.Exchange(ctx, *req.Params.Code, parts[2], s.redirectURI(name))
	if err != nil {
		s.logError(ctx, "oauth exchange", err)
		return toLogin(oauthFailed), nil
	}
	id, err := p.Identity(ctx, token)
	if errors.Is(err, oauth.ErrNoVerifiedEmail) {
		return toLogin(noVerifiedEmail), nil
	}
	if err != nil {
		s.logError(ctx, "oauth identity", err)
		return toLogin(oauthFailed), nil
	}
	err = s.signInIdentity(ctx, name, id)
	if errors.Is(err, errSignupClosed) {
		return toLogin(signupClosed), nil
	}
	if err != nil {
		s.logError(ctx, "oauth sign in", err)
		return toLogin(oauthFailed), nil
	}
	return FinishOAuth302Response{Headers: FinishOAuth302ResponseHeaders{Location: "/"}}, nil
}

// signInIdentity signs in the user linked to the provider account, or the
// user with its email, linking it; otherwise it creates the first admin,
// or a member of an allowed domain.
func (s Server) signInIdentity(ctx context.Context, provider string, id oauth.Identity) error {
	email := strings.ToLower(strings.TrimSpace(id.Email))
	now := time.Now()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		user, err := q.GetIdentityUser(ctx, store.GetIdentityUserParams{Provider: provider, Subject: id.Subject})
		if err == nil {
			return s.startSession(ctx, q, user, now)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		user, err = q.GetUserByEmail(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			user, err = s.createFromIdentity(ctx, tx, q, email, id.Name, now)
		}
		if err != nil {
			return err
		}
		if err := q.InsertIdentity(ctx, store.InsertIdentityParams{Provider: provider, Subject: id.Subject, UserID: user.ID, Email: email, At: ts(now)}); err != nil {
			return err
		}
		return s.startSession(ctx, q, user, now)
	})
}

func (s Server) createFromIdentity(ctx context.Context, tx pgx.Tx, q *store.Queries, email, name string, now time.Time) (store.User, error) {
	local, domain, _ := strings.Cut(email, "@")
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		name = local
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, setupLock); err != nil {
		return store.User{}, err
	}
	user, err := q.InsertFirstAdmin(ctx, store.InsertFirstAdminParams{Email: email, Name: name, At: ts(now)})
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return user, err
	}
	allowed, err := q.SignupDomainAllowed(ctx, domain)
	if err != nil {
		return store.User{}, err
	}
	if !allowed {
		return store.User{}, errSignupClosed
	}
	user, err = q.InsertMember(ctx, store.InsertMemberParams{Email: email, Name: name, At: ts(now)})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return store.User{}, errors.New("the email signed up at the same time")
	}
	return user, err
}

func (s Server) logError(ctx context.Context, msg string, err error) {
	if s.instance.Log != nil {
		s.instance.Log.ErrorContext(ctx, msg, "error", err)
	}
}
