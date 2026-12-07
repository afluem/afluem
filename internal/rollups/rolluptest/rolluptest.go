// Package rolluptest reads the delivery counters for tests.
package rolluptest

import (
	"context"
	"time"

	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

// Sums returns the counts of each key in [from, to), its shards summed;
// from is on a rollups.Bucket boundary.
func Sums(ctx context.Context, q *store.Queries, from, to time.Time) (map[rollups.Key]rollups.Counts, error) {
	rows, err := q.RollupGroups(ctx, store.RollupGroupsParams{
		SlotSeconds: rollups.Bucket.Seconds(), RangeFrom: store.Time(from), RangeTo: store.Time(to),
		Mailboxes: []string{}, SendingDomains: []string{},
	})
	if err != nil {
		return nil, err
	}
	out := map[rollups.Key]rollups.Counts{}
	for _, r := range rows {
		k := rollups.Key{Bucket: r.Slot.Time.UTC(), Mailbox: r.Mailbox, SendingDomain: r.SendingDomain}
		out[k] = rollups.Counts{
			Sent: r.Sent, Delivered: r.Delivered, Deferred: r.Deferred, Returned: r.Returned, Complained: r.Complained,
			ReturnedRecipient: r.ReturnedRecipient, ReturnedPolicy: r.ReturnedPolicy, ReturnedExpired: r.ReturnedExpired,
			SuppressionsAdded: r.SuppressionsAdded,
			Latency:           [rollups.Bins]int64{r.Lat0, r.Lat1, r.Lat2, r.Lat3, r.Lat4, r.Lat5, r.Lat6, r.Lat7, r.Lat8, r.Lat9, r.Lat10, r.Lat11},
			DeliveredTLS:      r.DeliveredTls,
			Attempts:          [4]int64{r.Attempts1, r.Attempts2, r.Attempts35, r.Attempts6Plus},
		}
	}
	return out, nil
}
