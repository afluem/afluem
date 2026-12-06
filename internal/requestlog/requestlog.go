// Package requestlog records the requests the instance answers: /v1 with
// an API key or a console session, MCP tool calls and SMTP submissions,
// with who made them, what they carried and what they got, secrets
// redacted.
package requestlog

import (
	"context"
	"crypto/rand"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"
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

const stampWidth = 12

// NewID returns an id that carries at to the microsecond, so a lookup by
// id reads one partition: req_, 12 base-36 digits of at, 8 random ones.
func NewID(at time.Time) string {
	stamp := strconv.FormatInt(at.UnixMicro(), 36)
	var b strings.Builder
	b.WriteString("req_")
	b.WriteString(strings.Repeat("0", max(0, stampWidth-len(stamp))))
	b.WriteString(stamp)
	for range 8 {
		n, _ := rand.Int(rand.Reader, big.NewInt(36))
		b.WriteString(strconv.FormatInt(n.Int64(), 36))
	}
	return b.String()
}

// AtOf returns the time an id of NewID carries.
func AtOf(id string) (time.Time, bool) {
	rest, ok := strings.CutPrefix(id, "req_")
	if !ok || len(rest) != stampWidth+8 {
		return time.Time{}, false
	}
	micros, err := strconv.ParseInt(rest[:stampWidth], 36, 64)
	if err != nil || micros <= 0 {
		return time.Time{}, false
	}
	return time.UnixMicro(micros).UTC(), true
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
