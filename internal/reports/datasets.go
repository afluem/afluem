package reports

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/afluem/afluem/internal/stats"
	"github.com/afluem/afluem/internal/store"
)

// Datasets besides Deliveries.
const (
	Replies = "replies"
	IPs     = "ips"
)

// Dimensions of the replies and ips datasets.
const (
	DimensionCode     = "code"
	DimensionEnhanced = "enhanced"
	DimensionCategory = "category"
	DimensionIP       = "ip"
)

var replyDataset = Dataset{
	Name: Replies,
	Description: "Replies receiving servers gave to delivery attempts, one per attempt, counted at the time each came, " +
		"by code, enhanced code and the category Afluem sorted it into.",
	Dimensions: []Field{
		{Name: DimensionProvider, Description: "Mailbox provider of the recipient, such as gmail; other for every domain not known."},
		{Name: DimensionDomain, Description: "Domain the message was sent from."},
		{Name: DimensionCode, Description: "SMTP reply code, such as 421."},
		{Name: DimensionEnhanced, Description: "Enhanced status code, such as 4.7.0; empty when the server sent none."},
		{Name: DimensionCategory, Description: "Category of the reply, such as rate_limited or recipient; empty for a success."},
	},
	Metrics: []Field{
		{"attempts", "Attempts answered with the reply.", UnitCount},
		{"deferred_first", "Returns whose message was deferred earlier with the same category.", UnitCount},
	},
}

var ipDataset = Dataset{
	Name: IPs,
	Description: "What each delivery attempt from a sending address ended in, by hour, mailbox provider and address. " +
		"An address counts in the pool it is in now.",
	Dimensions: []Field{
		{Name: DimensionIP, Description: "Public sending address."},
		{Name: DimensionProvider, Description: "Mailbox provider of the recipient, such as gmail; other for every domain not known."},
		{Name: DimensionPool, Description: "IP pool the address is in now."},
	},
	Metrics: []Field{
		{"attempts", "Delivery attempts from the address.", UnitCount},
		{"delivered", "Attempts that delivered.", UnitCount},
		{"deferred", "Attempts deferred.", UnitCount},
		{"returned", "Attempts that returned the message.", UnitCount},
		{"delivered_rate", "Deliveries divided by attempts.", UnitRatio},
		{"deferred_rate", "Deferrals divided by attempts.", UnitRatio},
		{"returned_rate", "Returns divided by attempts.", UnitRatio},
	},
	hourly: true,
}

// acc is the sums of one total, dimension value or cell.
type acc struct {
	group  stats.Group
	counts map[string]int64
}

func (a *acc) add(s Sum) {
	a.group.Merge(s.Group)
	for k, v := range s.Counts {
		if a.counts == nil {
			a.counts = map[string]int64{}
		}
		a.counts[k] += v
	}
}

// values computes the metrics of a in dataset ds.
func values(ds string, a acc, metrics []string) map[string]*float64 {
	if ds == Deliveries {
		return stats.Values(a.group, metrics)
	}
	c := a.counts
	attempts := c["attempts"]
	if ds == IPs {
		attempts = c["delivered"] + c["deferred"] + c["returned"]
	}
	ratio := func(n int64) *float64 {
		if attempts == 0 {
			return nil
		}
		v := float64(n) / float64(attempts)
		return &v
	}
	out := make(map[string]*float64, len(metrics))
	for _, m := range metrics {
		switch m {
		case "attempts":
			v := float64(attempts)
			out[m] = &v
		case "delivered_rate", "deferred_rate", "returned_rate":
			out[m] = ratio(c[strings.TrimSuffix(m, "_rate")])
		default:
			v := float64(c[m])
			out[m] = &v
		}
	}
	return out
}

// sums reads q from dataset ds.
func (r *Runner) sums(ctx context.Context, ds string, q Query) ([]Sum, error) {
	switch ds {
	case Replies:
		return r.replySums(ctx, q)
	case IPs:
		return r.ipSums(ctx, q)
	}
	return r.Sums(ctx, q)
}

// read runs report statements in one read-only repeatable-read
// transaction under the timeout, planned for their parameters: a generic
// plan cannot see that a range or the hourly mark leaves out most rows.
func (r *Runner) read(ctx context.Context, f func(*store.Queries) error) error {
	err := pgx.BeginTxFunc(ctx, r.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d; SET LOCAL work_mem = '64MB'; SET LOCAL jit = off; SET LOCAL plan_cache_mode = force_custom_plan", r.timeout().Milliseconds())); err != nil {
			return err
		}
		return f(store.New(tx))
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "57014" {
		return TooLarge{"the report took too long; shorten the range, drop a dimension or add a filter"}
	}
	if err != nil {
		return fmt.Errorf("reports: query: %w", err)
	}
	return nil
}

func list(values []string, lower bool) []string {
	out := []string{}
	for _, v := range values {
		if lower {
			v = strings.ToLower(v)
		}
		out = append(out, v)
	}
	return out
}

// replySums reads the 5-minute and hourly reply rows of q in one
// statement; the move deletes the 5-minute rows it sums, so the snapshot
// counts each reply once.
func (r *Runner) replySums(ctx context.Context, q Query) ([]Sum, error) {
	codes := []int32{}
	for _, c := range q.Filters[DimensionCode] {
		n, err := strconv.ParseInt(c, 10, 32)
		if err != nil {
			return nil, invalid("code %q is not a reply code", c)
		}
		codes = append(codes, int32(n))
	}
	var rows []store.ReplyReportRow
	err := r.read(ctx, func(tq *store.Queries) error {
		var err error
		rows, err = tq.ReplyReport(ctx, store.ReplyReportParams{
			SlotSeconds: q.Slot.Seconds(), RangeFrom: ts(q.From), RangeTo: ts(q.To),
			ByProvider: slices.Contains(q.Dimensions, DimensionProvider), ByDomain: slices.Contains(q.Dimensions, DimensionDomain),
			ByCode: slices.Contains(q.Dimensions, DimensionCode), ByEnhanced: slices.Contains(q.Dimensions, DimensionEnhanced),
			ByCategory: slices.Contains(q.Dimensions, DimensionCategory),
			Mailboxes:  list(q.Filters[DimensionProvider], false), SendingDomains: list(q.Filters[DimensionDomain], true),
			Codes: codes, EnhancedCodes: list(q.Filters[DimensionEnhanced], false), Categories: list(q.Filters[DimensionCategory], false),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]Sum, len(rows))
	for i, row := range rows {
		code := ""
		if row.Code != 0 {
			code = strconv.Itoa(int(row.Code))
		}
		out[i] = Sum{
			Slot:   row.Slot.Time.UTC(),
			Key:    Key{Provider: row.Mailbox, Domain: row.SendingDomain, Code: code, Enhanced: row.Enhanced, Category: row.Category},
			Counts: map[string]int64{"attempts": row.Attempts, "deferred_first": row.DeferredFirst},
		}
	}
	return out, nil
}

// ipSums reads the hourly outcome rows of each sending address.
func (r *Runner) ipSums(ctx context.Context, q Query) ([]Sum, error) {
	var rows []store.IPReportRow
	err := r.read(ctx, func(tq *store.Queries) error {
		var err error
		rows, err = tq.IPReport(ctx, store.IPReportParams{
			SlotSeconds: q.Slot.Seconds(), RangeFrom: ts(q.From), RangeTo: ts(q.To),
			ByIp: slices.Contains(q.Dimensions, DimensionIP), ByProvider: slices.Contains(q.Dimensions, DimensionProvider),
			ByPool:    slices.Contains(q.Dimensions, DimensionPool),
			Addresses: list(q.Filters[DimensionIP], false), Mailboxes: list(q.Filters[DimensionProvider], false), IpPools: list(q.Filters[DimensionPool], false),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]Sum, len(rows))
	for i, row := range rows {
		out[i] = Sum{
			Slot:   row.Slot.Time.UTC(),
			Key:    Key{IP: row.Ip, Provider: row.Mailbox, Pool: row.IpPool},
			Counts: map[string]int64{"delivered": row.Delivered, "deferred": row.Deferred, "returned": row.Returned},
		}
	}
	return out, nil
}
