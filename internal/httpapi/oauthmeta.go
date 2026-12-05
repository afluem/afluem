package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

// MCPScope is the one OAuth scope of the instance: the MCP server's tools.
const MCPScope = "mcp"

// Paths of the OAuth metadata the MCP clients discover.
const (
	ProtectedResourcePath   = "/.well-known/oauth-protected-resource"
	AuthorizationServerPath = "/.well-known/oauth-authorization-server"
)

// authServerMeta is the authorization server metadata of RFC 8414, with
// only the fields the instance sets.
type authServerMeta struct {
	Issuer                            string   `json:"issuer"`
	AuthorizationEndpoint             string   `json:"authorization_endpoint"`
	TokenEndpoint                     string   `json:"token_endpoint"`
	RegistrationEndpoint              string   `json:"registration_endpoint"`
	RevocationEndpoint                string   `json:"revocation_endpoint"`
	ScopesSupported                   []string `json:"scopes_supported"`
	ResponseTypesSupported            []string `json:"response_types_supported"`
	GrantTypesSupported               []string `json:"grant_types_supported"`
	TokenEndpointAuthMethodsSupported []string `json:"token_endpoint_auth_methods_supported"`
	CodeChallengeMethodsSupported     []string `json:"code_challenge_methods_supported"`
	ServiceDocumentation              string   `json:"service_documentation"`
	IssParameterSupported             bool     `json:"authorization_response_iss_parameter_supported"`
}

func origin(publicURL string) string { return strings.TrimSuffix(publicURL, "/") }

// resourceMetadataURL is where /mcp's 401 points a client: the protected
// resource metadata of /mcp (RFC 9728).
func resourceMetadataURL(publicURL string) string {
	return origin(publicURL) + ProtectedResourcePath + "/mcp"
}

// OAuthMetadata serves the metadata an MCP client reads before it signs in:
// the protected resource /mcp at ProtectedResourcePath, also under /mcp,
// and the instance as its authorization server at AuthorizationServerPath.
// Clients register themselves (RFC 7591) and use PKCE with S256; none has
// a secret.
func OAuthMetadata(publicURL string) http.Handler {
	o := origin(publicURL)
	resource := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               o + "/mcp",
		AuthorizationServers:   []string{o},
		ScopesSupported:        []string{MCPScope},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "Afluem",
		ResourceDocumentation:  o + "/docs/console/settings/mcp/",
	})
	server, _ := json.Marshal(authServerMeta{
		Issuer:                            o,
		AuthorizationEndpoint:             o + "/oauth/authorize",
		TokenEndpoint:                     o + "/oauth/token",
		RegistrationEndpoint:              o + "/oauth/register",
		RevocationEndpoint:                o + "/oauth/revoke",
		ScopesSupported:                   []string{MCPScope},
		ResponseTypesSupported:            []string{"code"},
		GrantTypesSupported:               []string{"authorization_code", "refresh_token"},
		TokenEndpointAuthMethodsSupported: []string{"none"},
		CodeChallengeMethodsSupported:     []string{"S256"},
		ServiceDocumentation:              o + "/docs/console/settings/mcp/",
		IssParameterSupported:             true,
	})
	mux := http.NewServeMux()
	mux.Handle(ProtectedResourcePath, resource)
	mux.Handle(ProtectedResourcePath+"/mcp", resource)
	mux.HandleFunc(AuthorizationServerPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		switch r.Method {
		case http.MethodOptions:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(server)
		default:
			w.Header().Set("Allow", "GET, OPTIONS")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	return mux
}
