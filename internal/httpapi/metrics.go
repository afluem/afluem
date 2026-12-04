package httpapi

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/reports"
	"github.com/afluem/afluem/internal/stats"
)

func resolutionFor(span time.Duration) time.Duration {
	switch {
	case span <= 2*time.Hour:
		return 5 * time.Minute
	case span <= 36*time.Hour:
		return time.Hour
	}
	return 6 * time.Hour
}

// metricRange resolves the window or the fixed range of a metrics
// request to whole buckets of its resolution.
func metricRange(window *Window, start, end *time.Time, now time.Time) (from, to time.Time, res time.Duration) {
	if start != nil && end != nil {
		res = resolutionFor(end.Sub(*start))
		from = start.UTC().Truncate(res)
		to = end.UTC().Truncate(res)
		if to.Before(end.UTC()) {
			to = to.Add(res)
		}
		return from, to, res
	}
	w := StatsWindowN24h
	if window != nil {
		w = *window
	}
	res = resolutionFor(spanOf[w])
	to = now.UTC().Truncate(res).Add(res)
	return to.Add(-spanOf[w]), to, res
}

// metricQuery is what one metrics request reads: its filters by
// dimension, and whether a metric counts sending domains.
type metricQuery struct {
	filters map[string][]string
	domains bool
}

func (s Server) reports() *reports.Runner {
	return &reports.Runner{Pool: s.pool, Retention: s.reportsRetention(), Now: time.Now}
}

// groups sums [from, to) by slots of width slot, split by dims.
func (s Server) groups(ctx context.Context, q metricQuery, from, to time.Time, slot time.Duration, dims ...string) ([]reports.Sum, error) {
	rows, err := s.reports().Sums(ctx, reports.Query{From: from, To: to, Slot: slot, Dimensions: dims, Filters: q.filters, Domains: q.domains})
	if err != nil {
		return nil, fmt.Errorf("metrics: %w", err)
	}
	return rows, nil
}

func metricValues(g stats.Group, names []MetricName) MetricValues {
	keys := make([]string, len(names))
	for i, n := range names {
		keys[i] = string(n)
	}
	out := MetricValues{}
	for k, v := range stats.Values(g, keys) {
		if v == nil {
			out[k] = nil
			continue
		}
		f := float32(*v)
		out[k] = &f
	}
	return out
}

// GetStatsMetrics computes the metrics of a window or range through the
// reports engine, counting each event at the time it happened.
func (s Server) GetStatsMetrics(ctx context.Context, req GetStatsMetricsRequestObject) (GetStatsMetricsResponseObject, error) {
	p := req.Params
	for _, err := range []error{
		check(len(p.Metrics) >= 1 && len(p.Metrics) <= 32, "metrics must name between 1 and 32 metrics"),
		checkEnums(&p.Metrics, "metrics has an unknown metric"),
		checkWindow(p.Window),
		checkLimit(p.Limit),
		checkRange(p.Window, p.Start, p.End),
		checkEnum(p.GroupBy, "group_by must be time, provider, sending_domain, source or ip_pool"),
		checkEnum(p.Compare, "compare must be none or previous_period"),
		check(p.TrendPoints == nil || (*p.TrendPoints >= 0 && *p.TrendPoints <= 24), "trend_points must be between 0 and 24"),
	} {
		if err != nil {
			return nil, err
		}
	}
	now := time.Now()
	from, to, res := metricRange(p.Window, p.Start, p.End, now)
	span := to.Sub(from)
	compare := p.Compare != nil && *p.Compare == GetStatsMetricsParamsComparePreviousPeriod
	groupBy := MetricDimensionTime
	if p.GroupBy != nil {
		groupBy = *p.GroupBy
	}
	f := metricQuery{filters: map[string][]string{}, domains: slices.Contains(p.Metrics, MetricNameSendingDomains)}
	for dim, values := range map[string]*[]string{
		reports.DimensionProvider: p.Provider, reports.DimensionDomain: p.SendingDomain,
		reports.DimensionSource: p.Source, reports.DimensionPool: p.IpPool,
	} {
		if nonEmpty(values) {
			f.filters[dim] = *values
		}
	}

	out := GetStatsMetrics200JSONResponse{
		Start: from, End: to, ResolutionSeconds: int(res.Seconds()),
		CompleteUntil: now.UTC().Truncate(res), Rows: []MetricRow{},
	}
	total, err := s.total(ctx, f, from, to)
	if err != nil {
		return nil, err
	}
	out.Totals = metricValues(total, p.Metrics)
	if compare {
		prev, err := s.total(ctx, f, from.Add(-span), from)
		if err != nil {
			return nil, err
		}
		v := metricValues(prev, p.Metrics)
		out.Previous = &v
	}

	switch groupBy {
	case MetricDimensionTime:
		if err := s.timeRows(ctx, &out, f, from, to, res, compare, p.Metrics); err != nil {
			return nil, err
		}
	case MetricDimensionProvider, MetricDimensionSendingDomain, MetricDimensionSource, MetricDimensionIpPool:
		limit, points := 10, 0
		if p.Limit != nil {
			limit = *p.Limit
		}
		if p.TrendPoints != nil {
			points = *p.TrendPoints
		}
		if err := s.dimensionRows(ctx, &out, f, groupBy, from, to, compare, limit, points, p.Metrics); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// total sums [from, to) with its busiest bucket.
func (s Server) total(ctx context.Context, f metricQuery, from, to time.Time) (stats.Group, error) {
	slots, err := s.slots(ctx, f, from, to, to.Sub(from))
	if err != nil {
		return stats.Group{}, err
	}
	return slots[0], nil
}

// slots sums [from, to) per slot of width res, oldest first, each with
// its busiest bucket.
func (s Server) slots(ctx context.Context, f metricQuery, from, to time.Time, res time.Duration) ([]stats.Group, error) {
	n := int((to.Sub(from) + res - 1) / res)
	out := make([]stats.Group, n)
	rows, err := s.groups(ctx, f, from, to, res)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if i := int(r.Slot.Sub(from) / res); i >= 0 && i < n {
			out[i].Merge(r.Group)
		}
	}
	for i := range out {
		out[i].HasPeak = true
	}
	buckets, err := s.reports().Peaks(ctx, from, to, f.filters)
	if err != nil {
		return nil, fmt.Errorf("metrics: %w", err)
	}
	for _, b := range buckets {
		if i := int(b.Bucket.Sub(from) / res); i >= 0 && i < n && b.Sent > out[i].Peak {
			out[i].Peak = b.Sent
		}
	}
	return out, nil
}

func (s Server) timeRows(ctx context.Context, out *GetStatsMetrics200JSONResponse, f metricQuery, from, to time.Time, res time.Duration, compare bool, names []MetricName) error {
	now, err := s.slots(ctx, f, from, to, res)
	if err != nil {
		return err
	}
	var before []stats.Group
	if compare {
		span := to.Sub(from)
		if before, err = s.slots(ctx, f, from.Add(-span), from, res); err != nil {
			return err
		}
	}
	current := time.Now()
	for i, g := range now {
		start := from.Add(time.Duration(i) * res)
		complete := !start.Add(res).After(current)
		row := MetricRow{Start: &start, Complete: &complete, Values: metricValues(g, names)}
		if compare {
			v := metricValues(before[i], names)
			row.Previous = &v
		}
		out.Rows = append(out.Rows, row)
	}
	return nil
}

// byKey sums the rows of [from, to) per value of dim, with each value.
func (s Server) byKey(ctx context.Context, f metricQuery, dim string, from, to time.Time) (map[string]*stats.Group, map[string]reports.Value, error) {
	rows, err := s.groups(ctx, f, from, to, to.Sub(from), dim)
	if err != nil {
		return nil, nil, err
	}
	names, err := s.reports().Names(ctx, rows)
	if err != nil {
		return nil, nil, fmt.Errorf("metrics: %w", err)
	}
	out, values := map[string]*stats.Group{}, map[string]reports.Value{}
	for _, r := range rows {
		v := names.Value(dim, r.Key)
		if out[v.Key] == nil {
			out[v.Key] = &stats.Group{}
			values[v.Key] = v
		}
		out[v.Key].Merge(r.Group)
	}
	return out, values, nil
}

func (s Server) dimensionRows(ctx context.Context, out *GetStatsMetrics200JSONResponse, f metricQuery, groupBy MetricDimension, from, to time.Time, compare bool, limit, points int, names []MetricName) error {
	dim := string(groupBy)
	groups, values, err := s.byKey(ctx, f, dim, from, to)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(groups))
	for k, g := range groups {
		if g.Sent > 0 {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		if groups[a].Sent != groups[b].Sent {
			if groups[a].Sent > groups[b].Sent {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	top, rest := keys[:min(limit, len(keys))], keys[min(limit, len(keys)):]
	var before map[string]*stats.Group
	if compare {
		span := to.Sub(from)
		if before, _, err = s.byKey(ctx, f, dim, from.Add(-span), from); err != nil {
			return err
		}
	}
	trends := map[string][]*float32{}
	if points > 0 {
		step := to.Sub(from) / time.Duration(points)
		rows, err := s.groups(ctx, f, from, to, step, dim)
		if err != nil {
			return err
		}
		slots := map[string][]stats.Group{}
		for _, k := range top {
			slots[k] = make([]stats.Group, points)
		}
		var none reports.Names
		for _, r := range rows {
			k := none.Value(dim, r.Key).Key
			if i := int(r.Slot.Sub(from) / step); slots[k] != nil && i >= 0 && i < points {
				slots[k][i].Merge(r.Group)
			}
		}
		for k, gs := range slots {
			for _, g := range gs {
				trends[k] = append(trends[k], metricValues(g, names[:1])[string(names[0])])
			}
		}
	}
	for _, k := range top {
		v := values[k]
		key := DimensionValue{Id: v.Key, Label: v.Label}
		row := MetricRow{Key: &key, Values: metricValues(*groups[k], names)}
		if compare {
			prev := stats.Group{}
			if g := before[k]; g != nil {
				prev = *g
			}
			v := metricValues(prev, names)
			row.Previous = &v
		}
		if t, ok := trends[k]; ok {
			row.Trend = &t
		}
		out.Rows = append(out.Rows, row)
	}
	if len(rest) > 0 {
		var other stats.Group
		for _, k := range rest {
			other.Merge(*groups[k])
		}
		v := metricValues(other, names)
		out.Other = &v
	}
	return nil
}
