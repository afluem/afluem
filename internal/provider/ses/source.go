package ses

import (
	"context"
	"log/slog"
	"time"

	"github.com/afluem/afluem/internal/delivery"
)

// QueueMessage is one message received from a queue.
type QueueMessage struct {
	// ID is the queue's message ID, used in logs.
	ID string
	// Body is the message body.
	Body string
	// ReceiptHandle identifies this receipt of the message to Delete.
	ReceiptHandle string
}

// Queue is the SQS queue a connection's events arrive on.
type Queue interface {
	// Receive waits up to 20 seconds for up to 10 messages; it may return
	// none.
	Receive(ctx context.Context) ([]QueueMessage, error)
	// Delete removes a received message from the queue.
	Delete(ctx context.Context, receiptHandle string) error
}

const (
	handleTimeout  = 10 * time.Second
	minReceiveWait = time.Second
	maxReceiveWait = time.Minute
)

// Source reads one connection's queue and implements
// delivery.EventSource.
type Source struct {
	queue        Queue
	connectionID string
	log          *slog.Logger
	onParseError func()
}

var _ delivery.EventSource = (*Source)(nil)

// NewSource returns a Source over queue for the connection. onParseError,
// which may be nil, is called once per message Parse refuses.
func NewSource(queue Queue, connectionID string, log *slog.Logger, onParseError func()) *Source {
	if onParseError == nil {
		onParseError = func() {}
	}
	return &Source{queue: queue, connectionID: connectionID, log: log.With("provider", Name, "connection_id", connectionID), onParseError: onParseError}
}

// Name returns "ses".
func (s *Source) Name() string { return Name }

// Run receives messages until ctx is done and returns nil then. Each
// message is parsed and its events emitted in order; the message is
// deleted only when every emit returned nil. A message Parse refuses is
// logged with its SQS message ID and left on the queue, so the queue's
// redrive policy moves it to a dead-letter queue. A message whose emit
// fails is left on the queue and received again after its visibility
// timeout. A received batch is finished after ctx is done, each message
// within 10 seconds, so shutdown does not cut a stored event off from its
// delete. Receive errors are logged and retried with a backoff of up to a
// minute.
func (s *Source) Run(ctx context.Context, emit func(context.Context, delivery.Event) error) error {
	wait := minReceiveWait
	for ctx.Err() == nil {
		msgs, err := s.queue.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			s.log.WarnContext(ctx, "receive from the event queue failed", "error", err, "retry_in", wait)
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return nil
			case <-t.C:
			}
			wait = min(2*wait, maxReceiveWait)
			continue
		}
		wait = minReceiveWait
		hctx := context.WithoutCancel(ctx)
		for _, m := range msgs {
			s.handle(hctx, m, emit)
		}
	}
	return nil
}

func (s *Source) handle(ctx context.Context, m QueueMessage, emit func(context.Context, delivery.Event) error) {
	ctx, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()
	events, err := Parse([]byte(m.Body), s.connectionID)
	if err != nil {
		s.onParseError()
		s.log.WarnContext(ctx, "event not parsed; left on the queue for its redrive policy", "sqs_message_id", m.ID, "error", err)
		return
	}
	for _, e := range events {
		if err := emit(ctx, e); err != nil {
			s.log.ErrorContext(ctx, "event not stored; left on the queue", "sqs_message_id", m.ID, "error", err)
			return
		}
	}
	if err := s.queue.Delete(ctx, m.ReceiptHandle); err != nil {
		s.log.WarnContext(ctx, "delete from the event queue failed; the stored events will arrive again as duplicates", "sqs_message_id", m.ID, "error", err)
	}
}
