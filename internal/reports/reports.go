package reports

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/stats"
	"github.com/afluem/afluem/internal/store"
)

// Limits of one report.
const (
	MaxMetrics    = 32
	MaxDimensions = 2
	MaxLimit      = 1000
	DefaultLimit  = 100
	MaxPoints     = 10000
	Timeout       = 5 * time.Second
)

// Windows are the ranges a report can name instead of start and end.
var Windows = map[string]time.Duration{
	"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour,
	"90d": 90 * 24 * time.Hour, "365d": 365 * 24 * time.Hour,
}

// Definition is what a report asks for.
type Definition struct {
	Dataset     string
	Metrics     []string
	Dimensions  []string
	Granularity string
	// Window ends now; Start and End are used when Window is empty.
	Window     string
	Start, End time.Time
	// Filters keep the rows whose dimension is one of the values: provider
	// ids, sending domains, source ids, IP pool names.
	Filters map[string][]string
	// ComparePrevious adds the same range just before it.
	ComparePrevious bool
	// SortBy is the metric that ranks dimension values, the first metric
	// when empty; Ascending reverses the order.
	SortBy    string
	Ascending bool
	Limit     int
}

// Value is one dimension value of a row.
type Value struct {
	Key, Label string
}

// Row is one time slot and dimension values, with its metrics.
type Row struct {
	// Time is the start of the slot, zero without a granularity.
	Time       time.Time
	Dimensions map[string]Value
	// Other marks the row that sums the dimension values past Limit.
	Other    bool
	Values   map[string]*float64
	Previous map[string]*float64
}

// Result is a report's answer.
type Result struct {
	Start, End     time.Time
	Granularity    string
	Totals         map[string]*float64
	PreviousTotals map[string]*float64
	Rows           []Row
}

// Invalid is a definition the report cannot run; the caller answers 400.
type Invalid struct{ Reason string }

func (e Invalid) Error() string { return e.Reason }

// TooLarge is a definition that asks for too much; the caller answers
// 422 with the advice.
type TooLarge struct{ Reason string }

func (e TooLarge) Error() string { return e.Reason }

func invalid(format string, a ...any) error { return Invalid{fmt.Sprintf(format, a...)} }

// Runner runs reports on the rollups.
type Runner struct {
	Pool *pgxpool.Pool
	// Retention is how far back the hourly counters go.
	Retention time.Duration
	// Timeout bounds each query; zero is the package's Timeout.
	Timeout time.Duration
	Now     func() time.Time
}

// span is the aligned range of a report and how its slots split it.
type span struct {
	from, to time.Time
	// slot is the width the query bins by; month and week regroup days.
	slot time.Duration
}

// Run validates def and computes it.
func (r *Runner) Run(ctx context.Context, def Definition) (Result, error) {
	ds, ok := dataset(def.Dataset)
	if !ok {
		return Result{}, invalid("dataset must be one of %s", Deliveries)
	}
	if err := validate(ds, &def); err != nil {
		return Result{}, err
	}
	now := r.Now().UTC()
	sp, err := r.span(def, now)
	if err != nil {
		return Result{}, err
	}
	pools, err := r.poolIDs(ctx, def.Filters[DimensionPool])
	if err != nil {
		return Result{}, err
	}
	var prev []store.DeliveryReportRow
	rows, err := r.query(ctx, def, sp, pools)
	if err != nil {
		return Result{}, err
	}
	length := sp.to.Sub(sp.from)
	if def.ComparePrevious {
		before := span{from: sp.from.Add(-length), to: sp.from, slot: sp.slot}
		if def.Granularity == GranularityNone {
			before.slot = length
		}
		if before.from.Before(now.Add(-r.Retention)) {
			return Result{}, TooLarge{"the previous period starts before the counters kept (AFLUEM_REPORTS_RETENTION); shorten the range or drop the comparison"}
		}
		if prev, err = r.query(ctx, def, before, pools); err != nil {
			return Result{}, err
		}
	}
	names, err := r.labels(ctx, rows, prev)
	if err != nil {
		return Result{}, err
	}
	return build(def, sp, rows, prev, names)
}

func validate(ds Dataset, def *Definition) error {
	if len(def.Metrics) == 0 || len(def.Metrics) > MaxMetrics {
		return invalid("metrics must name between 1 and %d metrics", MaxMetrics)
	}
	for _, m := range def.Metrics {
		if !has(ds.Metrics, m) {
			return invalid("metric %q is not in dataset %s", m, ds.Name)
		}
	}
	if len(def.Dimensions) > MaxDimensions {
		return invalid("dimensions must name at most %d dimensions besides time", MaxDimensions)
	}
	for i, d := range def.Dimensions {
		if !has(ds.Dimensions, d) {
			return invalid("dimension %q is not in dataset %s", d, ds.Name)
		}
		if slices.Contains(def.Dimensions[:i], d) {
			return invalid("dimension %q is named twice", d)
		}
	}
	for d, values := range def.Filters {
		if !has(ds.Dimensions, d) {
			return invalid("filter %q is not a dimension of dataset %s", d, ds.Name)
		}
		if len(values) > 100 {
			return invalid("filter %q has more than 100 values", d)
		}
	}
	switch def.Granularity {
	case GranularityNone, Granularity5m, GranularityHour, GranularityDay, GranularityWeek, GranularityMonth:
	default:
		return invalid("granularity must be 5m, hour, day, week or month, or empty for the range's total")
	}
	if def.SortBy == "" {
		def.SortBy = def.Metrics[0]
	}
	if !has(ds.Metrics, def.SortBy) {
		return invalid("sort metric %q is not in dataset %s", def.SortBy, ds.Name)
	}
	if def.Limit == 0 {
		def.Limit = DefaultLimit
	}
	if def.Limit < 1 || def.Limit > MaxLimit {
		return invalid("limit must be between 1 and %d", MaxLimit)
	}
	if def.Window != "" {
		if _, ok := Windows[def.Window]; !ok {
			return invalid("window must be one of 1h, 24h, 7d, 30d, 90d, 365d")
		}
	} else if def.Start.IsZero() || def.End.IsZero() || !def.Start.Before(def.End) {
		return invalid("a report needs a window, or a start before its end")
	}
	return nil
}

// span aligns the range to the granularity and checks it against what
// the counters hold.
func (r *Runner) span(def Definition, now time.Time) (span, error) {
	from, to := def.Start.UTC(), def.End.UTC()
	if def.Window != "" {
		to, from = now, now.Add(-Windows[def.Window])
	}
	recent := from.After(now.Add(-rollups.Recent + time.Hour))
	unit := time.Hour
	switch def.Granularity {
	case Granularity5m:
		unit = rollups.Bucket
		if to.Sub(from) > 24*time.Hour || !recent {
			return span{}, TooLarge{"5m slots cover at most 24 hours within the last 15 days; use hour or a shorter range"}
		}
	case GranularityHour:
		if to.Sub(from) > 31*24*time.Hour {
			return span{}, TooLarge{"hour slots cover at most 31 days; use day, week or month"}
		}
	case GranularityDay, GranularityWeek, GranularityMonth:
		unit = 24 * time.Hour
	case GranularityNone:
		if recent {
			unit = rollups.Bucket
		}
	}
	from = from.Truncate(unit)
	if t := to.Truncate(unit); t.Before(to) {
		to = t.Add(unit)
	}
	if from.Before(now.Add(-r.Retention)) {
		return span{}, TooLarge{"the range starts before the counters kept (AFLUEM_REPORTS_RETENTION); shorten it"}
	}
	sp := span{from: from, to: to, slot: unit}
	if def.Granularity == GranularityNone {
		sp.slot = to.Sub(from)
	}
	return sp, nil
}

func (r *Runner) poolIDs(ctx context.Context, names []string) ([]string, error) {
	if len(names) == 0 {
		return []string{}, nil
	}
	pools, err := store.New(r.Pool).ReportPoolNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("reports: pools: %w", err)
	}
	var ids []string
	for _, n := range names {
		i := slices.IndexFunc(pools, func(p store.ReportPoolNamesRow) bool { return p.Name == n })
		if i < 0 {
			return nil, invalid("ip_pool %q does not exist", n)
		}
		ids = append(ids, pools[i].ID)
	}
	return ids, nil
}

// query reads sp in one read-only repeatable-read transaction under the
// timeout: slots of an hour or more read the hourly rows up to the hour
// rollup_state marks current and the 5-minute rows after it, so a
// compaction between reads cannot count a row twice; shorter slots read
// the 5-minute rows only.
func (r *Runner) query(ctx context.Context, def Definition, sp span, pools []string) ([]store.DeliveryReportRow, error) {
	list := func(d string, lower bool) []string {
		out := []string{}
		for _, v := range def.Filters[d] {
			if lower {
				v = strings.ToLower(v)
			}
			out = append(out, v)
		}
		return out
	}
	var rows []store.DeliveryReportRow
	err := pgx.BeginTxFunc(ctx, r.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		limit := r.Timeout
		if limit == 0 {
			limit = Timeout
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d; SET LOCAL work_mem = '64MB'; SET LOCAL jit = off", limit.Milliseconds())); err != nil {
			return err
		}
		q := store.New(tx)
		five := store.DeliveryReportFiveMinutesParams{
			SlotSeconds: sp.slot.Seconds(), RangeFrom: ts(sp.from), RangeTo: ts(sp.to),
			Mailboxes: list(DimensionProvider, false), SendingDomains: list(DimensionDomain, true),
			SourceIds: list(DimensionSource, false), IpPools: pools,
			ByProvider: slices.Contains(def.Dimensions, DimensionProvider),
			ByDomain:   slices.Contains(def.Dimensions, DimensionDomain) || slices.Contains(def.Metrics, "sending_domains"),
			BySource:   slices.Contains(def.Dimensions, DimensionSource),
			ByPool:     slices.Contains(def.Dimensions, DimensionPool),
		}
		if sp.slot >= time.Hour {
			until, err := q.GetDeliveryHourlyUntil(ctx)
			if err != nil {
				return err
			}
			rows, err = q.DeliveryReport(ctx, store.DeliveryReportParams{
				SlotSeconds: five.SlotSeconds, RangeFrom: five.RangeFrom, RangeTo: five.RangeTo, HourlyUntil: until,
				Mailboxes: five.Mailboxes, SendingDomains: five.SendingDomains, SourceIds: five.SourceIds, IpPools: five.IpPools,
				ByProvider: five.ByProvider, ByDomain: five.ByDomain, BySource: five.BySource, ByPool: five.ByPool,
			})
			return err
		}
		got, err := q.DeliveryReportFiveMinutes(ctx, five)
		for _, r := range got {
			rows = append(rows, store.DeliveryReportRow(r))
		}
		return err
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "57014" {
		return nil, TooLarge{"the report took too long; shorten the range, drop a dimension or add a filter"}
	}
	if err != nil {
		return nil, fmt.Errorf("reports: query: %w", err)
	}
	return rows, nil
}

// labels names the pools and API keys the rows hold.
func (r *Runner) labels(ctx context.Context, sets ...[]store.DeliveryReportRow) (map[string]string, error) {
	q := store.New(r.Pool)
	out := map[string]string{}
	pools, err := q.ReportPoolNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("reports: pools: %w", err)
	}
	for _, p := range pools {
		out[DimensionPool+"\x00"+p.ID] = p.Name
	}
	var keys []string
	for _, rows := range sets {
		for _, row := range rows {
			if row.SourceType == "api_key" && !slices.Contains(keys, row.SourceID) {
				keys = append(keys, row.SourceID)
			}
		}
	}
	if len(keys) > 0 {
		named, err := q.ReportSourceNames(ctx, keys)
		if err != nil {
			return nil, fmt.Errorf("reports: sources: %w", err)
		}
		for _, k := range named {
			out[DimensionSource+"\x00"+k.ID] = k.Name
		}
	}
	for _, m := range append(slices.Clone(delivery.Mailboxes), delivery.OtherMailbox) {
		out[DimensionProvider+"\x00"+m.ID] = m.Label
	}
	return out, nil
}

func valueOf(dim string, row store.DeliveryReportRow, names map[string]string) Value {
	var key string
	switch dim {
	case DimensionProvider:
		key = row.Mailbox
	case DimensionDomain:
		return Value{Key: row.SendingDomain, Label: row.SendingDomain}
	case DimensionSource:
		key = row.SourceID
	case DimensionPool:
		key = row.IpPool
	}
	label, ok := names[dim+"\x00"+key]
	switch {
	case key == "":
		label = "none"
	case !ok:
		label = key
	}
	return Value{Key: key, Label: label}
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

func add(g *stats.Group, row store.DeliveryReportRow) {
	c := countsOf(row)
	g.Counts.Add(c)
	if c.Sent > 0 {
		if g.Domains == nil {
			g.Domains = map[string]bool{}
		}
		g.Domains[row.SendingDomain] = true
	}
}

// slotOf returns the start of the report slot holding t: weeks start on
// Monday and months on the first, in UTC.
func slotOf(granularity string, t time.Time) time.Time {
	t = t.UTC()
	switch granularity {
	case GranularityNone:
		return time.Time{}
	case GranularityWeek:
		d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
	case GranularityMonth:
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	return t
}

type cell struct {
	slot time.Time
	key  string
}

// build groups the rows by slot and dimension values, ranks the values
// by the sort metric over the range, sums those past Limit into one other
// row per slot, and pairs each row with the previous period's.
func build(def Definition, sp span, rows, prev []store.DeliveryReportRow, names map[string]string) (Result, error) {
	keyOf := func(row store.DeliveryReportRow) (string, map[string]Value) {
		vals := map[string]Value{}
		parts := make([]string, len(def.Dimensions))
		for i, d := range def.Dimensions {
			v := valueOf(d, row, names)
			vals[d], parts[i] = v, v.Key
		}
		return strings.Join(parts, "\x00"), vals
	}
	var total stats.Group
	byKey := map[string]*stats.Group{}
	dims := map[string]map[string]Value{}
	for _, row := range rows {
		add(&total, row)
		k, v := keyOf(row)
		if byKey[k] == nil {
			byKey[k] = &stats.Group{}
			dims[k] = v
		}
		add(byKey[k], row)
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	rank := func(k string) float64 {
		v := stats.Values(*byKey[k], []string{def.SortBy})[def.SortBy]
		if v == nil {
			return -1
		}
		return *v
	}
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := rank(keys[i]), rank(keys[j])
		if a != b {
			return (a < b) == def.Ascending
		}
		return keys[i] < keys[j]
	})
	kept := map[string]int{}
	for i, k := range keys {
		if i < def.Limit {
			kept[k] = i
		}
	}
	const other = "\x01other"
	cells := map[cell]*stats.Group{}
	place := func(row store.DeliveryReportRow, shift time.Duration, into map[cell]*stats.Group) {
		k, _ := keyOf(row)
		if _, ok := kept[k]; !ok {
			k = other
		}
		c := cell{slotOf(def.Granularity, row.Slot.Time.Add(shift)), k}
		if into[c] == nil {
			into[c] = &stats.Group{}
		}
		add(into[c], row)
	}
	for _, row := range rows {
		place(row, 0, cells)
	}
	if len(cells) > MaxPoints {
		return Result{}, TooLarge{fmt.Sprintf("the report has %d rows, more than %d; use a coarser granularity, a lower limit or a filter", len(cells), MaxPoints)}
	}
	res := Result{Start: sp.from, End: sp.to, Granularity: def.Granularity, Totals: stats.Values(total, def.Metrics)}
	previous := map[cell]*stats.Group{}
	if def.ComparePrevious {
		var before stats.Group
		for _, row := range prev {
			add(&before, row)
			place(row, sp.to.Sub(sp.from), previous)
		}
		res.PreviousTotals = stats.Values(before, def.Metrics)
	}
	order := make([]cell, 0, len(cells))
	for c := range cells {
		order = append(order, c)
	}
	position := func(k string) int {
		if k == other {
			return len(kept)
		}
		return kept[k]
	}
	sort.Slice(order, func(i, j int) bool {
		if !order[i].slot.Equal(order[j].slot) {
			return order[i].slot.Before(order[j].slot)
		}
		return position(order[i].key) < position(order[j].key)
	})
	for _, c := range order {
		row := Row{Time: c.slot, Values: stats.Values(*cells[c], def.Metrics), Other: c.key == other}
		if c.key != other {
			row.Dimensions = dims[c.key]
		}
		if def.ComparePrevious {
			g := previous[c]
			if g == nil {
				g = &stats.Group{}
			}
			row.Previous = stats.Values(*g, def.Metrics)
		}
		res.Rows = append(res.Rows, row)
	}
	if res.Rows == nil {
		res.Rows = []Row{}
	}
	return res, nil
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
