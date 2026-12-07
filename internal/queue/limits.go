package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/nodes"
	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/store"
)

// Limits are the limits the live delivery nodes deliver under, as each
// publishes them with its heartbeat, and how much of each is in use.
type Limits struct {
	// Connections is the most sessions one live node opens at once, its
	// batch; Rate the messages a second the instance delivers, zero for
	// no limit.
	Connections, Rate int
	// InUse is the rows in sending; RateLastMinute the deliveries a
	// second over the last minute.
	InUse          int
	RateLastMinute float64
	// Mailboxes are the known mailboxes, then the other recipient
	// domains with rows in sending or deliveries in the last minute, by
	// name.
	Mailboxes []MailboxUse
	// Sources are the API keys with what each queued this UTC hour.
	Sources []SourceUse
}

// MailboxUse is one destination of the sending limits.
type MailboxUse struct {
	// Key is the mailbox, or the recipient domain for Other.
	Key, Mailbox string
	// Connections is the most sessions one address opens to it.
	Connections, InUse, SentLastMinute int
}

// SourceUse is one API key's hourly use.
type SourceUse struct {
	ID              string
	Name            string
	MessagesPerHour *int32
	SentThisHour    int
}

// ReadLimits reads the sending limits at now.
func ReadLimits(ctx context.Context, pool *pgxpool.Pool, now time.Time) (Limits, error) {
	live, err := nodes.Live(ctx, pool)
	if err != nil {
		return Limits{}, fmt.Errorf("sending limits: %w", err)
	}
	var fleet []port.Settings
	out := Limits{}
	for _, n := range live {
		var s port.Settings
		if err := json.Unmarshal(n.Settings, &s); err != nil {
			return Limits{}, fmt.Errorf("sending limits: settings of %s: %w", n.ID, err)
		}
		fleet = append(fleet, s)
		out.Connections = max(out.Connections, s.Batch)
		out.Rate = max(out.Rate, s.Rate)
	}
	if len(fleet) == 0 {
		fleet = []port.Settings{{}}
	}
	q := store.New(pool)
	sessions, err := q.SendingSessions(ctx)
	if err != nil {
		return Limits{}, fmt.Errorf("sending limits: sessions: %w", err)
	}
	sent, err := q.DeliveredSinceByDomain(ctx, store.Time(now.Add(-time.Minute)))
	if err != nil {
		return Limits{}, fmt.Errorf("sending limits: sent: %w", err)
	}
	keys, err := q.APIKeySendsThisHour(ctx, store.Time(now.UTC().Truncate(time.Hour)))
	if err != nil {
		return Limits{}, fmt.Errorf("sending limits: sources: %w", err)
	}
	byKey := map[string]int{}
	use := func(key, mailbox string) *MailboxUse {
		if i, ok := byKey[key]; ok {
			return &out.Mailboxes[i]
		}
		c := 0
		for _, s := range fleet {
			c = max(c, s.Connections(mailbox))
		}
		byKey[key] = len(out.Mailboxes)
		out.Mailboxes = append(out.Mailboxes, MailboxUse{Key: key, Mailbox: mailbox, Connections: c})
		return &out.Mailboxes[len(out.Mailboxes)-1]
	}
	for _, m := range delivery.Mailboxes {
		use(m.ID, m.ID)
	}
	for _, r := range sessions {
		use(r.Provider, r.Mailbox).InUse += int(r.Sessions)
		out.InUse += int(r.Sessions)
	}
	total := 0
	for _, r := range sent {
		total += int(r.Sent)
		key := Provider(delivery.MailboxOf("x@"+r.Domain).ID, r.Domain)
		if i, ok := byKey[key]; ok {
			out.Mailboxes[i].SentLastMinute += int(r.Sent)
		}
	}
	out.RateLastMinute = float64(total) / 60
	known := len(delivery.Mailboxes)
	slices.SortFunc(out.Mailboxes[known:], func(a, b MailboxUse) int { return strings.Compare(a.Key, b.Key) })
	for _, k := range keys {
		out.Sources = append(out.Sources, SourceUse{ID: k.ID.String(), Name: k.Name, MessagesPerHour: k.MessagesPerHour, SentThisHour: int(k.Sent)})
	}
	return out, nil
}
