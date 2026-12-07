// Package metrics holds the Prometheus metrics of an afluem process, all
// named afluem_* in snake case with their unit, and served on /metrics of
// the admin listener of every role. The counters and histograms here are
// updated where the work happens; package dbstate reports the database
// pool and what the database holds at scrape time.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
)

var (
	// HTTPRequests observes each request to the edge's public listener by
	// route (the API operation, or the path pattern outside the API),
	// method and status code.
	HTTPRequests = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "afluem", Name: "http_request_duration_seconds",
		Help:    "Duration of requests to the public HTTP listener, by route, method and status code.",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
	}, []string{"route", "method", "code"})

	// SMTPSessions is the number of SMTP sessions open on each listener.
	SMTPSessions = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "afluem", Name: "smtp_sessions",
		Help: "SMTP sessions open now, by listener (submission, inbound).",
	}, []string{"listener"})

	// SMTPRefused counts the connections a listener closed with 421 at a
	// session limit.
	SMTPRefused = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "afluem", Name: "smtp_sessions_refused_total",
		Help: "SMTP connections refused with 421 at a session limit, by listener and limit (total, per_ip).",
	}, []string{"listener", "limit"})

	// Deliveries counts the attempts a delivery node recorded, by outcome
	// and mailbox (gmail, microsoft, ..., other).
	Deliveries = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "afluem", Name: "deliveries_total",
		Help: "Delivery attempts recorded by this delivery node, by outcome (delivered, deferred, bounced) and mailbox.",
	}, []string{"outcome", "mailbox"})

	// QueueClaimErrors counts the claims of queued messages that failed.
	QueueClaimErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: "afluem", Name: "queue_claim_errors_total",
		Help: "Claims of queued messages that failed on this delivery node.",
	})

	// QueueRecordErrors counts the attempt outcomes the queue refused to
	// record after the carrier's retries; the message is tried again
	// after its lease.
	QueueRecordErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: "afluem", Name: "queue_record_errors_total",
		Help: "Delivery outcomes this node could not record; the message is tried again once its lease ends.",
	})

	// RequestLogDropped counts request log entries never written, by
	// reason (buffer_full, write_failed).
	RequestLogDropped = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "afluem", Name: "request_log_dropped_total",
		Help: "Request log entries dropped, by reason (buffer_full, write_failed).",
	}, []string{"reason"})

	// RateLimited counts the requests answered 429 by an in-process
	// limit, by limit name.
	RateLimited = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "afluem", Name: "rate_limited_requests_total",
		Help: "Requests refused with 429 by a per-client limit of this process, by limit.",
	}, []string{"limit"})

	// RetentionDeleted counts the rows the retention job deleted, by
	// table.
	RetentionDeleted = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "afluem", Name: "retention_deleted_rows_total",
		Help: "Rows deleted past their retention, by table.",
	}, []string{"table"})

	// RetentionDropped counts the daily partitions the retention job
	// dropped, by table.
	RetentionDropped = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "afluem", Name: "retention_dropped_partitions_total",
		Help: "Daily partitions dropped whole past their retention, by table.",
	}, []string{"table"})

	// TrackingEvents counts the opens and clicks the track role answered,
	// by type (opened, clicked) and machine (apple_mpp, scanner,
	// prefetch, or empty for a person).
	TrackingEvents = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "afluem", Name: "tracking_events_total",
		Help: "Opens and clicks the track role answered, by type (opened, clicked) and machine (apple_mpp, scanner, prefetch, empty for a person).",
	}, []string{"type", "machine"})

	// TrackingBuffered is the number of tracking events waiting in the
	// track role's buffer for the next batch.
	TrackingBuffered = prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: "afluem", Name: "tracking_buffer_events",
		Help: "Tracking events waiting in this process's buffer to be written.",
	})

	// TrackingDropped counts tracking events never written, by reason
	// (buffer_full, shutdown).
	TrackingDropped = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "afluem", Name: "tracking_events_dropped_total",
		Help: "Tracking events dropped, by reason (buffer_full while the database is slow or down, shutdown when the last write failed).",
	}, []string{"reason"})

	// TrackingWriteErrors counts the batches of tracking events the sink
	// refused; the batch is kept and written again.
	TrackingWriteErrors = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: "afluem", Name: "tracking_write_errors_total",
		Help: "Batches of tracking events whose write failed; each is written again after a backoff.",
	})
)

// Collectors returns the collectors of this package, which it registers
// on the default registry.
func Collectors() []prometheus.Collector {
	return []prometheus.Collector{HTTPRequests, SMTPSessions, SMTPRefused, Deliveries, QueueClaimErrors, QueueRecordErrors,
		RequestLogDropped, RateLimited, RetentionDeleted, RetentionDropped, TrackingEvents, TrackingBuffered, TrackingDropped, TrackingWriteErrors}
}

func init() { prometheus.MustRegister(Collectors()...) }
