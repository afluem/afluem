// Package oauth signs people in with GitHub and Google through the OAuth
// 2.0 authorization code flow, and reads the verified email of each. It
// also keeps the instance's own authorization server for MCP clients
// (server.go): registered clients, codes, grants and their tokens.
package oauth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Providers by name, in the order the console shows them.
const (
	GitHub = "github"
	Google = "google"
)

// ErrNoVerifiedEmail means the provider has no verified email for the person.
var ErrNoVerifiedEmail = errors.New("oauth: the account has no verified email")

// Identity is who the provider says signed in.
type Identity struct {
	// Subject is the provider's stable id of the account.
	Subject string
	// Email is verified by the provider.
	Email string
	Name  string
}

// Provider is one OAuth app of the instance.
type Provider struct {
	Name         string
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	// APIURL is where identity is read: GitHub's REST API, or Google's
	// OpenID Connect userinfo endpoint.
	APIURL string
	Scopes []string
	Client *http.Client
}

// NewGitHub is a GitHub OAuth app.
func NewGitHub(id, secret string) Provider {
	return Provider{ //nolint:gosec // G101: public endpoint URLs; the secret comes from the configuration
		Name: GitHub, ClientID: id, ClientSecret: secret,
		AuthURL:  "https://github.com/login/oauth/authorize",
		TokenURL: "https://github.com/login/oauth/access_token",
		APIURL:   "https://api.github.com",
		Scopes:   []string{"read:user", "user:email"},
	}
}

// NewGoogle is a Google OAuth client.
func NewGoogle(id, secret string) Provider {
	return Provider{ //nolint:gosec // G101: public endpoint URLs; the secret comes from the configuration
		Name: Google, ClientID: id, ClientSecret: secret,
		AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL: "https://oauth2.googleapis.com/token",
		APIURL:   "https://openidconnect.googleapis.com/v1/userinfo",
		Scopes:   []string{"openid", "email", "profile"},
	}
}

// Random returns 32 random bytes in base64url, for a state or a PKCE verifier.
func Random() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// AuthCodeURL is where the browser goes to sign in, with the state and the
// PKCE S256 challenge of verifier.
func (p Provider) AuthCodeURL(state, verifier, redirect string) string {
	sum := sha256.Sum256([]byte(verifier))
	v := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.ClientID},
		"redirect_uri":          {redirect},
		"scope":                 {strings.Join(p.Scopes, " ")},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	if p.Name == Google {
		v.Set("prompt", "select_account")
	}
	return p.AuthURL + "?" + v.Encode()
}

func (p Provider) client() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (p Provider) getJSON(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := p.client().Do(req) //nolint:gosec // G704: the URLs are the provider endpoints, fixed in code
	if err != nil {
		return fmt.Errorf("oauth: %s: %w", p.Name, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("oauth: %s: %w", p.Name, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("oauth: %s %s answered %d", p.Name, req.URL.Path, resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("oauth: %s %s: %w", p.Name, req.URL.Path, err)
	}
	return nil
}

// Exchange trades the code of the callback for an access token.
func (p Provider) Exchange(ctx context.Context, code, verifier, redirect string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"client_id":     {p.ClientID},
		"client_secret": {p.ClientSecret},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := p.getJSON(req, &tok); err != nil {
		return "", err
	}
	if tok.AccessToken == "" {
		return "", fmt.Errorf("oauth: %s gave no access token: %s", p.Name, tok.Error)
	}
	return tok.AccessToken, nil
}

func (p Provider) get(ctx context.Context, url, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return p.getJSON(req, out)
}

// Identity reads who the access token belongs to.
func (p Provider) Identity(ctx context.Context, token string) (Identity, error) {
	if p.Name == Google {
		var u struct {
			Sub           string `json:"sub"`
			Email         string `json:"email"`
			EmailVerified bool   `json:"email_verified"`
			Name          string `json:"name"`
		}
		if err := p.get(ctx, p.APIURL, token, &u); err != nil {
			return Identity{}, err
		}
		if u.Sub == "" {
			return Identity{}, errors.New("oauth: google gave no subject")
		}
		if u.Email == "" || !u.EmailVerified {
			return Identity{}, ErrNoVerifiedEmail
		}
		return Identity{Subject: u.Sub, Email: u.Email, Name: u.Name}, nil
	}
	var u struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := p.get(ctx, p.APIURL+"/user", token, &u); err != nil {
		return Identity{}, err
	}
	if u.ID == 0 {
		return Identity{}, errors.New("oauth: github gave no user id")
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := p.get(ctx, p.APIURL+"/user/emails", token, &emails); err != nil {
		return Identity{}, err
	}
	for _, e := range emails {
		if e.Primary && e.Verified {
			return Identity{Subject: fmt.Sprint(u.ID), Email: e.Email, Name: cmp.Or(u.Name, u.Login)}, nil
		}
	}
	return Identity{}, ErrNoVerifiedEmail
}
