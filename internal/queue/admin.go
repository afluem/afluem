package queue

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/nodes"
	"github.com/afluem/afluem/internal/store"
)

// ErrPaused means the provider's delivery is paused.
var ErrPaused = errors.New("queue: the provider is paused")

// Retry makes the deferred rows to mailbox due now, on the database's
// clock, and returns how many; ErrPaused while the mailbox is paused.
func Retry(ctx context.Context, pool *pgxpool.Pool, mailbox string) (int64, error) {
	q := store.New(pool)
	if _, err := q.GetMailboxPause(ctx, mailbox); err == nil {
		return 0, ErrPaused
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("queue: retry: %w", err)
	}
	n, err := q.RetryMailbox(ctx, mailbox)
	if err != nil {
		return 0, fmt.Errorf("queue: retry: %w", err)
	}
	return n, nil
}

// Pause holds the delivery to mailbox on every node and returns since
// when; pausing a paused one keeps when it was paused.
func Pause(ctx context.Context, pool *pgxpool.Pool, mailbox string, now time.Time) (time.Time, error) {
	p, err := store.New(pool).PauseMailbox(ctx, store.PauseMailboxParams{Mailbox: mailbox, At: store.Time(now.UTC())})
	if err != nil {
		return time.Time{}, fmt.Errorf("queue: pause: %w", err)
	}
	return p.PausedAt.Time.UTC(), nil
}

// Resume delivers to mailbox again.
func Resume(ctx context.Context, pool *pgxpool.Pool, mailbox string) error {
	if err := store.New(pool).ResumeMailbox(ctx, mailbox); err != nil {
		return fmt.Errorf("queue: resume: %w", err)
	}
	return nil
}

// ErrNoPool means no IP pool has the name a test send names.
var ErrNoPool = errors.New("queue: no IP pool with this name")

// RefusedError is a test send the instance cannot deliver now: the pool
// has no address ready, or NoNode, no live delivery node owns one.
type RefusedError struct {
	Reason string
	NoNode bool
}

func (e *RefusedError) Error() string { return e.Reason }

// SendTest queues a short message from from to to through the IP pool
// named pool, due before every other row of the pool. It refuses a pool
// with no address ready to send, or with no live delivery node that owns
// one, as nothing would deliver it.
func (e *Enqueuer) SendTest(ctx context.Context, pool string, from, to *mail.Address) (Queued, error) {
	q := store.New(e.Pool)
	p, err := q.GetIPPoolByName(ctx, pool)
	if errors.Is(err, pgx.ErrNoRows) {
		return Queued{}, ErrNoPool
	}
	if err != nil {
		return Queued{}, fmt.Errorf("queue: test send: pool: %w", err)
	}
	ready, err := q.ListSendingIPs(ctx, p.ID)
	if err != nil {
		return Queued{}, fmt.Errorf("queue: test send: addresses: %w", err)
	}
	if len(ready) == 0 {
		return Queued{}, &RefusedError{Reason: "the pool " + p.Name + " has no address ready to send: an address sends once its reverse DNS is confirmed and it is not paused"}
	}
	live, err := q.PoolHasLiveSender(ctx, store.PoolHasLiveSenderParams{PoolID: p.ID, StaleSeconds: nodes.Stale.Seconds()})
	if err != nil {
		return Queued{}, fmt.Errorf("queue: test send: delivery nodes: %w", err)
	}
	if !live {
		return Queued{}, &RefusedError{Reason: "no delivery node that owns an address of the pool " + p.Name + " is running: start afluem with AFLUEM_MODES including delivery on the host of those addresses", NoNode: true}
	}
	queued, err := e.Enqueue(ctx, Message{
		Raw: testMessage(from, to, p.Name, e.Now()), To: []string{to.Address}, PoolID: p.ID,
		Origin: Origin{Type: TestOrigin, ID: "test"}, First: true,
	})
	if err != nil {
		return Queued{}, err
	}
	return queued[0], nil
}

// TestOrigin is the origin of a test send.
const TestOrigin = "test"

// AccountOrigin is the origin of mail the instance sends about itself:
// sign-up codes and TLS reports.
const AccountOrigin = "account"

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
