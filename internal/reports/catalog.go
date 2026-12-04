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

// Field is a dimension or a metric of a dataset.
type Field struct {
	Name        string
	Description string
	Unit        Unit
}

// Dataset is what one report reads: its dimensions and metrics.
type Dataset struct {
	Name        string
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
		Name: Deliveries,
		Description: "Delivery events of every message, counted at the time each happened: " +
			"acceptances, deliveries, deferrals, returns and complaints, with latency, attempts and TLS.",
		Dimensions: []Field{
			{Name: DimensionProvider, Description: "Mailbox provider of the recipient, such as gmail; other for every domain not known."},
			{Name: DimensionDomain, Description: "Domain the message was sent from."},
			{Name: DimensionSource, Description: "API key or SMTP credential that handed the message in; empty for mail Afluem did not queue."},
			{Name: DimensionPool, Description: "IP pool the message was sent from; empty for mail Afluem did not queue."},
		},
		Metrics: deliveryMetrics,
	}, replyDataset, ipDataset, dmarcDataset, tlsDataset}
}

var deliveryMetrics = []Field{
	{"sent", "Messages accepted for delivery.", UnitCount},
	{"delivered", "Deliveries.", UnitCount},
	{"deferred", "Deferrals.", UnitCount},
	{"returned", "Messages returned: bounced or rejected.", UnitCount},
	{"delivered_rate", "Deliveries divided by sent in the same range.", UnitRatio},
	{"deferred_rate", "Deferrals divided by sent in the same range.", UnitRatio},
	{"returned_rate", "Returns divided by sent in the same range.", UnitRatio},
	{"delivered_first_attempt", "Deliveries at the first attempt, among those whose attempt is known.", UnitCount},
	{"first_attempt_rate", "Deliveries at the first attempt divided by the deliveries whose attempt is known.", UnitRatio},
	{"delivered_tls", "Deliveries over TLS, among those whose attempt is known.", UnitCount},
	{"tls_rate", "Deliveries over TLS divided by the deliveries whose attempt is known.", UnitRatio},
	{"latency_p50", "Median time from acceptance to delivery.", UnitSeconds},
	{"latency_p95", "95th percentile of the time from acceptance to delivery.", UnitSeconds},
	{"deferral_attempts", "Attempts answered with a 4xx reply.", UnitCount},
	{"returned_recipient", "Returns caused by the recipient: unknown, disabled or full.", UnitCount},
	{"returned_policy", "Returns caused by policy, authentication, security, rate or content.", UnitCount},
	{"returned_expired", "Returns after the queue lifetime ran out.", UnitCount},
	{"suppressions_added", "Recipients the returns and complaints added to the suppression list.", UnitCount},
	{"attempts_1", "Deliveries at the first attempt.", UnitCount},
	{"attempts_2", "Deliveries at the second attempt.", UnitCount},
	{"attempts_3_5", "Deliveries at the third to fifth attempt.", UnitCount},
	{"attempts_6_plus", "Deliveries at the sixth attempt or later.", UnitCount},
	{"latency_under_1s", "Deliveries within 1 second of acceptance.", UnitCount},
	{"latency_1s_5s", "Deliveries between 1 and 5 seconds after acceptance.", UnitCount},
	{"latency_5s_30s", "Deliveries between 5 and 30 seconds after acceptance.", UnitCount},
	{"latency_30s_5m", "Deliveries between 30 seconds and 5 minutes after acceptance.", UnitCount},
	{"latency_over_5m", "Deliveries more than 5 minutes after acceptance.", UnitCount},
	{"sending_domains", "Sending domains that sent.", UnitCount},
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
