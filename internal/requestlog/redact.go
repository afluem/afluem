package requestlog

import (
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// Redacted replaces a secret in the log.
const Redacted = "[redacted]"

var secretHeaders = map[string]bool{
	"Authorization": true, "Proxy-Authorization": true, "Cookie": true, "Set-Cookie": true,
	"X-Postmark-Server-Token": true, "X-Postmark-Account-Token": true,
}

// requestSecrets are the JSON fields and query parameters whose string
// values never reach the log from a request; responseSecrets the fields
// from a response.
var (
	requestSecrets  = regexp.MustCompile(`("(?i:password|new_password|current_password|code|token|access_token|refresh_token|secret|client_secret|key|api_key|code_verifier)"\s*:\s*)"(?:[^"\\]|\\.)*("|$)`)
	responseSecrets = regexp.MustCompile(`("(?i:token|access_token|refresh_token|secret|client_secret|key|api_key)"\s*:\s*)"(?:[^"\\]|\\.)*("|$)`)
	queryParams     = map[string]bool{"code": true, "state": true, "token": true, "key": true, "password": true}
	smtpAuth        = regexp.MustCompile(`(?im)^(AUTH\s+\S+)\s.*$`)
)

// Headers flattens h, redacting the headers that carry secrets.
func Headers(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for name, values := range h {
		if secretHeaders[http.CanonicalHeaderKey(name)] {
			out[name] = Redacted
			continue
		}
		out[name] = strings.Join(values, ", ")
	}
	return out
}

// RequestBody redacts the secret fields of a request body, whole or cut.
func RequestBody(b string) string {
	return requestSecrets.ReplaceAllString(clean(b), `$1"`+Redacted+`"`)
}

// ResponseBody redacts the secret fields of a response body.
func ResponseBody(b string) string {
	return responseSecrets.ReplaceAllString(clean(b), `$1"`+Redacted+`"`)
}

// SMTPSession redacts the credentials of an SMTP AUTH line.
func SMTPSession(b string) string {
	return smtpAuth.ReplaceAllString(clean(b), "$1 "+Redacted)
}

// Query redacts the values of the parameters that carry secrets.
func Query(raw string) string {
	if raw == "" {
		return ""
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return Redacted
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(values))
	for _, k := range keys {
		for _, v := range values[k] {
			if queryParams[strings.ToLower(k)] {
				parts = append(parts, url.QueryEscape(k)+"="+Redacted)
				continue
			}
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

// clean makes b valid text for PostgreSQL: valid UTF-8 without NUL.
func clean(b string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(b, "�"), "\x00", "�")
}
