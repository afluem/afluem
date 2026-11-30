// Package httpapi implements the public API described in api/openapi.yaml.
// api.gen.go is generated from that file by oapi-codegen; run `just gen`
// after changing it.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/afluem/afluem/internal/version"
)

// Server implements the generated StrictServerInterface.
type Server struct{}

var _ StrictServerInterface = Server{}

// GetHealth reports that the API is serving.
func (Server) GetHealth(context.Context, GetHealthRequestObject) (GetHealthResponseObject, error) {
	return GetHealth200JSONResponse{Status: Ok, Version: version.String()}, nil
}

// New returns the API handler, with RFC 9457 problem details for
// malformed requests, handler errors and paths the API does not define.
func New() http.Handler {
	api := HandlerWithOptions(NewStrictHandlerWithOptions(Server{}, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, _ error) {
			WriteProblem(w, r, http.StatusInternalServerError, "")
		},
	}), StdHTTPServerOptions{
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, err.Error())
		},
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pw := &probe{ResponseWriter: w}
		api.ServeHTTP(pw, r)
		if pw.routeErr != 0 {
			WriteProblem(w, r, pw.routeErr, "")
		}
	})
}

// probe turns the router's plain-text 404 and 405 into problem details;
// responses from the API handlers pass through unchanged.
type probe struct {
	http.ResponseWriter
	routeErr int
	written  bool
}

func (p *probe) WriteHeader(code int) {
	if !p.written && (code == http.StatusNotFound || code == http.StatusMethodNotAllowed) &&
		p.Header().Get("Content-Type") == "text/plain; charset=utf-8" {
		p.routeErr = code
		return
	}
	p.written = true
	p.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach Flush and deadlines.
func (p *probe) Unwrap() http.ResponseWriter { return p.ResponseWriter }

func (p *probe) Write(b []byte) (int, error) {
	if p.routeErr != 0 {
		return len(b), nil
	}
	p.written = true
	return p.ResponseWriter.Write(b)
}

// WriteProblem writes an RFC 9457 problem details response.
func WriteProblem(w http.ResponseWriter, r *http.Request, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Problem{
		Type:     "about:blank",
		Title:    http.StatusText(status),
		Status:   status,
		Detail:   ptr(detail),
		Instance: ptr(r.URL.Path),
	})
}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
