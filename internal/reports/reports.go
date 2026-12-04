package reports

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/rollups"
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
		return Result{}, invalid("dataset must be one of %s", names())
	}
	if err := validate(ds, &def); err != nil {
		return Result{}, err
	}
	now := r.Now().UTC()
	sp, err := r.span(ds, def, now)
	if err != nil {
		return Result{}, err
	}
	if err := r.checkPools(ctx, def.Filters[DimensionPool]); err != nil {
		return Result{}, err
	}
	query := func(sp span) ([]Sum, error) {
		return r.sums(ctx, ds.Name, Query{
			From: sp.from, To: sp.to, Slot: sp.slot, Dimensions: def.Dimensions, Filters: def.Filters,
			Domains: slices.Contains(def.Metrics, "sending_domains"),
		})
	}
	var prev []Sum
	sums, err := query(sp)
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
		if prev, err = query(before); err != nil {
			return Result{}, err
		}
	}
	names, err := r.Names(ctx, sums, prev)
	if err != nil {
		return Result{}, err
	}
	return build(ds.Name, def, sp, sums, prev, names)
}

// Validate checks def against the catalog without reading the counters,
// as a saved report is checked.
func Validate(def Definition) error {
	ds, ok := dataset(def.Dataset)
	if !ok {
		return invalid("dataset must be one of %s", names())
	}
	return validate(ds, &def)
}

func names() string {
	var out []string
	for _, d := range Catalog() {
		out = append(out, d.Name)
	}
	return strings.Join(out, ", ")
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
func (r *Runner) span(ds Dataset, def Definition, now time.Time) (span, error) {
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
		unit = max(unit, ds.slot)
	}
	if unit < ds.slot {
		return span{}, invalid("dataset %s counts by %s; use %s or a coarser granularity", ds.Name, ds.every, ds.every)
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

// checkPools refuses a pool name that does not exist.
func (r *Runner) checkPools(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return nil
	}
	pools, err := store.New(r.Pool).ReportPoolNames(ctx)
	if err != nil {
		return fmt.Errorf("reports: pools: %w", err)
	}
	for _, n := range names {
		if !slices.ContainsFunc(pools, func(p store.ReportPoolNamesRow) bool { return p.Name == n }) {
			return invalid("ip_pool %q does not exist", n)
		}
	}
	return nil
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
func build(ds string, def Definition, sp span, rows, prev []Sum, names Names) (Result, error) {
	keyOf := func(row Sum) (string, map[string]Value) {
		vals := map[string]Value{}
		parts := make([]string, len(def.Dimensions))
		for i, d := range def.Dimensions {
			v := names.Value(d, row.Key)
			vals[d], parts[i] = v, v.Key
		}
		return strings.Join(parts, "\x00"), vals
	}
	var total acc
	byKey := map[string]*acc{}
	dims := map[string]map[string]Value{}
	for _, row := range rows {
		total.add(row)
		k, v := keyOf(row)
		if byKey[k] == nil {
			byKey[k] = &acc{}
			dims[k] = v
		}
		byKey[k].add(row)
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	rank := func(k string) float64 {
		v := values(ds, *byKey[k], []string{def.SortBy})[def.SortBy]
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
	cells := map[cell]*acc{}
	place := func(row Sum, shift time.Duration, into map[cell]*acc) {
		k, _ := keyOf(row)
		if _, ok := kept[k]; !ok {
			k = other
		}
		c := cell{slotOf(def.Granularity, row.Slot.Add(shift)), k}
		if into[c] == nil {
			into[c] = &acc{}
		}
		into[c].add(row)
	}
	for _, row := range rows {
		place(row, 0, cells)
	}
	if len(cells) > MaxPoints {
		return Result{}, TooLarge{fmt.Sprintf("the report has %d rows, more than %d; use a coarser granularity, a lower limit or a filter", len(cells), MaxPoints)}
	}
	res := Result{Start: sp.from, End: sp.to, Granularity: def.Granularity, Totals: values(ds, total, def.Metrics)}
	previous := map[cell]*acc{}
	if def.ComparePrevious {
		var before acc
		for _, row := range prev {
			before.add(row)
			place(row, sp.to.Sub(sp.from), previous)
		}
		res.PreviousTotals = values(ds, before, def.Metrics)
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
		row := Row{Time: c.slot, Values: values(ds, *cells[c], def.Metrics), Other: c.key == other}
		if c.key != other {
			row.Dimensions = dims[c.key]
		}
		if def.ComparePrevious {
			g := previous[c]
			if g == nil {
				g = &acc{}
			}
			row.Previous = values(ds, *g, def.Metrics)
		}
		res.Rows = append(res.Rows, row)
	}
	if res.Rows == nil {
		res.Rows = []Row{}
	}
	return res, nil
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
