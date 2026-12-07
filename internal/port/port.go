// Package port is the contract between a delivery node and the rest of
// the instance: what the node claims and records, how it beats, where it
// reads the MTA-STS policies of recipient domains, and where its inbound
// listener hands over the reports and bounces it takes. The delivery
// engine (package mta) and the inbound server depend only on it; the
// PostgreSQL implementations are queue.Node and handoff.Store, and a
// later one may serve the same calls over an internal API, for nodes
// without database access.
package port

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/afluem/carrier"
	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/delivery"
)

// Item is one claimed message, ready to send: the message signed for its
// recipient, and the source address the instance counted it against.
type Item struct {
	carrier.Item
	Source carrier.Source
}

// Attempt is the outcome of one attempt of a claimed item.
type Attempt struct {
	Item    carrier.Item
	Outcome carrier.Outcome
}

// Delivery is what the delivery engine of a node needs.
type Delivery interface {
	// Claim takes up to max due items of the node, with their bodies
	// signed and their source addresses chosen.
	Claim(ctx context.Context, max int) ([]Item, error)
	// Record stores the outcomes of a batch of attempts and returns the
	// error of each, by index, nil for one stored; it is idempotent, as
	// carrier.Queue.Record is.
	Record(ctx context.Context, attempts []Attempt) []error
	// Policy is the MTA-STS policy of a recipient domain in enforce or
	// testing mode, nil for none.
	Policy(ctx context.Context, domain string) (*carrier.TLSPolicy, error)
}

// Heartbeat records a delivery node while it runs.
type Heartbeat interface {
	// See records n as running and gives it its sending addresses; it
	// returns how many addresses changed owner.
	See(ctx context.Context, n Node) (int64, error)
	// Leave marks n stopped, so a process that replaces it starts at once.
	Leave(ctx context.Context, n Node) error
}

// Inbound is where the inbound listener of a node hands over what it
// takes.
type Inbound interface {
	// Sent is the message the instance sent from domain under the queue
	// id of a VERP return path; false when there is none.
	Sent(ctx context.Context, id uuid.UUID, domain string) (Sent, bool, error)
	// Bounce stores an asynchronous bounce of a sent message.
	Bounce(ctx context.Context, m Sent, reply delivery.Reply, class delivery.Classification) error
	// Complaint stores a feedback loop complaint about a sent message.
	Complaint(ctx context.Context, m Sent, feedbackType string) error
	// DMARCReports stores the DMARC aggregate reports in a message and
	// returns how many it stored of how many it read; ErrUnreadable when
	// the message holds none.
	DMARCReports(ctx context.Context, raw []byte) (stored, read int, err error)
	// TLSReports stores the TLS reports (RFC 8460) about the instance's
	// inbound in a message, as DMARCReports does.
	TLSReports(ctx context.Context, raw []byte) (stored, read int, err error)
}

// Port is everything a delivery node needs.
type Port interface {
	Delivery
	Heartbeat
	Inbound
}

// ErrRefused means the instance refuses the node, such as while another
// live process holds its id or its network interface: the node stops.
var ErrRefused = errors.New("port: the node is refused")

// DMARCAddress is where receivers send the DMARC aggregate reports about
// the instance's mail: the rua of the DMARC record it suggests.
func DMARCAddress(hostname string) string { return "dmarc@" + hostname }

// TLSReportAddress is where senders send the TLS reports (RFC 8460)
// about mail to the instance's own inbound.
func TLSReportAddress(hostname string) string { return "tlsrpt@" + hostname }

// ErrUnreadable means a message holds no report that could be read.
var ErrUnreadable = errors.New("port: no readable report")

// Sent is a message the instance sent, as the inbound listener finds it
// from a return path.
type Sent struct {
	ConnectionID      uuid.UUID
	ProviderMessageID string
	Recipient         string
	SendingDomain     string
	From              string
}

// Node is a delivery node as it announces itself.
type Node struct {
	ID string
	// Instance is the token of this process's boot: a second process with
	// the same ID is refused while this one beats.
	Instance uuid.UUID
	// Interface is the EC2 network interface its sending addresses are
	// on; empty off EC2.
	Interface string
	// Addresses are the private addresses configured on the host; off EC2
	// the node adopts the sending addresses among them that no live node
	// owns.
	Addresses []string
	// Settings are the node's effective delivery settings, which the
	// sending limits show.
	Settings Settings
}

// Settings are the delivery settings of a node (AFLUEM_SEND_*).
type Settings struct {
	// Batch is how many messages the node delivers at once.
	Batch int `json:"batch"`
	// Rate is the most messages a second the instance delivers over every
	// node, zero for no limit.
	Rate int `json:"rate"`
	// PerDomain is the most sessions from one address to one recipient
	// site no known provider hosts; zero is carrier.DefaultConnections.
	PerDomain int `json:"per_domain"`
	// PerMailbox is the most sessions from one address to one known
	// mailbox; zero takes carrier.DefaultProviders.
	PerMailbox int `json:"per_mailbox"`
}

// carrierNames maps a mailbox provider to its name in
// carrier.DefaultProviders where they differ.
var carrierNames = map[string]string{"gmail": "google"}

// Connections is the most sessions open at once from one address to the
// provider of mailbox.
func (s Settings) Connections(mailbox string) int {
	if mailbox == delivery.OtherMailbox.ID {
		return cmp.Or(max(s.PerDomain, 0), carrier.DefaultConnections)
	}
	if s.PerMailbox > 0 {
		return s.PerMailbox
	}
	name := cmp.Or(carrierNames[mailbox], mailbox)
	if i := slices.IndexFunc(carrier.DefaultProviders, func(p carrier.Provider) bool { return p.Name == name }); i >= 0 {
		return carrier.DefaultProviders[i].Connections
	}
	return carrier.DefaultConnections
}

// HeldError is a failure of the instance itself before any session, such
// as a policy it could not read: the item waits with the reason as its
// last error and no event.
type HeldError struct{ Reason string }

func (e *HeldError) Error() string { return e.Reason }

// Held returns a HeldError with a formatted reason.
func Held(format string, args ...any) error {
	return &HeldError{Reason: fmt.Sprintf(format, args...)}
}
