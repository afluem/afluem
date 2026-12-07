// Package requestlog records the requests the instance answers: /v1 with
// an API key or a console session, MCP tool calls and SMTP submissions,
// with who made them, what they carried and what they got, secrets
// redacted.
package requestlog

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/afluem/afluem/internal/partitions"
)

// Sources of a request.
const (
	SourceAPIKey  = "api_key"
	SourceConsole = "console"
	SourceMCP     = "mcp"
	SourceSMTP    = "smtp"
)

// Actor types.
const (
	ActorAPIKey    = "api_key"
	ActorUser      = "user"
	ActorMCPClient = "mcp_client"
)

// BodyLimit is the most of a request or response body the log keeps by
// default; MaxBodyLimit is the most a recorder takes.
const (
	BodyLimit    = 16 << 10
	MaxBodyLimit = 1 << 20
)

// Actor is who made a request. An MCP client is its OAuth client, so a
// new authorization stays the same actor; Grant is the grant it used.
type Actor struct {
	Type, ID, Name, OnBehalfOf, Grant string
}

// Entry is one request as the log keeps it.
type Entry struct {
	ID              string
	At              time.Time
	Source          string
	Method          string
	Path            string
	Operation       string
	Status          int
	Duration        time.Duration
	Actor           Actor
	IP              string
	UserAgent       string
	Query           string
	MessageIDs      []string
	RequestHeaders  map[string]string
	RequestBody     string
	RequestCut      bool
	ResponseHeaders map[string]string
	ResponseBody    string
	ResponseCut     bool
}

// NewID returns a UUIDv7 of the millisecond of at, so a lookup by id
// reads one partition.
func NewID(at time.Time) string {
	return partitions.NewUUIDv7(at).String()
}

// AtOf returns the millisecond an id of NewID carries.
func AtOf(id string) (time.Time, bool) {
	u, err := uuid.Parse(id)
	if err != nil || u.Version() != 7 {
		return time.Time{}, false
	}
	sec, nsec := u.Time().UnixTime()
	return time.Unix(sec, nsec).UTC().Truncate(time.Millisecond), true
}

type noteKey struct{}

// Note is what the handlers of a request learn about it while it runs:
// the source, the operation, the actor and the messages it queued.
type Note struct {
	mu        sync.Mutex
	source    string
	operation string
	actor     Actor
	messages  []string
	skip      bool
	send      bool
	status    int
}

// WithNote returns ctx carrying n.
func WithNote(ctx context.Context, n *Note) context.Context {
	return context.WithValue(ctx, noteKey{}, n)
}

// NoteOf returns the note of the request of ctx; its methods do nothing
// on a request that is not recorded.
func NoteOf(ctx context.Context) *Note {
	n, _ := ctx.Value(noteKey{}).(*Note)
	return n
}

// SetSource replaces the source the request was recorded with.
func (n *Note) SetSource(source string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.source = source
}

// SetOperation names the operation, MCP tool or SMTP command.
func (n *Note) SetOperation(op string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.operation = op
}

// SetActor records who made the request.
func (n *Note) SetActor(a Actor) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.actor = a
}

// SetStatus replaces the status recorded, for an answer whose HTTP status
// does not say it failed, such as an MCP tool error.
func (n *Note) SetStatus(status int) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.status = status
}

// AddMessages records messages the request queued.
func (n *Note) AddMessages(ids ...string) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.messages = append(n.messages, ids...)
}

// MarkSend says the request carries a message to send, whose body the log
// keeps only when the recorder's SendBodies is set.
func (n *Note) MarkSend() {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.send = true
}

func (n *Note) sends() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.send
}

// Skip leaves the request out of the log.
func (n *Note) Skip() {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.skip = true
}

func (n *Note) apply(e *Entry) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.source != "" {
		e.Source = n.source
	}
	if n.operation != "" {
		e.Operation = n.operation
	}
	e.Actor = n.actor
	if n.status != 0 {
		e.Status = n.status
	}
	e.MessageIDs = append(e.MessageIDs, n.messages...)
	return !n.skip
}
