package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/store"
)

const (
	loginFailures = 10
	loginWindow   = 15 * time.Minute
	setupLock     = 7012
)

var errSignedOut = errors.New("sign in to use the API")

type userContext struct{}

type cookieContext struct{}

type cookieJar struct {
	token string
	oauth string
	set   []*http.Cookie
}

var publicOperations = map[string]bool{
	"GetHealth": true, "GetAuthState": true, "SignUp": true, "VerifySignUp": true, "LogIn": true, "LogOut": true,
	"StartOAuth": true, "FinishOAuth": true,
}

// sessions turns away a request that changes something from another
// origin, and lets an operation that is not public through only with a
// signed-in user, which it puts in the context. SendEmail authenticates
// with an API key instead.
func sessions(srv Server) StrictMiddlewareFunc {
	public := ""
	if u, err := url.Parse(srv.instance.PublicURL); err == nil {
		public = u.Host
	}
	return func(f StrictHandlerFunc, operationID string) StrictHandlerFunc {
		if operationID == "SendEmail" {
			return f
		}
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r, public) {
				return nil, problem{http.StatusForbidden, "a request that changes something must come from the console of this instance"}
			}
			jar := &cookieJar{}
			if c, err := r.Cookie(auth.CookieName); err == nil {
				jar.token = c.Value
			}
			if c, err := r.Cookie(oauthCookie); err == nil {
				jar.oauth = c.Value
			}
			ctx = context.WithValue(ctx, cookieContext{}, jar)
			if !publicOperations[operationID] {
				user, err := srv.session(ctx, r, jar.token)
				if errors.Is(err, errSignedOut) {
					return nil, problem{http.StatusUnauthorized, errSignedOut.Error()}
				}
				if err != nil {
					return nil, fmt.Errorf("session: %w", err)
				}
				ctx = context.WithValue(ctx, userContext{}, user)
				requestlog.NoteOf(ctx).SetActor(requestlog.Actor{Type: requestlog.ActorUser, ID: user.ID.String(), Name: user.Email})
			}
			resp, err := f(ctx, w, r, request)
			for _, c := range jar.set {
				http.SetCookie(w, c)
			}
			return resp, err
		}
	}
}

func sameOrigin(r *http.Request, public string) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		return err == nil && (u.Host == r.Host || (public != "" && u.Host == public))
	}
	site := r.Header.Get("Sec-Fetch-Site")
	return site != "cross-site" && site != "same-site"
}

func (s Server) session(ctx context.Context, r *http.Request, token string) (store.User, error) {
	if s.instance.Session != nil {
		return s.instance.Session(r)
	}
	if token == "" {
		return store.User{}, errSignedOut
	}
	q := store.New(s.pool)
	row, err := q.GetSessionUser(ctx, auth.TokenHash(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, errSignedOut
	}
	if err != nil {
		return store.User{}, err
	}
	now := time.Now()
	if !row.ExpiresAt.Time.After(now) || row.LastSeenAt.Time.Add(auth.IdleTimeout).Before(now) {
		return store.User{}, errSignedOut
	}
	if err := q.TouchSession(ctx, store.TouchSessionParams{TokenHash: row.TokenHash, At: ts(now)}); err != nil {
		return store.User{}, err
	}
	return row.User, nil
}

func (s Server) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // G124: Secure follows AFLUEM_PUBLIC_URL, so http://localhost can sign in
		Name: auth.CookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(s.instance.PublicURL, "https://"),
	}
}

// startSession stores a new session of user and puts its cookie in the jar.
func (s Server) startSession(ctx context.Context, q *store.Queries, user store.User, now time.Time) error {
	token, hash, err := auth.NewToken()
	if err != nil {
		return err
	}
	if err := q.InsertSession(ctx, store.InsertSessionParams{TokenHash: hash, UserID: user.ID, At: ts(now), ExpiresAt: ts(now.Add(auth.MaxAge))}); err != nil {
		return err
	}
	if err := q.DeleteExpiredSessions(ctx, store.DeleteExpiredSessionsParams{At: ts(now), IdleBefore: ts(now.Add(-auth.IdleTimeout))}); err != nil {
		return err
	}
	if jar, ok := ctx.Value(cookieContext{}).(*cookieJar); ok {
		jar.set = append(jar.set, s.cookie(token, int(auth.MaxAge/time.Second)))
	}
	return nil
}

func userOf(u store.User) User {
	return User{Id: u.ID.String(), Email: u.Email, Name: u.Name, Role: UserRole(u.Role), CreatedAt: u.CreatedAt.Time.UTC()}
}

// GetAuthState answers whether the first admin is still to be created
// and whether people of an allowed domain may sign up.
func (s Server) GetAuthState(ctx context.Context, _ GetAuthStateRequestObject) (GetAuthStateResponseObject, error) {
	q := store.New(s.pool)
	n, err := q.CountUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth state: %w", err)
	}
	open := false
	if n > 0 {
		if open, err = s.signupOpen(ctx, q); err != nil {
			return nil, fmt.Errorf("auth state: %w", err)
		}
	}
	providers := []AuthStateProviders{}
	for _, p := range []AuthStateProviders{AuthStateProvidersGithub, AuthStateProvidersGoogle} {
		if _, ok := s.instance.OAuth[string(p)]; ok {
			providers = append(providers, p)
		}
	}
	return GetAuthState200JSONResponse{SetupRequired: n == 0, SignupOpen: open, Providers: providers}, nil
}

// SignUp creates the first admin and signs them in; once a user exists,
// it emails a sign-up code to an address of an allowed domain.
func (s Server) SignUp(ctx context.Context, req SignUpRequestObject) (SignUpResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("email and password are required")
	}
	a, err := mail.ParseAddress(strings.TrimSpace(b.Email))
	if err != nil || !strings.Contains(a.Address, "@") {
		return nil, badRequest("email must be an email address")
	}
	email := strings.ToLower(a.Address)
	name := strings.TrimSpace(deref(b.Name))
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	if len([]rune(name)) > 100 {
		return nil, badRequest("name must be at most 100 characters")
	}
	n, err := store.New(s.pool).CountUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	if n > 0 {
		return s.signUpMember(ctx, email, name, b.Password)
	}
	hash, err := auth.Hash(ctx, b.Password)
	if errors.Is(err, auth.ErrPassword) {
		return nil, badRequest(err.Error()[len("auth: "):])
	}
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	now := time.Now()
	var user store.User
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, setupLock); err != nil {
			return err
		}
		q := store.New(tx)
		user, err = q.InsertFirstAdmin(ctx, store.InsertFirstAdminParams{Email: email, Name: name, PasswordHash: &hash, At: ts(now)})
		if err != nil {
			return err
		}
		return s.startSession(ctx, q, user, now)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, problem{http.StatusForbidden, "sign up is closed: this instance already has an admin"}
	}
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	return SignUp201JSONResponse(userOf(user)), nil
}

// LogIn checks the email and password and starts a session.
func (s Server) LogIn(ctx context.Context, req LogInRequestObject) (LogInResponseObject, error) {
	b := req.Body
	if b == nil || b.Email == "" || b.Password == "" {
		return nil, badRequest("email and password are required")
	}
	if len(b.Password) > auth.MaxPassword*4 {
		return nil, badRequest("password is too long")
	}
	q := store.New(s.pool)
	now := time.Now()
	user, err := q.GetUserByEmail(ctx, strings.TrimSpace(b.Email))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("log in: %w", err)
	}
	found := err == nil
	if found && user.FailedLogins >= loginFailures && user.FailedSince.Valid && user.FailedSince.Time.After(now.Add(-loginWindow)) {
		return nil, problem{http.StatusTooManyRequests, "too many failed logins; try again in 15 minutes"}
	}
	ok, err := auth.Verify(ctx, b.Password, deref(user.PasswordHash))
	if err != nil {
		return nil, fmt.Errorf("log in: %w", err)
	}
	if !found || !ok {
		if found {
			if err := q.RecordFailedLogin(ctx, store.RecordFailedLoginParams{ID: user.ID, WindowStart: ts(now.Add(-loginWindow)), At: ts(now)}); err != nil {
				return nil, fmt.Errorf("log in: %w", err)
			}
		}
		return nil, problem{http.StatusUnauthorized, "the email or the password is wrong"}
	}
	if err := q.ClearFailedLogins(ctx, user.ID); err != nil {
		return nil, fmt.Errorf("log in: %w", err)
	}
	if err := s.startSession(ctx, q, user, now); err != nil {
		return nil, fmt.Errorf("log in: %w", err)
	}
	return LogIn200JSONResponse(userOf(user)), nil
}

// LogOut ends the session of the cookie, if any, and clears the cookie.
func (s Server) LogOut(ctx context.Context, _ LogOutRequestObject) (LogOutResponseObject, error) {
	jar, _ := ctx.Value(cookieContext{}).(*cookieJar)
	if jar != nil && jar.token != "" {
		if err := store.New(s.pool).DeleteSession(ctx, auth.TokenHash(jar.token)); err != nil {
			return nil, fmt.Errorf("log out: %w", err)
		}
	}
	if jar != nil {
		jar.set = append(jar.set, s.cookie("", -1))
	}
	return LogOut204Response{}, nil
}

// GetMe answers the user of the session.
func (s Server) GetMe(ctx context.Context, _ GetMeRequestObject) (GetMeResponseObject, error) {
	user, ok := ctx.Value(userContext{}).(store.User)
	if !ok {
		return nil, problem{http.StatusUnauthorized, errSignedOut.Error()}
	}
	return GetMe200JSONResponse(userOf(user)), nil
}
