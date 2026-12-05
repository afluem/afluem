package httpapi

import (
	"context"
	"net/http"
)

// notImplemented answers 501 for an operation whose contract is published
// at x-stability-level alpha before the server implements it.
func notImplemented() error {
	return problem{http.StatusNotImplemented, "this operation is not implemented yet"}
}

// ListRequestLogs is the alpha contract of the request log; it checks the
// parameters and answers 501.
func (Server) ListRequestLogs(_ context.Context, req ListRequestLogsRequestObject) (ListRequestLogsResponseObject, error) {
	p := req.Params
	if _, _, err := page(p.Limit, p.Cursor); err != nil {
		return nil, err
	}
	if err := checkEnums(p.Source, "source must be any of api_key, console, mcp, smtp"); err != nil {
		return nil, err
	}
	if err := checkEnums(p.Status, "status must be any of 2xx, 4xx, 5xx"); err != nil {
		return nil, err
	}
	if err := check(p.Q == nil || len(*p.Q) <= 200, "q must be at most 200 characters"); err != nil {
		return nil, err
	}
	if err := checkEnum(p.Window, "window must be 1h, 24h or 7d"); err != nil {
		return nil, err
	}
	if err := checkRange(p.Window, p.Start, p.End); err != nil {
		return nil, err
	}
	return nil, notImplemented()
}

// GetRequestLog is the alpha contract of one logged request; it answers
// 501.
func (Server) GetRequestLog(context.Context, GetRequestLogRequestObject) (GetRequestLogResponseObject, error) {
	return nil, notImplemented()
}
