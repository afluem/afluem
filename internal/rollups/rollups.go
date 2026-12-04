// Package rollups keeps the delivery counters of each 5-minute bucket,
// mailbox provider and sending domain, written in the transaction that
// stores the event they count, so the metrics read a few rows instead of
// every message.
package rollups

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/bounce"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/store"
)

// Bucket is the width of a rollup row.
const Bucket = 5 * time.Minute

// LatencyBounds are the upper bounds of the latency bins, from acceptance
// to the delivery event; the last bin holds everything above the last
// bound.
var LatencyBounds = []time.Duration{
	time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second,
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour,
}

// Bins is the number of latency bins.
const Bins = 12

// Causes of a returned message, by the bounce category of its reply.
var (
	RecipientCauses = []bounce.Category{bounce.CategoryRecipientUnknown, bounce.CategoryDomainUnknown, bounce.CategoryMailboxDisabled, bounce.CategoryMailboxFull}
	PolicyCauses    = []bounce.Category{bounce.CategoryPolicy, bounce.CategorySenderAuthentication, bounce.CategoryTransportSecurity, bounce.CategoryRateLimited, bounce.CategoryContent}
)

// Key is one rollup row.
type Key struct {
	Bucket        time.Time
	Mailbox       string
	SendingDomain string
	// Origin is the message's source and pool; empty for mail Afluem did
	// not queue, and for reply rows, which do not split by it.
	Origin delivery.Origin
}

// KeyOf returns the row an event at t to recipient, from the sending
// identity or the from address, counts in.
func KeyOf(t time.Time, recipient, identity, from string) Key {
	return Key{
		Bucket:        t.UTC().Truncate(Bucket),
		Mailbox:       delivery.MailboxOf(recipient).ID,
		SendingDomain: delivery.SendingDomain(identity, from),
	}
}

// Counts are the counters of one row, or what one event adds to it.
type Counts struct {
	Sent, Delivered, Deferred, Returned, Complained    int64
	ReturnedRecipient, ReturnedPolicy, ReturnedExpired int64
	SuppressionsAdded                                  int64
	Latency                                            [Bins]int64
	// DeliveredTLS counts deliveries whose session used TLS, and
	// Attempts deliveries by their attempt (1, 2, 3 to 5, 6 or more),
	// for deliveries whose attempt is known.
	DeliveredTLS int64
	Attempts     [4]int64
}

// Add adds o to c.
func (c *Counts) Add(o Counts) {
	c.Sent += o.Sent
	c.Delivered += o.Delivered
	c.Deferred += o.Deferred
	c.Returned += o.Returned
	c.Complained += o.Complained
	c.ReturnedRecipient += o.ReturnedRecipient
	c.ReturnedPolicy += o.ReturnedPolicy
	c.ReturnedExpired += o.ReturnedExpired
	c.SuppressionsAdded += o.SuppressionsAdded
	for i := range c.Latency {
		c.Latency[i] += o.Latency[i]
	}
	c.DeliveredTLS += o.DeliveredTLS
	for i := range c.Attempts {
		c.Attempts[i] += o.Attempts[i]
	}
}

// AttemptBin returns the Attempts bin of the n-th attempt, n >= 1.
func AttemptBin(n int) int {
	switch {
	case n <= 1:
		return 0
	case n == 2:
		return 1
	case n <= 5:
		return 2
	}
	return 3
}

// LatencyBin returns the bin of a latency.
func LatencyBin(d time.Duration) int {
	for i, bound := range LatencyBounds {
		if d < bound {
			return i
		}
	}
	return Bins - 1
}

// FromEvent returns what e adds at the time it happened: an accepted
// event is a sent message, a delivered one a delivery with its latency
// from sentAt (none when sentAt is zero or after the event) and, when
// its attempt is known, its attempt and whether it used TLS, a deferred
// one a deferral, a bounced or rejected one a returned message with its
// cause, a complained one a complaint. Other events add nothing.
func FromEvent(e delivery.Event, sentAt time.Time) Counts {
	var c Counts
	switch e.Type {
	case delivery.TypeAccepted:
		c.Sent = 1
	case delivery.TypeDelivered:
		c.Delivered = 1
		if !sentAt.IsZero() && !e.At.Before(sentAt) {
			c.Latency[LatencyBin(e.At.Sub(sentAt))] = 1
		}
		if e.Attempt > 0 {
			c.Attempts[AttemptBin(e.Attempt)] = 1
			if e.TLS {
				c.DeliveredTLS = 1
			}
		}
	case delivery.TypeDeferred:
		c.Deferred = 1
	case delivery.TypeBounced, delivery.TypeRejected:
		c.Returned = 1
		switch cat := e.Classification.Category; {
		case cat == bounce.CategoryExpired:
			c.ReturnedExpired = 1
		case slices.Contains(RecipientCauses, cat):
			c.ReturnedRecipient = 1
		case slices.Contains(PolicyCauses, cat):
			c.ReturnedPolicy = 1
		}
	case delivery.TypeComplained:
		c.Complained = 1
	}
	return c
}

// Zero reports whether c adds nothing.
func (c Counts) Zero() bool { return c == Counts{} }

// Add adds c to the row of k with q, which should be the transaction that
// stored what c counts.
func Add(ctx context.Context, q *store.Queries, k Key, c Counts) error {
	if c.Zero() {
		return nil
	}
	l := c.Latency
	err := q.AddRollup(ctx, store.AddRollupParams{
		Bucket: pgtype.Timestamptz{Time: k.Bucket, Valid: true}, Mailbox: k.Mailbox, SendingDomain: k.SendingDomain,
		SourceType: k.Origin.SourceType, SourceID: k.Origin.SourceID, IpPool: k.Origin.Pool,
		DeliveredTls: c.DeliveredTLS, Attempts1: c.Attempts[0], Attempts2: c.Attempts[1], Attempts35: c.Attempts[2], Attempts6Plus: c.Attempts[3],
		Sent: c.Sent, Delivered: c.Delivered, Deferred: c.Deferred, Returned: c.Returned, Complained: c.Complained,
		ReturnedRecipient: c.ReturnedRecipient, ReturnedPolicy: c.ReturnedPolicy, ReturnedExpired: c.ReturnedExpired,
		SuppressionsAdded: c.SuppressionsAdded,
		Lat0:              l[0], Lat1: l[1], Lat2: l[2], Lat3: l[3], Lat4: l[4], Lat5: l[5],
		Lat6: l[6], Lat7: l[7], Lat8: l[8], Lat9: l[9], Lat10: l[10], Lat11: l[11],
	})
	if err != nil {
		return fmt.Errorf("rollups: add: %w", err)
	}
	return nil
}

// AddSource adds the sent, delivered, deferred and returned counts of c
// to the source row of the bucket holding at, with q, which should be the
// transaction that stored what c counts.
func AddSource(ctx context.Context, q *store.Queries, at time.Time, sourceType, sourceID string, c Counts) error {
	if c.Sent == 0 && c.Delivered == 0 && c.Deferred == 0 && c.Returned == 0 {
		return nil
	}
	err := q.AddSourceRollup(ctx, store.AddSourceRollupParams{
		Bucket: pgtype.Timestamptz{Time: at.UTC().Truncate(Bucket), Valid: true}, SourceType: sourceType, SourceID: sourceID,
		Sent: c.Sent, Delivered: c.Delivered, Deferred: c.Deferred, Returned: c.Returned,
	})
	if err != nil {
		return fmt.Errorf("rollups: add source: %w", err)
	}
	return nil
}

// Row returns the key and counts of a row of ListRollups, which sums a
// key's shards.
func Row(r store.ListRollupsRow) (Key, Counts) {
	k := Key{Bucket: r.Bucket.Time.UTC(), Mailbox: r.Mailbox, SendingDomain: r.SendingDomain}
	c := Counts{
		Sent: r.Sent, Delivered: r.Delivered, Deferred: r.Deferred, Returned: r.Returned, Complained: r.Complained,
		ReturnedRecipient: r.ReturnedRecipient, ReturnedPolicy: r.ReturnedPolicy, ReturnedExpired: r.ReturnedExpired,
		SuppressionsAdded: r.SuppressionsAdded,
		Latency:           [Bins]int64{r.Lat0, r.Lat1, r.Lat2, r.Lat3, r.Lat4, r.Lat5, r.Lat6, r.Lat7, r.Lat8, r.Lat9, r.Lat10, r.Lat11},
		DeliveredTLS:      r.DeliveredTls,
		Attempts:          [4]int64{r.Attempts1, r.Attempts2, r.Attempts35, r.Attempts6Plus},
	}
	return k, c
}

// Reply is one reply a receiving server gave to a delivery attempt.
type Reply struct {
	Code     int
	Enhanced string
	Category bounce.Category
	At       time.Time
	// DeferredFirst is set on a returned message that an earlier
	// deferral with the same category preceded.
	DeferredFirst bool
}

// AddReply counts r in the reply row of k with q, which should be the
// transaction that stored the event r came from.
func AddReply(ctx context.Context, q *store.Queries, k Key, r Reply) error {
	var first int64
	if r.DeferredFirst {
		first = 1
	}
	err := q.AddReplyRollup(ctx, store.AddReplyRollupParams{
		Bucket: pgtype.Timestamptz{Time: k.Bucket, Valid: true}, Mailbox: k.Mailbox, SendingDomain: k.SendingDomain,
		Code: int32(r.Code), Enhanced: r.Enhanced, Category: string(r.Category), //nolint:gosec // G115: reply codes are 200 to 599
		DeferredFirst: first, At: pgtype.Timestamptz{Time: r.At, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("rollups: add reply: %w", err)
	}
	return nil
}
