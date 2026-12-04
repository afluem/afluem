// Package stats turns rollup sums into the delivery metrics of the API:
// counts, rates, latency bins and percentiles, by event time.
package stats

import (
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

// Group is the sum of the rollup rows of one total, time slot or
// dimension value.
type Group struct {
	rollups.Counts
	// Domains are the sending domains that sent in the group.
	Domains map[string]bool
	// Peak is the most messages sent in one 5-minute bucket of the group,
	// when known.
	Peak    int64
	HasPeak bool
}

// Add adds one row of RollupGroups to g.
func (g *Group) Add(r store.RollupGroupsRow) {
	g.Counts.Add(rollups.Counts{
		Sent: r.Sent, Delivered: r.Delivered, Deferred: r.Deferred, Returned: r.Returned, Complained: r.Complained,
		ReturnedRecipient: r.ReturnedRecipient, ReturnedPolicy: r.ReturnedPolicy, ReturnedExpired: r.ReturnedExpired,
		SuppressionsAdded: r.SuppressionsAdded,
		Latency:           [rollups.Bins]int64{r.Lat0, r.Lat1, r.Lat2, r.Lat3, r.Lat4, r.Lat5, r.Lat6, r.Lat7, r.Lat8, r.Lat9, r.Lat10, r.Lat11},
		DeliveredTLS:      r.DeliveredTls,
		Attempts:          [4]int64{r.Attempts1, r.Attempts2, r.Attempts35, r.Attempts6Plus},
	})
	if r.Sent > 0 {
		if g.Domains == nil {
			g.Domains = map[string]bool{}
		}
		g.Domains[r.SendingDomain] = true
	}
}

// Merge adds o to g; the peak of the result is unknown.
func (g *Group) Merge(o Group) {
	g.Counts.Add(o.Counts)
	for d := range o.Domains {
		if g.Domains == nil {
			g.Domains = map[string]bool{}
		}
		g.Domains[d] = true
	}
	g.HasPeak = false
}

// edges are the lower bounds of the latency bins, in seconds.
var edges = func() []float64 {
	out := []float64{0}
	for _, b := range rollups.LatencyBounds {
		out = append(out, b.Seconds())
	}
	return out
}()

// Percentile returns the p-quantile of the latencies in h, interpolated
// linearly within its bin; the open last bin answers its lower bound.
// ok is false without latencies.
func Percentile(h [rollups.Bins]int64, p float64) (seconds float64, ok bool) {
	var n int64
	for _, c := range h {
		n += c
	}
	if n == 0 {
		return 0, false
	}
	rank := p * float64(n)
	var below int64
	for i, c := range h {
		if c > 0 && float64(below+c) >= rank {
			if i == rollups.Bins-1 {
				return edges[i], true
			}
			lo, hi := edges[i], edges[i+1]
			return lo + (hi-lo)*(rank-float64(below))/float64(c), true
		}
		below += c
	}
	return edges[rollups.Bins-1], true
}

func count(n int64) *float64 {
	f := float64(n)
	return &f
}

func ratio(n, d int64) *float64 {
	if d == 0 {
		return nil
	}
	f := float64(n) / float64(d)
	return &f
}

func sum(h [rollups.Bins]int64, from, to int) int64 {
	var n int64
	for _, c := range h[from:to] {
		n += c
	}
	return n
}

func sum4(a [4]int64) int64 { return a[0] + a[1] + a[2] + a[3] }

// Values returns the named metrics of g; a name it does not know, or a
// metric the rollups do not carry, is null.
//
// Counts are events by the time they happened: deferred and
// deferral_attempts both count deferral events. Rates divide by sent in
// the same range, so a rate can exceed 1 when its events concern mail
// sent before the range. peak_per_minute is the busiest 5-minute
// bucket's sent divided by 5. Attempts, first-attempt delivery and TLS
// count the deliveries whose attempt is known, those of the instance's
// own MTA, and their rates divide by those; they are null when the
// group delivered only mail whose attempt is unknown. sources is null:
// the rollups do not count distinct sources.
func Values(g Group, names []string) map[string]*float64 {
	c := g.Counts
	h := c.Latency
	timed := sum(h, 0, rollups.Bins)
	latencyBin := func(from, to int) *float64 {
		if timed == 0 && c.Delivered > 0 {
			return nil
		}
		return count(sum(h, from, to))
	}
	percentile := func(p float64) *float64 {
		v, ok := Percentile(h, p)
		if !ok {
			return nil
		}
		return &v
	}
	known := sum4(c.Attempts)
	attempts := func(n int64) *float64 {
		if known == 0 && c.Delivered > 0 {
			return nil
		}
		return count(n)
	}
	var peak *float64
	if g.HasPeak {
		v := float64(g.Peak) / 5
		peak = &v
	}
	all := map[string]*float64{
		"sent":                    count(c.Sent),
		"delivered":               count(c.Delivered),
		"deferred":                count(c.Deferred),
		"returned":                count(c.Returned),
		"delivered_rate":          ratio(c.Delivered, c.Sent),
		"deferred_rate":           ratio(c.Deferred, c.Sent),
		"returned_rate":           ratio(c.Returned, c.Sent),
		"latency_p50":             percentile(0.5),
		"latency_p95":             percentile(0.95),
		"deferral_attempts":       count(c.Deferred),
		"returned_recipient":      count(c.ReturnedRecipient),
		"returned_policy":         count(c.ReturnedPolicy),
		"returned_expired":        count(c.ReturnedExpired),
		"suppressions_added":      count(c.SuppressionsAdded),
		"latency_under_1s":        latencyBin(0, 1),
		"latency_1s_5s":           latencyBin(1, 3),
		"latency_5s_30s":          latencyBin(3, 5),
		"latency_30s_5m":          latencyBin(5, 8),
		"latency_over_5m":         latencyBin(8, rollups.Bins),
		"sending_domains":         count(int64(len(g.Domains))),
		"delivered_first_attempt": attempts(c.Attempts[0]),
		"first_attempt_rate":      ratio(c.Attempts[0], known),
		"delivered_tls":           attempts(c.DeliveredTLS),
		"tls_rate":                ratio(c.DeliveredTLS, known),
		"attempts_1":              attempts(c.Attempts[0]),
		"attempts_2":              attempts(c.Attempts[1]),
		"attempts_3_5":            attempts(c.Attempts[2]),
		"attempts_6_plus":         attempts(c.Attempts[3]),
		"peak_per_minute":         peak,
	}
	out := make(map[string]*float64, len(names))
	for _, n := range names {
		out[n] = all[n]
	}
	return out
}
