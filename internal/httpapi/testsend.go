package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/store"
)

// testSendLimit bounds the delivery of a test send below the server's
// 60-second write timeout; what is not done by then stays in the queue.
const testSendLimit = 45 * time.Second

// SendTest queues a short message from the given address through the
// given pool, delivers it at once and answers with the last session.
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
	if s.instance.Enqueuer == nil || s.instance.Deliverer == nil {
		return nil, problem{http.StatusServiceUnavailable, "a test send needs AFLUEM_SECRET_KEY to sign with the domain's DKIM key"}
	}
	q := store.New(s.pool)
	pool, err := q.GetIPPoolByName(ctx, b.IpPool)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no IP pool named " + b.IpPool)
	}
	if err != nil {
		return nil, fmt.Errorf("test send: pool: %w", err)
	}
	ready, err := q.ListSendingIPs(ctx, pool.ID)
	if err != nil {
		return nil, fmt.Errorf("test send: addresses: %w", err)
	}
	if len(ready) == 0 {
		return nil, conflict("the pool " + pool.Name + " has no address ready to send: an address sends once its reverse DNS is confirmed and it is not paused")
	}

	queued, err := s.instance.Enqueuer.Enqueue(ctx, mta.Message{Raw: testMessage(from, to, pool.Name, s.instance.Enqueuer.Now()), To: []string{to.Address}, PoolID: pool.ID, Origin: mta.Origin{Type: string(SourceTypeTest), ID: "test"}})
	if errors.Is(err, mta.ErrUnknownDomain) {
		return nil, unprocessable(err.Error())
	}
	if err != nil {
		return nil, fmt.Errorf("test send: %w", err)
	}
	id := queued[0].ID
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), testSendLimit)
	defer cancel()
	if _, err := s.instance.Deliverer.DeliverNow(dctx, id); err != nil {
		return nil, fmt.Errorf("test send: deliver: %w", err)
	}
	m, err := q.GetLocalMessage(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("test send: message: %w", err)
	}
	sessions, err := sessionsOf(ctx, q, m.ID)
	if err != nil {
		return nil, err
	}
	if len(sessions) == 0 {
		return nil, problem{http.StatusBadGateway, "no receiving server was reached; the message " + m.ID.String() + " waits in the queue"}
	}
	return SendTest200JSONResponse{Id: id, MessageId: m.ID.String(), Status: statusOf(m.State), Session: sessions[len(sessions)-1]}, nil
}

// testMessage is the text of a test send.
func testMessage(from, to *mail.Address, pool string, now time.Time) []byte {
	_, domain, _ := strings.Cut(from.Address, "@")
	lines := []string{
		"From: " + from.String(),
		"To: " + to.String(),
		"Subject: Afluem test message",
		"Date: " + now.UTC().Format(time.RFC1123Z),
		"Message-ID: <" + uuid.NewString() + "@" + domain + ">",
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: 7bit",
		"",
		"This is a test message from Afluem, sent through the IP pool " + pool + ".",
		"",
	}
	return []byte(strings.Join(lines, "\r\n"))
}
