package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"

	"github.com/afluem/afluem/internal/queue"
)

// SendTest queues a short message from the given address through the
// given pool, due before every other row of the pool, and answers 202
// with its message id; the console reads the message for its sessions.
// The edge never connects to an MX itself.
func (s Server) SendTest(ctx context.Context, req SendTestRequestObject) (SendTestResponseObject, error) {
	b := req.Body
	if err := check(b != nil && b.To != "" && b.From != "" && b.IpPool != "", "to, from and ip_pool are required"); err != nil {
		return nil, err
	}
	to, err := mail.ParseAddress(string(b.To))
	if err != nil || !strings.Contains(to.Address, "@") {
		return nil, badRequest("to must be an email address")
	}
	from, err := mail.ParseAddress(string(b.From))
	if err != nil || !strings.Contains(from.Address, "@") {
		return nil, badRequest("from must be an email address")
	}
	if s.instance.Enqueuer == nil {
		return nil, problem{http.StatusServiceUnavailable, codeSecretKeyMissing, "a test send needs AFLUEM_SECRET_KEY to sign with the domain's DKIM key"}
	}
	queued, err := s.instance.Enqueuer.SendTest(ctx, b.IpPool, from, to)
	var refused *queue.RefusedError
	switch {
	case errors.Is(err, queue.ErrNoPool):
		return nil, problem{http.StatusUnprocessableEntity, codePoolNotFound, "no IP pool named " + b.IpPool}
	case errors.As(err, &refused) && refused.NoNode:
		return nil, problem{http.StatusConflict, codeNoLiveNode, refused.Reason}
	case errors.As(err, &refused):
		return nil, problem{http.StatusConflict, codeNoReadyAddress, refused.Reason}
	case errors.Is(err, queue.ErrUnknownDomain):
		return nil, unprocessable(err.Error())
	case err != nil:
		return nil, fmt.Errorf("test send: %w", err)
	}
	return SendTest202JSONResponse{MessageId: queued.MessageID}, nil
}
