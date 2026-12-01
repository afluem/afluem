package delivery

import "fmt"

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
