package ses

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/afluem/afluem/internal/delivery"
)

type receipt struct {
	msgs []QueueMessage
	err  error
}

type fakeQueue struct {
	mu       sync.Mutex
	receipts []receipt
	deleted  []string
	received int
}

func (q *fakeQueue) Receive(ctx context.Context) ([]QueueMessage, error) {
	q.mu.Lock()
	if len(q.receipts) > 0 {
		r := q.receipts[0]
		q.receipts = q.receipts[1:]
		q.received++
		q.mu.Unlock()
		return r.msgs, r.err
	}
	q.mu.Unlock()
	<-ctx.Done()
	return nil, ctx.Err()
}

func (q *fakeQueue) Delete(_ context.Context, handle string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.deleted = append(q.deleted, handle)
	return nil
}

func (q *fakeQueue) deletedHandles() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]string(nil), q.deleted...)
}

type recorder struct {
	mu     sync.Mutex
	events []delivery.Event
	fail   bool
}

func (r *recorder) emit(ctx context.Context, e delivery.Event) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return errors.New("database unavailable")
	}
	r.events = append(r.events, e)
	return nil
}

func runSource(t *testing.T, q *fakeQueue, rec *recorder) (parseErrors int, logs string) {
	t.Helper()
	var buf bytes.Buffer
	var mu sync.Mutex
	log := slog.New(slog.NewTextHandler(&lockedWriter{w: &buf, mu: &mu}, nil))
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		src := NewSource(q, conn, log, func() { parseErrors++ })
		done := make(chan error)
		go func() { done <- src.Run(ctx, rec.emit) }()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
	})
	mu.Lock()
	defer mu.Unlock()
	return parseErrors, buf.String()
}

type lockedWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func msg(t *testing.T, id, file string) QueueMessage {
	return QueueMessage{ID: id, Body: string(fixture(t, file)), ReceiptHandle: "rh-" + id}
}

func TestSourceDeletesAfterEmit(t *testing.T) {
	q := &fakeQueue{receipts: []receipt{{msgs: []QueueMessage{
		msg(t, "m1", "event-send.json"),
		msg(t, "m2", "event-open.json"),
		msg(t, "m3", "sns-notification-bounce.json"),
	}}}}
	rec := &recorder{}
	parseErrors, _ := runSource(t, q, rec)
	if got := q.deletedHandles(); strings.Join(got, ",") != "rh-m1,rh-m2,rh-m3" {
		t.Errorf("deleted %v", got)
	}
	if len(rec.events) != 3 || parseErrors != 0 {
		t.Errorf("emitted %d events, %d parse errors", len(rec.events), parseErrors)
	}
}

func TestSourceLeavesUnparsedMessage(t *testing.T) {
	q := &fakeQueue{receipts: []receipt{{msgs: []QueueMessage{
		{ID: "sqs-bad-1", Body: `{"hello":"world"}`, ReceiptHandle: "rh-bad"},
		msg(t, "m1", "event-delivery.json"),
	}}}}
	rec := &recorder{}
	parseErrors, logs := runSource(t, q, rec)
	if got := q.deletedHandles(); strings.Join(got, ",") != "rh-m1" {
		t.Errorf("deleted %v, want only rh-m1", got)
	}
	if parseErrors != 1 || !strings.Contains(logs, "sqs_message_id=sqs-bad-1") {
		t.Errorf("parse errors %d, logs:\n%s", parseErrors, logs)
	}
}

func TestSourceLeavesMessageWhenEmitFails(t *testing.T) {
	q := &fakeQueue{receipts: []receipt{{msgs: []QueueMessage{msg(t, "m1", "event-send.json")}}}}
	rec := &recorder{fail: true}
	_, logs := runSource(t, q, rec)
	if got := q.deletedHandles(); len(got) != 0 {
		t.Errorf("deleted %v after a failed emit", got)
	}
	if !strings.Contains(logs, "event not stored") {
		t.Errorf("logs:\n%s", logs)
	}
}

func TestSourceRetriesReceive(t *testing.T) {
	q := &fakeQueue{receipts: []receipt{
		{err: errors.New("throttled")},
		{err: errors.New("throttled")},
		{msgs: []QueueMessage{msg(t, "m1", "event-delivery.json")}},
	}}
	rec := &recorder{}
	_, logs := runSource(t, q, rec)
	if got := q.deletedHandles(); len(got) != 1 || q.received != 3 {
		t.Errorf("deleted %v after %d receives", got, q.received)
	}
	if strings.Count(logs, "receive from the event queue failed") != 2 {
		t.Errorf("logs:\n%s", logs)
	}
}

func TestSourceFinishesBatchAfterCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		q := &fakeQueue{receipts: []receipt{{msgs: []QueueMessage{msg(t, "m1", "event-send.json"), msg(t, "m2", "event-delivery.json")}}}}
		emit := func(ctx context.Context, _ delivery.Event) error {
			cancel()
			return ctx.Err()
		}
		src := NewSource(q, conn, slog.New(slog.DiscardHandler), nil)
		if err := src.Run(ctx, emit); err != nil {
			t.Fatal(err)
		}
		if got := q.deletedHandles(); len(got) != 2 {
			t.Errorf("deleted %v; a received batch must finish", got)
		}
	})
}
