package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/afluem/afluem/internal/oauth"
)

const (
	maxRedirectURIs   = 10
	maxRedirectURILen = 2000
	maxClientNameLen  = 100
)

var uriScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// unsafeSchemes run or read something in the browser instead of handing
// the code to an app.
var unsafeSchemes = []string{"javascript", "data", "file", "vbscript", "about", "blob", "ftp", "ws", "wss"}

// clientMetadata is the part of RFC 7591 section 2 the instance reads;
// the rest is ignored.
type clientMetadata struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	Scope                   string   `json:"scope"`
}

// clientInformation is the registration response of RFC 7591 section 3.2.1.
type clientInformation struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	Scope                   string   `json:"scope"`
}

// checkRedirectURI accepts https, http to a loopback address (RFC 8252
// section 7.3) and an app's own scheme (section 7.1), without a fragment.
func checkRedirectURI(raw string) error {
	bad := func(why string) error { return oauthError{"invalid_redirect_uri", raw + ": " + why} }
	if len(raw) > maxRedirectURILen {
		return oauthError{"invalid_redirect_uri", "a redirect URI is longer than 2000 characters"}
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() {
		return bad("not an absolute URI")
	}
	switch {
	case u.Fragment != "" || strings.Contains(raw, "#"):
		return bad("a redirect URI has no fragment")
	case u.User != nil:
		return bad("a redirect URI has no user information")
	case u.Scheme == "https":
		if u.Hostname() == "" {
			return bad("https needs a host")
		}
	case u.Scheme == "http":
		if !oauth.Loopback(u.Hostname()) {
			return bad("http is only for a loopback address; use https")
		}
	case !uriScheme.MatchString(u.Scheme) || slices.Contains(unsafeSchemes, u.Scheme):
		return bad("the scheme " + u.Scheme + " cannot receive a code")
	}
	return nil
}

// checkClientMetadata answers the client to store, or the RFC 7591 error.
func checkClientMetadata(m clientMetadata) (clientMetadata, error) {
	invalid := func(why string) error { return oauthError{"invalid_client_metadata", why} }
	if len(m.RedirectURIs) == 0 || len(m.RedirectURIs) > maxRedirectURIs {
		return m, oauthError{"invalid_redirect_uri", "redirect_uris needs 1 to 10 URIs"}
	}
	for _, r := range m.RedirectURIs {
		if err := checkRedirectURI(r); err != nil {
			return m, err
		}
	}
	if m.TokenEndpointAuthMethod != "" && m.TokenEndpointAuthMethod != "none" {
		return m, invalid("token_endpoint_auth_method must be none: the instance registers public clients only")
	}
	for _, g := range m.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			return m, invalid("grant_types may hold authorization_code and refresh_token only")
		}
	}
	for _, r := range m.ResponseTypes {
		if r != "code" {
			return m, invalid("response_types may hold code only")
		}
	}
	if m.Scope != "" && m.Scope != MCPScope {
		return m, invalid("the only scope is mcp")
	}
	m.ClientName = strings.TrimSpace(m.ClientName)
	if !utf8.ValidString(m.ClientName) || utf8.RuneCountInString(m.ClientName) > maxClientNameLen ||
		strings.ContainsFunc(m.ClientName, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return m, invalid("client_name must be at most 100 printable characters")
	}
	if m.ClientName == "" {
		m.ClientName = "Unnamed client"
	}
	return m, nil
}

// register adds a public client (RFC 7591) that anyone may register; a
// person still has to allow it on the consent page before it gets a token.
func (s Server) register(w http.ResponseWriter, r *http.Request, log *slog.Logger) {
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
	var m clientMetadata
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&m); err != nil {
		writeOAuthError(w, oauthError{"invalid_client_metadata", "send the client metadata as a JSON object"})
		return
	}
	m, err := checkClientMetadata(m)
	var e oauthError
	if errors.As(err, &e) {
		writeOAuthError(w, e)
		return
	}
	now := time.Now()
	id, err := oauth.Register(r.Context(), s.pool, m.ClientName, m.RedirectURIs, now)
	if errors.Is(err, oauth.ErrTooManyClients) {
		w.Header().Set("Retry-After", "3600")
		writeOAuth(w, http.StatusTooManyRequests, map[string]string{"error": "temporarily_unavailable", "error_description": err.Error()[len("oauth: "):]})
		return
	}
	if err != nil {
		log.ErrorContext(r.Context(), "oauth register", "error", err)
		writeOAuth(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeOAuth(w, http.StatusCreated, clientInformation{
		ClientID: id, ClientIDIssuedAt: now.Unix(), ClientName: m.ClientName, RedirectURIs: m.RedirectURIs,
		GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"},
		TokenEndpointAuthMethod: "none", Scope: MCPScope,
	})
}
