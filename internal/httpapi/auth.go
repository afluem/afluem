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

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/store"
)

// maxEmail is the longest email address SMTP carries (RFC 5321), in bytes.
const maxEmail = 254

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
// origin, and lets an operation that is not public through only with the
// user guard signed in. SendEmail authenticates with an API key instead.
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
				return nil, problem{http.StatusForbidden, codeOriginRefused, "a request that changes something must come from the console of this instance"}
			}
			jar := &cookieJar{}
			if c, err := r.Cookie(auth.CookieName); err == nil {
				jar.token = c.Value
			}
			if c, err := r.Cookie(oauthCookie); err == nil {
				jar.oauth = c.Value
			}
			ctx = context.WithValue(ctx, cookieContext{}, jar)
			if _, ok := ctx.Value(userContext{}).(store.User); !ok && !publicOperations[operationID] {
				return nil, problem{http.StatusUnauthorized, "", errSignedOut.Error()}
			}
			if err := requireRole(ctx, operationID); err != nil {
				return nil, err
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
	user, err := auth.SessionUser(ctx, s.pool, token, time.Now())
	if errors.Is(err, auth.ErrSignedOut) {
		return store.User{}, errSignedOut
	}
	return user, err
}

func (s Server) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // G124: Secure follows AFLUEM_PUBLIC_URL, so http://localhost can sign in
		Name: auth.CookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(s.instance.PublicURL, "https://"),
	}
}

// setSession puts the cookie of a new session in the jar.
func (s Server) setSession(ctx context.Context, token string) {
	if jar, ok := ctx.Value(cookieContext{}).(*cookieJar); ok {
		jar.set = append(jar.set, s.cookie(token, int(auth.MaxAge/time.Second)))
	}
}

func userOf(u store.User) User {
	return User{Id: u.ID.String(), Email: u.Email, Name: u.Name, Role: UserRole(u.Role), CreatedAt: u.CreatedAt.Time.UTC()}
}

// signUp is sign up by code, sent through the instance's queue.
func (s Server) signUp() auth.SignUp {
	return auth.SignUp{Pool: s.pool, Enqueuer: s.instance.Enqueuer, PublicURL: s.instance.PublicURL}
}

// GetAuthState answers whether the first admin is still to be created
// and whether people of an allowed domain may sign up.
func (s Server) GetAuthState(ctx context.Context, _ GetAuthStateRequestObject) (GetAuthStateResponseObject, error) {
	setup, err := auth.SetupRequired(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	open := false
	if !setup {
		if open, err = s.signUp().Open(ctx); err != nil {
			return nil, fmt.Errorf("auth state: %w", err)
		}
	}
	providers := []AuthStateProviders{}
	for _, p := range []AuthStateProviders{AuthStateProvidersGithub, AuthStateProvidersGoogle} {
		if _, ok := s.instance.OAuth[string(p)]; ok {
			providers = append(providers, p)
		}
	}
	return GetAuthState200JSONResponse{SetupRequired: setup, SignupOpen: open, Providers: providers}, nil
}

// passwordError answers auth.ErrPassword as a bad request.
func passwordError(err error) error {
	if errors.Is(err, auth.ErrPassword) {
		return badRequest(err.Error()[len("auth: "):])
	}
	return err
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
	name := strings.TrimSpace(store.Deref(b.Name))
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	if len([]rune(name)) > 100 {
		return nil, badRequest("name must be at most 100 characters")
	}
	setup, err := auth.SetupRequired(ctx, s.pool)
	if err != nil {
		return nil, fmt.Errorf("sign up: %w", err)
	}
	now := time.Now()
	if !setup {
		expires, err := s.signUp().Request(ctx, email, name, b.Password, now)
		if err != nil {
			return nil, signUpError(email, err)
		}
		return SignUp202JSONResponse{Email: email, ExpiresAt: expires}, nil
	}
	user, token, err := auth.CreateFirstAdmin(ctx, s.pool, email, name, b.Password, now)
	if errors.Is(err, auth.ErrHasAdmin) {
		return nil, problem{http.StatusForbidden, codeSignUpClosed, "sign up is closed: this instance already has an admin"}
	}
	if err != nil {
		return nil, passwordError(err)
	}
	s.setSession(ctx, token)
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
	if len(b.Email) > maxEmail {
		return nil, badRequest("email must be at most 254 characters")
	}
	user, token, err := auth.LogIn(ctx, s.pool, strings.TrimSpace(b.Email), b.Password, time.Now())
	if errors.Is(err, auth.ErrWrongPassword) {
		return nil, problem{http.StatusUnauthorized, "", "the email or the password is wrong"}
	}
	if err != nil {
		return nil, err
	}
	s.setSession(ctx, token)
	return LogIn200JSONResponse(userOf(user)), nil
}

// LogOut ends the session of the cookie, if any, and clears the cookie.
func (s Server) LogOut(ctx context.Context, _ LogOutRequestObject) (LogOutResponseObject, error) {
	jar, _ := ctx.Value(cookieContext{}).(*cookieJar)
	if jar != nil && jar.token != "" {
		if err := auth.EndSession(ctx, s.pool, jar.token); err != nil {
			return nil, err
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
		return nil, problem{http.StatusUnauthorized, "", errSignedOut.Error()}
	}
	return GetMe200JSONResponse(userOf(user)), nil
}
