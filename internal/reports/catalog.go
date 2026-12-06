// Package reports runs custom reports: a dataset's metrics over a range,
// split by up to two dimensions and by time, read from the rollups with
// static queries and grouped in Go.
package reports

import "time"

// Unit is how a metric's values read.
type Unit string

// Units of the metrics.
const (
	UnitCount   Unit = "count"
	UnitRatio   Unit = "ratio"
	UnitSeconds Unit = "seconds"
)

// Better is the direction in which a metric improves; BetterNone has none.
type Better string

// Directions of a metric.
const (
	BetterNone   Better = ""
	BetterHigher Better = "higher"
	BetterLower  Better = "lower"
)

// Groups of the metrics, in the order a picker lists them.
const (
	GroupVolume   = "Volume"
	GroupRates    = "Rates"
	GroupLatency  = "Time to deliver"
	GroupAttempts = "Attempts"
	GroupReturned = "Returned by cause"
)

// Field is a dimension or a metric of a dataset. Unit, Group and Better
// are set on metrics only.
type Field struct {
	Name        string
	Label       string
	Description string
	Unit        Unit
	Group       string
	Better      Better
}

func dimension(name, label, description string) Field {
	return Field{Name: name, Label: label, Description: description}
}

func metric(name, label, group string, unit Unit, better Better, description string) Field {
	return Field{Name: name, Label: label, Description: description, Unit: unit, Group: group, Better: better}
}

// Dataset is what one report reads: its dimensions and metrics.
type Dataset struct {
	Name        string
	Label       string
	Description string
	Dimensions  []Field
	Metrics     []Field
	// slot is the shortest slot the dataset counts by; zero is 5 minutes.
	slot time.Duration
	// every names that slot in errors.
	every string
}

// Deliveries is the dataset of the delivery counters.
const Deliveries = "deliveries"

// Granularities of the time split; GranularityNone sums the range.
const (
	GranularityNone   = ""
	Granularity5m     = "5m"
	GranularityHour   = "hour"
	GranularityDay    = "day"
	GranularityWeek   = "week"
	GranularityMonth  = "month"
	DimensionProvider = "provider"
	DimensionDomain   = "sending_domain"
	DimensionSource   = "source"
	DimensionPool     = "ip_pool"
)

// Catalog lists the datasets a report can read.
func Catalog() []Dataset {
	return []Dataset{{
		Name:  Deliveries,
		Label: "Deliveries",
		Description: "Delivery events of every message, counted at the time each happened: " +
			"acceptances, deliveries, deferrals, returns and complaints, with latency, attempts and TLS.",
		Dimensions: []Field{
			dimension(DimensionProvider, "Provider", "Mailbox provider of the recipient, such as gmail; other for every domain not known."),
			dimension(DimensionDomain, "Sending domain", "Domain the message was sent from."),
			dimension(DimensionSource, "Source", "API key, test send or account email that handed the message in; empty for mail Afluem did not queue."),
			dimension(DimensionPool, "IP pool", "IP pool the message was sent from; empty for mail Afluem did not queue."),
		},
		Metrics: deliveryMetrics,
	}, replyDataset, ipDataset, dmarcDataset, tlsDataset, requestDataset}
}

// Granularities lists the time splits the dataset takes, finest first.
func (d Dataset) Granularities() []string {
	all := []string{Granularity5m, GranularityHour, GranularityDay, GranularityWeek, GranularityMonth}
	switch {
	case d.slot >= 24*time.Hour:
		return all[2:]
	case d.slot >= time.Hour:
		return all[1:]
	}
	return all
}

var deliveryMetrics = []Field{
	metric("sent", "Sent", GroupVolume, UnitCount, BetterNone, "Messages accepted for delivery."),
	metric("delivered", "Delivered", GroupVolume, UnitCount, BetterNone, "Deliveries."),
	metric("deferred", "Deferred", GroupVolume, UnitCount, BetterLower, "Deferrals."),
	metric("returned", "Returned", GroupVolume, UnitCount, BetterLower, "Messages returned: bounced or rejected."),
	metric("delivered_rate", "Delivered rate", GroupRates, UnitRatio, BetterHigher, "Deliveries divided by sent in the same range."),
	metric("deferred_rate", "Deferred rate", GroupRates, UnitRatio, BetterLower, "Deferrals divided by sent in the same range."),
	metric("returned_rate", "Returned rate", GroupRates, UnitRatio, BetterLower, "Returns divided by sent in the same range."),
	metric("delivered_first_attempt", "Delivered on first attempt", GroupAttempts, UnitCount, BetterNone, "Deliveries at the first attempt, among those whose attempt is known."),
	metric("first_attempt_rate", "First attempt rate", GroupRates, UnitRatio, BetterHigher, "Deliveries at the first attempt divided by the deliveries whose attempt is known."),
	metric("delivered_tls", "Delivered over TLS", GroupVolume, UnitCount, BetterNone, "Deliveries over TLS, among those whose attempt is known."),
	metric("tls_rate", "TLS rate", GroupRates, UnitRatio, BetterHigher, "Deliveries over TLS divided by the deliveries whose attempt is known."),
	metric("latency_p50", "Time to deliver, p50", GroupLatency, UnitSeconds, BetterLower, "Median time from acceptance to delivery."),
	metric("latency_p95", "Time to deliver, p95", GroupLatency, UnitSeconds, BetterLower, "95th percentile of the time from acceptance to delivery."),
	metric("deferral_attempts", "Deferral attempts", GroupAttempts, UnitCount, BetterLower, "Attempts answered with a 4xx reply."),
	metric("returned_recipient", "Returned, recipient", GroupReturned, UnitCount, BetterLower, "Returns caused by the recipient: unknown, disabled or full."),
	metric("returned_policy", "Returned, policy", GroupReturned, UnitCount, BetterLower, "Returns caused by policy, authentication, security, rate or content."),
	metric("returned_expired", "Returned, expired", GroupReturned, UnitCount, BetterLower, "Returns after the queue lifetime ran out."),
	metric("suppressions_added", "Suppressions added", GroupVolume, UnitCount, BetterLower, "Recipients the returns and complaints added to the suppression list."),
	metric("attempts_1", "Delivered in 1 attempt", GroupAttempts, UnitCount, BetterNone, "Deliveries at the first attempt."),
	metric("attempts_2", "Delivered in 2 attempts", GroupAttempts, UnitCount, BetterNone, "Deliveries at the second attempt."),
	metric("attempts_3_5", "Delivered in 3 to 5 attempts", GroupAttempts, UnitCount, BetterNone, "Deliveries at the third to fifth attempt."),
	metric("attempts_6_plus", "Delivered in 6 or more attempts", GroupAttempts, UnitCount, BetterLower, "Deliveries at the sixth attempt or later."),
	metric("latency_under_1s", "Delivered under 1 s", GroupLatency, UnitCount, BetterNone, "Deliveries within 1 second of acceptance."),
	metric("latency_1s_5s", "Delivered in 1 to 5 s", GroupLatency, UnitCount, BetterNone, "Deliveries between 1 and 5 seconds after acceptance."),
	metric("latency_5s_30s", "Delivered in 5 to 30 s", GroupLatency, UnitCount, BetterNone, "Deliveries between 5 and 30 seconds after acceptance."),
	metric("latency_30s_5m", "Delivered in 30 s to 5 m", GroupLatency, UnitCount, BetterNone, "Deliveries between 30 seconds and 5 minutes after acceptance."),
	metric("latency_over_5m", "Delivered after 5 m", GroupLatency, UnitCount, BetterLower, "Deliveries more than 5 minutes after acceptance."),
	metric("sending_domains", "Sending domains", GroupVolume, UnitCount, BetterNone, "Sending domains that sent."),
}

func dataset(name string) (Dataset, bool) {
	for _, d := range Catalog() {
		if d.Name == name {
			return d, true
		}
	}
	return Dataset{}, false
}

func has(fields []Field, name string) bool {
	for _, f := range fields {
		if f.Name == name {
			return true
		}
	}
	return false
}
