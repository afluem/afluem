// Package httpapi implements the public API described in api/openapi.yaml.
// api.gen.go is generated from that file by oapi-codegen; run `just gen`
// after changing it.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/afluem/afluem/internal/version"
)

// Server implements the generated StrictServerInterface.
type Server struct{}

var _ StrictServerInterface = Server{}

// GetHealth reports that the API is serving.
func (Server) GetHealth(context.Context, GetHealthRequestObject) (GetHealthResponseObject, error) {
	return GetHealth200JSONResponse{Status: HealthStatusOk, Version: version.String()}, nil
}

// errNotImplemented answers 501 for operations whose contract is published
// at x-stability-level alpha before the server implements them.
var errNotImplemented = errors.New("this operation is not implemented yet")

// GetInstance is not implemented yet.
func (Server) GetInstance(context.Context, GetInstanceRequestObject) (GetInstanceResponseObject, error) {
	return nil, errNotImplemented
}

// GetDeliveryStats is not implemented yet.
func (Server) GetDeliveryStats(_ context.Context, req GetDeliveryStatsRequestObject) (GetDeliveryStatsResponseObject, error) {
	if err := checkStatsParams(req.Params.Window, nil); err != nil {
		return nil, err
	}
	return nil, errNotImplemented
}

// ListSourceStats is not implemented yet.
func (Server) ListSourceStats(_ context.Context, req ListSourceStatsRequestObject) (ListSourceStatsResponseObject, error) {
	if err := checkStatsParams(req.Params.Window, req.Params.Limit); err != nil {
		return nil, err
	}
	return nil, errNotImplemented
}

// ListReplyStats is not implemented yet.
func (Server) ListReplyStats(_ context.Context, req ListReplyStatsRequestObject) (ListReplyStatsResponseObject, error) {
	if err := checkStatsParams(req.Params.Window, req.Params.Limit); err != nil {
		return nil, err
	}
	return nil, errNotImplemented
}

// badRequest is a parameter the generated code accepts but the contract
// does not: an enum value or a number out of range.
type badRequest string

func (e badRequest) Error() string { return string(e) }

func checkStatsParams(window *Window, limit *Limit) error {
	if window != nil && !window.Valid() {
		return badRequest("window must be one of 1h, 24h, 7d")
	}
	if limit != nil && (*limit < 1 || *limit > 100) {
		return badRequest("limit must be between 1 and 100")
	}
	return nil
}

// ListMessages is not implemented yet.
func (Server) ListMessages(_ context.Context, req ListMessagesRequestObject) (ListMessagesResponseObject, error) {
	p := req.Params
	if err := checkStatsParams(p.Window, nil); err != nil {
		return nil, err
	}
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return nil, badRequest("limit must be between 1 and 100")
	}
	if p.Q != nil && len([]rune(*p.Q)) > 200 {
		return nil, badRequest("q must be at most 200 characters")
	}
	if p.Sort != nil && !p.Sort.Valid() {
		return nil, badRequest("sort must be created_at or -created_at")
	}
	if p.Status != nil {
		for _, s := range *p.Status {
			if !s.Valid() {
				return nil, badRequest("status must be delivered, deferred or returned")
			}
		}
	}
	return nil, errNotImplemented
}

// ListFindings is not implemented yet.
func (Server) ListFindings(context.Context, ListFindingsRequestObject) (ListFindingsResponseObject, error) {
	return nil, errNotImplemented
}

// New returns the API handler, with RFC 9457 problem details for
// malformed requests, handler errors and paths the API does not define.
func New() http.Handler {
	api := HandlerWithOptions(NewStrictHandlerWithOptions(Server{}, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			if msg, ok := errors.AsType[badRequest](err); ok {
				WriteProblem(w, r, http.StatusBadRequest, msg.Error())
				return
			}
			if errors.Is(err, errNotImplemented) {
				WriteProblem(w, r, http.StatusNotImplemented, err.Error())
				return
			}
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
