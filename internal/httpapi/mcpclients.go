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

// ListMcpClients is the alpha contract of the MCP clients authorized over
// OAuth; it checks the page parameters and answers 501.
func (Server) ListMcpClients(_ context.Context, req ListMcpClientsRequestObject) (ListMcpClientsResponseObject, error) {
	if _, _, err := page(req.Params.Limit, req.Params.Cursor); err != nil {
		return nil, err
	}
	return nil, notImplemented()
}

// DisconnectMcpClient is the alpha contract of revoking a client's tokens;
// it answers 501.
func (Server) DisconnectMcpClient(context.Context, DisconnectMcpClientRequestObject) (DisconnectMcpClientResponseObject, error) {
	return nil, notImplemented()
}
