package httpapi

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/stats"
	"github.com/afluem/afluem/internal/store"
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

// rollupFilter is the filters of one metrics request.
type rollupFilter struct {
	mailboxes, domains []string
	none               bool
}

// groups sums the rollups of [from, to) by slots of width slot, mailbox
// provider and sending domain.
func (s Server) groups(ctx context.Context, f rollupFilter, from, to time.Time, slot time.Duration) ([]store.RollupGroupsRow, error) {
	if f.none {
		return nil, nil
	}
	rows, err := store.New(s.pool).RollupGroups(ctx, store.RollupGroupsParams{
		SlotSeconds: slot.Seconds(), RangeFrom: ts(from), RangeTo: ts(to), Mailboxes: f.mailboxes, SendingDomains: f.domains,
	})
	if err != nil {
		return nil, fmt.Errorf("metrics: %w", err)
	}
	return rows, nil
}

// peaks returns the sent count of each 5-minute bucket of [from, to).
func (s Server) peaks(ctx context.Context, f rollupFilter, from, to time.Time) ([]store.RollupBucketSentRow, error) {
	if f.none {
		return nil, nil
	}
	rows, err := store.New(s.pool).RollupBucketSent(ctx, store.RollupBucketSentParams{
		RangeFrom: ts(from), RangeTo: ts(to), Mailboxes: f.mailboxes, SendingDomains: f.domains,
	})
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

func keyLabel(groupBy MetricDimension, id string) DimensionValue {
	if groupBy == MetricDimensionProvider {
		for _, m := range delivery.Mailboxes {
			if m.ID == id {
				return DimensionValue{Id: m.ID, Label: m.Label}
			}
		}
		return otherMailbox
	}
	return DimensionValue{Id: id, Label: id}
}

func keyOf(groupBy MetricDimension, r store.RollupGroupsRow) string {
	if groupBy == MetricDimensionProvider {
		return r.Mailbox
	}
	return r.SendingDomain
}

// GetStatsMetrics computes the metrics of a window or range from the
// 5-minute rollups, counting each event at the time it happened.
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
	f := rollupFilter{mailboxes: []string{}, domains: []string{}, none: nonEmpty(p.Source) || nonEmpty(p.IpPool)}
	if p.Provider != nil {
		f.mailboxes = append(f.mailboxes, *p.Provider...)
	}
	if p.SendingDomain != nil {
		for _, d := range *p.SendingDomain {
			f.domains = append(f.domains, strings.ToLower(d))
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
	case MetricDimensionProvider, MetricDimensionSendingDomain:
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
func (s Server) total(ctx context.Context, f rollupFilter, from, to time.Time) (stats.Group, error) {
	slots, err := s.slots(ctx, f, from, to, to.Sub(from))
	if err != nil {
		return stats.Group{}, err
	}
	return slots[0], nil
}

// slots sums [from, to) per slot of width res, oldest first, each with
// its busiest bucket.
func (s Server) slots(ctx context.Context, f rollupFilter, from, to time.Time, res time.Duration) ([]stats.Group, error) {
	n := int((to.Sub(from) + res - 1) / res)
	out := make([]stats.Group, n)
	for i := range out {
		out[i].HasPeak = true
	}
	rows, err := s.groups(ctx, f, from, to, res)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if i := int(r.Slot.Time.Sub(from) / res); i >= 0 && i < n {
			out[i].Add(r)
		}
	}
	buckets, err := s.peaks(ctx, f, from, to)
	if err != nil {
		return nil, err
	}
	for _, b := range buckets {
		if i := int(b.Bucket.Time.Sub(from) / res); i >= 0 && i < n && b.Sent > out[i].Peak {
			out[i].Peak = b.Sent
		}
	}
	return out, nil
}

func (s Server) timeRows(ctx context.Context, out *GetStatsMetrics200JSONResponse, f rollupFilter, from, to time.Time, res time.Duration, compare bool, names []MetricName) error {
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

// byKey sums the rows of [from, to) per dimension value.
func (s Server) byKey(ctx context.Context, f rollupFilter, groupBy MetricDimension, from, to time.Time) (map[string]*stats.Group, error) {
	rows, err := s.groups(ctx, f, from, to, to.Sub(from))
	if err != nil {
		return nil, err
	}
	out := map[string]*stats.Group{}
	for _, r := range rows {
		k := keyOf(groupBy, r)
		if out[k] == nil {
			out[k] = &stats.Group{}
		}
		out[k].Add(r)
	}
	return out, nil
}

func (s Server) dimensionRows(ctx context.Context, out *GetStatsMetrics200JSONResponse, f rollupFilter, groupBy MetricDimension, from, to time.Time, compare bool, limit, points int, names []MetricName) error {
	groups, err := s.byKey(ctx, f, groupBy, from, to)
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
		if before, err = s.byKey(ctx, f, groupBy, from.Add(-span), from); err != nil {
			return err
		}
	}
	trends := map[string][]*float32{}
	if points > 0 {
		step := to.Sub(from) / time.Duration(points)
		rows, err := s.groups(ctx, f, from, to, step)
		if err != nil {
			return err
		}
		slots := map[string][]stats.Group{}
		for _, k := range top {
			slots[k] = make([]stats.Group, points)
		}
		for _, r := range rows {
			k := keyOf(groupBy, r)
			if i := int(r.Slot.Time.Sub(from) / step); slots[k] != nil && i >= 0 && i < points {
				slots[k][i].Add(r)
			}
		}
		for k, gs := range slots {
			for _, g := range gs {
				trends[k] = append(trends[k], metricValues(g, names[:1])[string(names[0])])
			}
		}
	}
	for _, k := range top {
		key := keyLabel(groupBy, k)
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
