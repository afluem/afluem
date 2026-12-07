package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/afluem/suppression"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
)

// IdempotencyWindow is how long a send's Idempotency-Key answers the
// same; retention deletes the keys after it.
const IdempotencyWindow = 24 * time.Hour

var (
	// ErrKeyReused means the Idempotency-Key came with another request
	// within IdempotencyWindow.
	ErrKeyReused = errors.New("queue: this Idempotency-Key was used with a different request in the last 24 hours")
	// ErrKeyBusy means another send with the Idempotency-Key is still
	// running or just finished.
	ErrKeyBusy = errors.New("queue: another request with this Idempotency-Key is still running or just finished")
	// ErrAllSuppressed means a suppression record stops every recipient.
	ErrAllSuppressed = errors.New("queue: every recipient is suppressed")
)

// SuppressionError is a recipient's suppression record refusing it.
type SuppressionError struct{ Err error }

func (e *SuppressionError) Error() string { return e.Err.Error() }
func (e *SuppressionError) Unwrap() error { return e.Err }

// Submission is a message an API key sends.
type Submission struct {
	Key store.ApiKey
	// Raw is the RFC 5322 text and To its recipients.
	Raw []byte
	To  []string
	// Pool names the IP pool; empty is the default pool.
	Pool string
	// Topic and Transactional decide which suppression records apply.
	Topic         string
	Transactional bool
	// Idempotency is the Idempotency-Key, empty for none, and Hash the
	// SHA-256 of the request it came with.
	Idempotency string
	Hash        []byte
}

// Accepted is a recipient's queued message.
type Accepted struct {
	ID string `json:"id"`
	To string `json:"to"`
}

// Suppressed is a recipient a record stopped, with the record's reason.
type Suppressed struct {
	To     string `json:"to"`
	Reason string `json:"reason"`
}

// Submitted is what a send queued and what suppression records stopped.
// Its JSON is what an Idempotency-Key stores, in the shape of the API's
// answer.
type Submitted struct {
	Data       []Accepted   `json:"data"`
	Suppressed []Suppressed `json:"suppressed"`
	// Replayed means the answer is the stored one of an earlier send.
	Replayed bool `json:"-"`
}

// Submit queues one message per recipient that no suppression record
// stops, within the key's hourly limit. With an Idempotency-Key, a
// request sent again within IdempotencyWindow answers what the first
// one did; the key is stored in the transaction that queues the rows.
// A pool name no pool has is ips.ErrPoolNotFound.
func (e *Enqueuer) Submit(ctx context.Context, s Submission) (Submitted, error) {
	now := e.Now()
	q := store.New(e.Pool)
	if s.Idempotency != "" {
		prior, err := q.GetIdempotencyKey(ctx, store.GetIdempotencyKeyParams{ApiKeyID: s.Key.ID, Key: s.Idempotency, Since: store.Time(now.Add(-IdempotencyWindow))})
		switch {
		case err == nil:
			return replay(prior, s.Hash)
		case !errors.Is(err, pgx.ErrNoRows):
			return Submitted{}, fmt.Errorf("queue: idempotency: %w", err)
		}
	}
	var pool pgtype.UUID
	if s.Pool != "" {
		id, err := ips.PoolID(ctx, e.Pool, s.Pool)
		if err != nil {
			return Submitted{}, err
		}
		pool = id
	}
	out := Submitted{Data: []Accepted{}, Suppressed: []Suppressed{}}
	list := suppressions.New(e.Pool)
	var send []string
	for _, rcpt := range s.To {
		d, err := list.Check(ctx, suppression.Request{Tenant: suppressions.Tenant, Recipient: rcpt, Topic: s.Topic, Transactional: s.Transactional})
		if err != nil {
			return Submitted{}, &SuppressionError{err}
		}
		if d.Status == suppression.StatusSuppressed && len(d.Matches) > 0 {
			out.Suppressed = append(out.Suppressed, Suppressed{To: rcpt, Reason: string(d.Matches[0].Reason)})
			continue
		}
		send = append(send, rcpt)
	}
	if len(send) == 0 {
		return out, ErrAllSuppressed
	}
	_, err := e.Enqueue(ctx, Message{
		Raw: s.Raw, To: send, PoolID: pool,
		Origin: Origin{Type: TrackedOrigin, ID: s.Key.ID.String(), MessagesPerHour: int(store.Deref(s.Key.MessagesPerHour))},
		Within: func(ctx context.Context, tx pgx.Tx, queued []Queued) error {
			for _, row := range queued {
				out.Data = append(out.Data, Accepted{ID: row.MessageID, To: row.Recipient})
			}
			if s.Idempotency == "" {
				return nil
			}
			tq := store.New(tx)
			before := store.Time(now.Add(-IdempotencyWindow))
			if err := tq.DeleteExpiredIdempotencyKey(ctx, store.DeleteExpiredIdempotencyKeyParams{ApiKeyID: s.Key.ID, Key: s.Idempotency, Before: before}); err != nil {
				return err
			}
			answer, err := json.Marshal(out)
			if err != nil {
				return err
			}
			return tq.InsertIdempotencyKey(ctx, store.InsertIdempotencyKeyParams{ApiKeyID: s.Key.ID, Key: s.Idempotency, RequestHash: s.Hash, Response: answer, At: store.Time(now)})
		},
	})
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return Submitted{}, ErrKeyBusy
	}
	if err != nil {
		return Submitted{}, err
	}
	return out, nil
}

func replay(prior store.IdempotencyKey, hash []byte) (Submitted, error) {
	if !bytes.Equal(prior.RequestHash, hash) {
		return Submitted{}, ErrKeyReused
	}
	var out Submitted
	if err := json.Unmarshal(prior.Response, &out); err != nil {
		return Submitted{}, fmt.Errorf("queue: stored answer: %w", err)
	}
	out.Replayed = true
	return out, nil
}
