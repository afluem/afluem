package delivery

import (
	"fmt"
	"time"
)

// Backoff returns the wait before the next try of a message tried
// attempts times: base doubled per earlier attempt, capped at max, of
// which a random half is taken off (equal jitter); jitter is uniform in
// [0, 1).
func Backoff(attempts int, base, max time.Duration, jitter float64) time.Duration {
	wait := max
	if attempts < 1 {
		attempts = 1
	}
	if attempts <= 32 {
		if w := base << (attempts - 1); w > 0 && w < wait {
			wait = w
		}
	}
	half := wait / 2
	return half + time.Duration(jitter*float64(wait-half))
}

// SendError is the error a Transport returns when the provider answered
// and did not accept a message, or when the transport could not reach
// the provider.
type SendError struct {
	// Reply is the reply that refused the message, or the zero Reply.
	Reply Reply
	// Temporary reports that the same message may succeed later: a 4xx
	// reply, a timeout, a refused connection or a throttled request. A
	// permanent error, such as a 5xx reply, is not retried.
	Temporary bool
	// Classification is the bounce library's reading of Reply, when the
	// transport classified it.
	Classification Classification
	// Session reports that the failure came before the message: while
	// connecting, at the greeting, EHLO, STARTTLS or AUTH. It says nothing
	// about the message, so another server may take it.
	Session bool
	// Err is the underlying error.
	Err error
}

func (e *SendError) Error() string {
	kind := "permanent"
	if e.Temporary {
		kind = "temporary"
	}
	if e.Reply.Code != 0 {
		return fmt.Sprintf("send: %s failure: %d %s", kind, e.Reply.Code, e.Reply.Text)
	}
	return fmt.Sprintf("send: %s failure: %v", kind, e.Err)
}

func (e *SendError) Unwrap() error { return e.Err }
