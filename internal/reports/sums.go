package reports

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/stats"
	"github.com/afluem/afluem/internal/store"
)

// Key is the dimension values of a sum; a dimension the query did not
// split by is empty. Pool is the pool's name, IP the public address.
type Key struct {
	Mailbox, Domain, SourceType, SourceID, Pool string
	Code, Enhanced, Category, IP                string
	Reporter, SourceIP, Disposition, DKIM, SPF  string
	PolicyDomain, PolicyType                    string
	ReqSource, Operation, Status                string
	ActorID, ActorName                          string
}

// Sum is the counters of one slot and key: Group for deliveries, Counts
// by name for the other datasets.
type Sum struct {
	Slot   time.Time
	Key    Key
	Group  stats.Group
	Counts map[string]int64
}

// Query asks for the counters of [From, To) in slots of Slot from From,
// split by Dimensions, keeping the rows that match Filters (provider ids,
// sending domains, source ids, IP pool names; a pool name that does not
// exist matches nothing). Domains splits by sending domain without the
// dimension, for the sending_domains metric. From, To and Slot are whole
// 5-minute buckets; within the last 15 days unless all three are whole
// hours.
type Query struct {
	From, To   time.Time
	Slot       time.Duration
	Dimensions []string
	Filters    map[string][]string
	Domains    bool
}

// Peak is the messages sent in one 5-minute bucket.
type Peak struct {
	Bucket time.Time
	Sent   int64
}

// filters are the filter arrays of the report queries.
type filters struct {
	mailboxes, domains, sources, pools []string
	// none is a pool filter whose names all do not exist.
	none bool
}

func (r *Runner) filters(ctx context.Context, f map[string][]string) (filters, []store.ReportPoolNamesRow, error) {
	out := filters{mailboxes: []string{}, domains: []string{}, sources: []string{}, pools: []string{}}
	out.mailboxes = append(out.mailboxes, f[DimensionMailbox]...)
	for _, d := range f[DimensionDomain] {
		out.domains = append(out.domains, strings.ToLower(d))
	}
	out.sources = append(out.sources, f[DimensionSource]...)
	pools, err := store.New(r.Pool).ReportPoolNames(ctx)
	if err != nil {
		return out, nil, fmt.Errorf("reports: pools: %w", err)
	}
	for _, n := range f[DimensionPool] {
		if i := slices.IndexFunc(pools, func(p store.ReportPoolNamesRow) bool { return p.Name == n }); i >= 0 {
			out.pools = append(out.pools, pools[i].ID)
		}
	}
	out.none = len(f[DimensionPool]) > 0 && len(out.pools) == 0
	return out, pools, nil
}

func (r *Runner) timeout() time.Duration {
	if r.Timeout == 0 {
		return Timeout
	}
	return r.Timeout
}

// Settle is how long before the current hour reports read the 5-minute
// rows instead of the hourly copy, so an event written late into a closed
// hour counts before the next compaction copies it.
const Settle = time.Hour

// Sums reads q in one transaction of read. Whole hours read the hourly rows up to the hour rollup_state
// marks current, or Settle before the current hour when that is earlier,
// and the 5-minute rows after it, so a compaction between reads cannot
// count a row twice; anything else reads the 5-minute rows only.
func (r *Runner) Sums(ctx context.Context, q Query) ([]Sum, error) {
	f, pools, err := r.filters(ctx, q.Filters)
	if err != nil || f.none {
		return nil, err
	}
	five := store.DeliveryReportFiveMinutesParams{
		SlotSeconds: q.Slot.Seconds(), RangeFrom: store.Time(q.From), RangeTo: store.Time(q.To),
		Mailboxes: f.mailboxes, SendingDomains: f.domains, SourceIds: f.sources, IpPools: f.pools,
		ByMailbox: slices.Contains(q.Dimensions, DimensionMailbox),
		ByDomain:  slices.Contains(q.Dimensions, DimensionDomain) || q.Domains,
		BySource:  slices.Contains(q.Dimensions, DimensionSource),
		ByPool:    slices.Contains(q.Dimensions, DimensionPool),
	}
	hourly := q.From.Equal(q.From.Truncate(time.Hour)) && q.To.Equal(q.To.Truncate(time.Hour)) && q.Slot%time.Hour == 0
	var rows []store.DeliveryReportRow
	err = r.read(ctx, func(tq *store.Queries) error {
		if hourly {
			until, err := tq.GetDeliveryHourlyUntil(ctx)
			if err != nil {
				return err
			}
			if settled := r.Now().UTC().Truncate(time.Hour).Add(-Settle); until.InfinityModifier == pgtype.Finite && until.Time.After(settled) {
				until = store.Time(settled)
			}
			rows, err = tq.DeliveryReport(ctx, store.DeliveryReportParams{
				SlotSeconds: five.SlotSeconds, RangeFrom: five.RangeFrom, RangeTo: five.RangeTo, HourlyUntil: until,
				Mailboxes: five.Mailboxes, SendingDomains: five.SendingDomains, SourceIds: five.SourceIds, IpPools: five.IpPools,
				ByMailbox: five.ByMailbox, ByDomain: five.ByDomain, BySource: five.BySource, ByPool: five.ByPool,
			})
			return err
		}
		got, err := tq.DeliveryReportFiveMinutes(ctx, five)
		for _, row := range got {
			rows = append(rows, store.DeliveryReportRow(row))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	poolName := map[string]string{}
	for _, p := range pools {
		poolName[p.ID] = p.Name
	}
	out := make([]Sum, len(rows))
	for i, row := range rows {
		pool := row.IpPool
		if n, ok := poolName[pool]; ok {
			pool = n
		}
		out[i] = Sum{Slot: row.Slot.Time.UTC(), Key: Key{Mailbox: row.Mailbox, Domain: row.SendingDomain, SourceType: row.SourceType, SourceID: row.SourceID, Pool: pool}}
		out[i].Group.Add(countsOf(row), row.SendingDomain)
	}
	return out, nil
}

// Peaks returns the messages sent in each 5-minute bucket of [from, to)
// that matches f, oldest first; 5-minute rows stay 15 days.
func (r *Runner) Peaks(ctx context.Context, from, to time.Time, f map[string][]string) ([]Peak, error) {
	fs, _, err := r.filters(ctx, f)
	if err != nil || fs.none {
		return nil, err
	}
	rows, err := store.New(r.Pool).DeliveryReportPeaks(ctx, store.DeliveryReportPeaksParams{
		RangeFrom: store.Time(from), RangeTo: store.Time(to), Mailboxes: fs.mailboxes, SendingDomains: fs.domains, SourceIds: fs.sources, IpPools: fs.pools,
	})
	if err != nil {
		return nil, fmt.Errorf("reports: peaks: %w", err)
	}
	out := make([]Peak, len(rows))
	for i, row := range rows {
		out[i] = Peak{Bucket: row.Bucket.Time.UTC(), Sent: row.Sent}
	}
	return out, nil
}

// Names labels dimension values: mailbox providers, API keys by name,
// the instance's own sources, pools by name.
type Names struct {
	keys map[string]string
}

// Names reads the names of the API keys the sums hold.
func (r *Runner) Names(ctx context.Context, sets ...[]Sum) (Names, error) {
	var ids []string
	for _, sums := range sets {
		for _, s := range sums {
			if s.Key.SourceType == "api_key" && !slices.Contains(ids, s.Key.SourceID) {
				ids = append(ids, s.Key.SourceID)
			}
		}
	}
	n := Names{keys: map[string]string{}}
	if len(ids) == 0 {
		return n, nil
	}
	named, err := store.New(r.Pool).ReportSourceNames(ctx, ids)
	if err != nil {
		return n, fmt.Errorf("reports: sources: %w", err)
	}
	for _, k := range named {
		n.keys[k.ID] = k.Name
	}
	return n, nil
}

// Source names a source: an API key by its name, a test send as Send
// test, the instance's sign-up codes and TLS reports by what they are.
func (n Names) Source(typ, id string) string {
	switch typ {
	case "api_key":
		if name, ok := n.keys[id]; ok {
			return name
		}
	case "test":
		return "Send test"
	case "account":
		switch id {
		case "signup":
			return "Sign-up code"
		case "tlsrpt":
			return "TLS report"
		}
	}
	return id
}

// Value is the value of dimension dim in k.
func (n Names) Value(dim string, k Key) Value {
	var v Value
	switch dim {
	case DimensionMailbox:
		v = Value{Key: k.Mailbox, Label: k.Mailbox}
		for _, m := range append(slices.Clone(delivery.Mailboxes), delivery.OtherMailbox) {
			if m.ID == k.Mailbox {
				v.Label = m.Label
			}
		}
	case DimensionDomain:
		v = Value{Key: k.Domain, Label: k.Domain}
	case DimensionSource:
		v = Value{Key: k.SourceID, Label: n.Source(k.SourceType, k.SourceID)}
	case DimensionPool:
		v = Value{Key: k.Pool, Label: k.Pool}
	case DimensionCode:
		v = Value{Key: k.Code, Label: k.Code}
	case DimensionEnhanced:
		v = Value{Key: k.Enhanced, Label: k.Enhanced}
	case DimensionCategory:
		v = Value{Key: k.Category, Label: k.Category}
	case DimensionIP:
		v = Value{Key: k.IP, Label: k.IP}
	case DimensionReporter:
		v = Value{Key: k.Reporter, Label: k.Reporter}
	case DimensionSourceIP:
		v = Value{Key: k.SourceIP, Label: k.SourceIP}
	case DimensionDisposition:
		v = Value{Key: k.Disposition, Label: k.Disposition}
	case DimensionDKIM:
		v = Value{Key: k.DKIM, Label: k.DKIM}
	case DimensionSPF:
		v = Value{Key: k.SPF, Label: k.SPF}
	case DimensionPolicyDomain:
		v = Value{Key: k.PolicyDomain, Label: k.PolicyDomain}
	case DimensionPolicyType:
		v = Value{Key: k.PolicyType, Label: k.PolicyType}
	case DimensionReqSource:
		v = Value{Key: k.ReqSource, Label: k.ReqSource}
	case DimensionOperation:
		v = Value{Key: k.Operation, Label: k.Operation}
	case DimensionStatus:
		v = Value{Key: k.Status, Label: k.Status}
	case DimensionActor:
		v = Value{Key: k.ActorID, Label: k.ActorName}
	}
	if v.Key == "" {
		v.Label = "none"
	}
	return v
}

func countsOf(row store.DeliveryReportRow) rollups.Counts {
	return rollups.Counts{
		Sent: row.Sent, Delivered: row.Delivered, Deferred: row.Deferred, Returned: row.Returned, Complained: row.Complained,
		ReturnedRecipient: row.ReturnedRecipient, ReturnedPolicy: row.ReturnedPolicy, ReturnedExpired: row.ReturnedExpired,
		SuppressionsAdded: row.SuppressionsAdded,
		Latency:           [rollups.Bins]int64{row.Lat0, row.Lat1, row.Lat2, row.Lat3, row.Lat4, row.Lat5, row.Lat6, row.Lat7, row.Lat8, row.Lat9, row.Lat10, row.Lat11},
		DeliveredTLS:      row.DeliveredTls,
		Attempts:          [4]int64{row.Attempts1, row.Attempts2, row.Attempts35, row.Attempts6Plus},
	}
}
