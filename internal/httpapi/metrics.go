package httpapi

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/delivery"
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

var (
	recipientCauses = []string{"recipient_unknown", "domain_unknown", "mailbox_disabled", "mailbox_full"}
	policyCauses    = []string{"policy", "sender_authentication", "transport_security", "rate_limited", "content"}
)

// metricScope is what every query of one metrics request shares.
type metricScope struct {
	byMailbox bool
	domains   []string
	other     bool
	sending   []string
	none      bool
}

func (s Server) metricGroups(ctx context.Context, sc metricScope, from, to time.Time, slot time.Duration, kind string, collapse bool, exclude []string) ([]store.MetricGroupsRow, error) {
	if sc.none {
		return nil, nil
	}
	var ids, domains []string
	for _, m := range delivery.Mailboxes {
		for _, d := range m.Domains {
			ids, domains = append(ids, m.ID), append(domains, d)
		}
	}
	rows, err := store.New(s.pool).MetricGroups(ctx, store.MetricGroupsParams{
		DeliveredStates: statesOf[MessageStatusDelivered], DeferredStates: statesOf[MessageStatusDeferred], ReturnedStates: statesOf[MessageStatusReturned],
		RecipientCauses: recipientCauses, PolicyCauses: policyCauses,
		Kind: kind, MailboxIds: ids, MailboxDomains: domains,
		RangeFrom: ts(from), RangeTo: ts(to),
		ByMailbox: sc.byMailbox, FilterDomains: sc.domains, OtherMailbox: sc.other,
		Collapse: collapse, SlotSeconds: slot.Seconds(), SendingDomains: sc.sending, ExcludeKeys: append([]string{}, exclude...),
	})
	if err != nil {
		return nil, fmt.Errorf("metrics: %w", err)
	}
	return rows, nil
}

func number(n int64) *float32 {
	f := float32(n)
	return &f
}

func ratio(n, d int64) *float32 {
	if d == 0 {
		return nil
	}
	f := float32(float64(n) / float64(d))
	return &f
}

// measure computes the requested metrics of one group. A metric the
// messages do not carry is null: TLS always, attempts for messages read
// from a provider, latency without a delivered event, sources until sends
// record them.
func measure(r store.MetricGroupsRow, names []MetricName) MetricValues {
	attempts := func(n int64) *float32 {
		if r.WithAttempts == 0 {
			return nil
		}
		return number(n)
	}
	latency := func(n int64) *float32 {
		if r.WithLatency == 0 && r.Delivered > 0 {
			return nil
		}
		return number(n)
	}
	percentile := func(v float64) *float32 {
		if r.WithLatency == 0 {
			return nil
		}
		f := float32(v)
		return &f
	}
	all := map[MetricName]*float32{
		"sent":                    number(r.Sent),
		"delivered":               number(r.Delivered),
		"deferred":                number(r.Deferred),
		"returned":                number(r.Returned),
		"delivered_rate":          ratio(r.Delivered, r.Sent),
		"deferred_rate":           ratio(r.Deferred, r.Sent),
		"returned_rate":           ratio(r.Returned, r.Sent),
		"delivered_first_attempt": attempts(r.Attempts1),
		"first_attempt_rate":      ratio(r.Attempts1, r.WithAttempts),
		"latency_p50":             percentile(r.LatencyP50),
		"latency_p95":             percentile(r.LatencyP95),
		"deferral_attempts":       number(r.DeferralAttempts),
		"returned_recipient":      number(r.ReturnedRecipient),
		"returned_policy":         number(r.ReturnedPolicy),
		"returned_expired":        number(r.ReturnedExpired),
		"suppressions_added":      number(r.SuppressionsAdded),
		"attempts_1":              attempts(r.Attempts1),
		"attempts_2":              attempts(r.Attempts2),
		"attempts_3_5":            attempts(r.Attempts35),
		"attempts_6_plus":         attempts(r.Attempts6Plus),
		"latency_under_1s":        latency(r.LatencyUnder1s),
		"latency_1s_5s":           latency(r.Latency1s5s),
		"latency_5s_30s":          latency(r.Latency5s30s),
		"latency_30s_5m":          latency(r.Latency30s5m),
		"latency_over_5m":         latency(r.LatencyOver5m),
		"sending_domains":         number(r.SendingDomains),
		"peak_per_minute":         number(r.PeakPerMinute),
	}
	out := MetricValues{}
	for _, n := range names {
		out[string(n)] = all[n]
	}
	return out
}

func only(rows []store.MetricGroupsRow) store.MetricGroupsRow {
	if len(rows) == 0 {
		return store.MetricGroupsRow{}
	}
	return rows[0]
}

func keyLabel(kind, id string) DimensionValue {
	if kind == string(MetricDimensionProvider) {
		for _, m := range delivery.Mailboxes {
			if m.ID == id {
				return DimensionValue{Id: m.ID, Label: m.Label}
			}
		}
		return otherMailbox
	}
	return DimensionValue{Id: id, Label: id}
}

// GetStatsMetrics computes the metrics of the messages created in a
// window or range from the stored messages and their events.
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
	sc := metricScope{domains: []string{}, sending: []string{}}
	if p.Provider != nil && len(*p.Provider) > 0 {
		sc.byMailbox = true
		for _, id := range *p.Provider {
			if id == otherMailbox.Id {
				sc.other = true
			}
			for _, m := range delivery.Mailboxes {
				if m.ID == id {
					sc.domains = append(sc.domains, m.Domains...)
				}
			}
		}
	}
	if p.SendingDomain != nil {
		for _, d := range *p.SendingDomain {
			sc.sending = append(sc.sending, strings.ToLower(d))
		}
	}
	sc.none = nonEmpty(p.Source) || nonEmpty(p.IpPool)

	out := GetStatsMetrics200JSONResponse{
		Start: from, End: to, ResolutionSeconds: int(res.Seconds()),
		CompleteUntil: now.UTC().Truncate(res), Rows: []MetricRow{},
	}
	totals, err := s.metricGroups(ctx, sc, from, to, span, "", false, nil)
	if err != nil {
		return nil, err
	}
	out.Totals = measure(only(totals), p.Metrics)
	if compare {
		prev, err := s.metricGroups(ctx, sc, from.Add(-span), from, span, "", false, nil)
		if err != nil {
			return nil, err
		}
		v := measure(only(prev), p.Metrics)
		out.Previous = &v
	}

	switch groupBy {
	case MetricDimensionTime:
		if err := s.timeRows(ctx, &out, sc, from, to, res, compare, p.Metrics); err != nil {
			return nil, err
		}
	case MetricDimensionProvider, MetricDimensionSendingDomain:
		limit := 10
		if p.Limit != nil {
			limit = *p.Limit
		}
		points := 0
		if p.TrendPoints != nil {
			points = *p.TrendPoints
		}
		if err := s.dimensionRows(ctx, &out, sc, string(groupBy), from, to, compare, limit, points, p.Metrics); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s Server) timeRows(ctx context.Context, out *GetStatsMetrics200JSONResponse, sc metricScope, from, to time.Time, res time.Duration, compare bool, names []MetricName) error {
	now, err := s.metricGroups(ctx, sc, from, to, res, "", false, nil)
	if err != nil {
		return err
	}
	bySlot := map[int32]store.MetricGroupsRow{}
	for _, r := range now {
		bySlot[r.Slot] = r
	}
	before := map[int32]store.MetricGroupsRow{}
	if compare {
		span := to.Sub(from)
		prev, err := s.metricGroups(ctx, sc, from.Add(-span), from, res, "", false, nil)
		if err != nil {
			return err
		}
		for _, r := range prev {
			before[r.Slot] = r
		}
	}
	current := time.Now()
	for slot := int32(0); from.Add(time.Duration(slot) * res).Before(to); slot++ {
		start := from.Add(time.Duration(slot) * res)
		complete := !start.Add(res).After(current)
		row := MetricRow{Start: &start, Complete: &complete, Values: measure(bySlot[slot], names)}
		if compare {
			v := measure(before[slot], names)
			row.Previous = &v
		}
		out.Rows = append(out.Rows, row)
	}
	return nil
}

func (s Server) dimensionRows(ctx context.Context, out *GetStatsMetrics200JSONResponse, sc metricScope, kind string, from, to time.Time, compare bool, limit, points int, names []MetricName) error {
	span := to.Sub(from)
	groups, err := s.metricGroups(ctx, sc, from, to, span, kind, false, nil)
	if err != nil {
		return err
	}
	slices.SortStableFunc(groups, func(a, b store.MetricGroupsRow) int {
		if a.Sent != b.Sent {
			return int(b.Sent - a.Sent)
		}
		if a.Key < b.Key {
			return -1
		}
		return 1
	})
	top := groups[:min(limit, len(groups))]
	keys := make([]string, 0, len(top))
	for _, g := range top {
		keys = append(keys, g.Key)
	}
	before := map[string]store.MetricGroupsRow{}
	if compare {
		prev, err := s.metricGroups(ctx, sc, from.Add(-span), from, span, kind, false, nil)
		if err != nil {
			return err
		}
		for _, r := range prev {
			before[r.Key] = r
		}
	}
	trends := map[string][]*float32{}
	if points > 0 {
		step := span / time.Duration(points)
		rows, err := s.metricGroups(ctx, sc, from, to, step, kind, false, nil)
		if err != nil {
			return err
		}
		for _, k := range keys {
			trends[k] = make([]*float32, points)
			for i := range trends[k] {
				trends[k][i] = measure(store.MetricGroupsRow{}, names[:1])[string(names[0])]
			}
		}
		for _, r := range rows {
			if t, ok := trends[r.Key]; ok && int(r.Slot) < points {
				t[r.Slot] = measure(r, names[:1])[string(names[0])]
			}
		}
	}
	for _, g := range top {
		key := keyLabel(kind, g.Key)
		row := MetricRow{Key: &key, Values: measure(g, names)}
		if compare {
			v := measure(before[g.Key], names)
			row.Previous = &v
		}
		if t, ok := trends[g.Key]; ok {
			row.Trend = &t
		}
		out.Rows = append(out.Rows, row)
	}
	if len(groups) > limit {
		rest, err := s.metricGroups(ctx, sc, from, to, span, kind, true, keys)
		if err != nil {
			return err
		}
		v := measure(only(rest), names)
		out.Other = &v
	}
	return nil
}
