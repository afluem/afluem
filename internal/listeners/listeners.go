// Package listeners holds what the SMTP listeners of the instance share:
// the server (SMTP), the limits on refused clients, and the description
// of a listener that package beat records for GET /v1/settings/instance.
package listeners

import "time"

// Stale is how long after its last heartbeat a listener counts as
// stopped.
const Stale = 90 * time.Second

// Listener is what the instance reports about one listener.
type Listener struct {
	// Name is smtp, submission or submissions.
	Name string
	// TLS is starttls_optional or starttls_required.
	TLS string
	// Auth is none or required.
	Auth            string
	MaxMessageBytes int64
}
