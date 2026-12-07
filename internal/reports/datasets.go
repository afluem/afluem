package reports

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/afluem/afluem/internal/stats"
	"github.com/afluem/afluem/internal/store"
)

// Datasets besides Deliveries.
const (
	Replies    = "replies"
	IPs        = "ips"
	DMARC      = "dmarc"
	TLSReports = "tls_reports"
	Requests   = "requests"
	Engagement = "engagement"
)

// Dimensions of the replies and ips datasets.
const (
	DimensionCode         = "code"
	DimensionEnhanced     = "enhanced"
	DimensionCategory     = "category"
	DimensionIP           = "ip"
	DimensionReporter     = "reporter"
	DimensionSourceIP     = "source_ip"
	DimensionDisposition  = "disposition"
	DimensionDKIM         = "dkim"
	DimensionSPF          = "spf"
	DimensionPolicyDomain = "policy_domain"
	DimensionPolicyType   = "policy_type"
	DimensionReqSource    = "request_source"
	DimensionOperation    = "operation"
	DimensionStatus       = "status"
	DimensionActor        = "actor"
)

// GroupDuration is the group of the request durations.
const GroupDuration = "Duration"

var requestDataset = Dataset{
	Name:  Requests,
	Label: "Requests",
	Description: "Requests the instance answered, from the request log, counted every 5 minutes: " +
		"/v1 with an API key or a console session, MCP tool calls and SMTP submissions. " +
		"The counters stay AFLUEM_REPORTS_RETENTION, longer than the log itself.",
	Dimensions: []Field{
		dimension(DimensionReqSource, "Request source", "Where the request came from: api_key, console, mcp or smtp."),
		dimension(DimensionOperation, "Operation", "API operation, MCP tool or SMTP command, such as sendEmail."),
		dimension(DimensionStatus, "Status", "HTTP status or SMTP reply code, such as 429; a filter also takes a class, such as 4xx."),
		dimension(DimensionActor, "Actor", "API key, user or MCP client that made the request; empty when it did not authenticate."),
	},
	Metrics: []Field{
		metric("requests", "Requests", GroupVolume, UnitCount, BetterNone, "Requests answered."),
		metric("succeeded", "Succeeded", GroupVolume, UnitCount, BetterNone, "Requests answered with a 2xx or 3xx status, or an SMTP 2xx or 3xx reply."),
		metric("client_errors", "Client errors", GroupVolume, UnitCount, BetterLower, "Requests refused with a 4xx status or reply."),
		metric("server_errors", "Server errors", GroupVolume, UnitCount, BetterLower, "Requests that failed with a 5xx status or reply."),
		metric("success_rate", "Success rate", GroupRates, UnitRatio, BetterHigher, "Succeeded divided by requests."),
		metric("duration_avg", "Average duration", GroupDuration, UnitSeconds, BetterLower, "Mean time from the request to the answer."),
	},
}

// GroupEngagement is the group of the open and click counts.
const GroupEngagement = "Engagement"

var engagementDataset = Dataset{
	Name:  Engagement,
	Label: "Opens and clicks",
	Description: "Opens and clicks of the mail of domains with tracking on, counted at the hour each happened. " +
		"Opens and clicks count every one; a machine's (Apple Mail Privacy Protection, a link scanner, a prefetch) also counts apart, " +
		"and unique counts the messages a person opened or clicked for the first time.",
	Dimensions: []Field{
		dimension(DimensionDomain, "Sending domain", "Domain the message was sent from."),
		dimension(DimensionSource, "Source", "API key that handed the message in."),
	},
	Metrics: []Field{
		metric("opens", "Opens", GroupEngagement, UnitCount, BetterNone, "Loads of the open pixel, machine ones included."),
		metric("unique_opens", "Unique opens", GroupEngagement, UnitCount, BetterHigher, "Messages a person opened for the first time."),
		metric("machine_opens", "Machine opens", GroupEngagement, UnitCount, BetterNone, "Opens by Apple Mail Privacy Protection, a scanner or a prefetch."),
		metric("clicks", "Clicks", GroupEngagement, UnitCount, BetterNone, "Clicks on tracked links, machine ones included."),
		metric("unique_clicks", "Unique clicks", GroupEngagement, UnitCount, BetterHigher, "Messages a person clicked a link of for the first time."),
		metric("machine_clicks", "Machine clicks", GroupEngagement, UnitCount, BetterLower, "Clicks by a link scanner or a prefetch."),
		metric("click_to_open_rate", "Click-to-open rate", GroupRates, UnitRatio, BetterHigher, "Unique clicks divided by unique opens."),
	},
	slot:  time.Hour,
	every: "hour",
}

const reportTime = "A report counts at the last second it covers, so a daily report counts on its day."

var dmarcDataset = Dataset{
	Name:  DMARC,
	Label: "DMARC reports",
	Description: "DMARC aggregate reports that receiving servers sent about mail from the instance's domains, " +
		"by the source address that sent it and what DKIM, SPF and the policy decided. " + reportTime,
	Dimensions: []Field{
		dimension(DimensionDomain, "Sending domain", "Domain of the published DMARC policy."),
		dimension(DimensionReporter, "Reporter", "Organization that sent the report, such as google.com."),
		dimension(DimensionSourceIP, "Source address", "Address the reported mail came from; the instance's or another sender's."),
		dimension(DimensionDisposition, "Disposition", "What the receiver did under the policy: none, quarantine or reject."),
		dimension(DimensionDKIM, "DKIM", "DKIM result after alignment: pass or fail."),
		dimension(DimensionSPF, "SPF", "SPF result after alignment: pass or fail."),
	},
	Metrics: []Field{
		metric("messages", "Messages", GroupVolume, UnitCount, BetterNone, "Messages the reports counted."),
		metric("passed", "Passed", GroupVolume, UnitCount, BetterNone, "Messages that passed DMARC: aligned DKIM or SPF passed."),
		metric("passed_rate", "Pass rate", GroupRates, UnitRatio, BetterHigher, "Messages that passed divided by messages."),
		metric("dkim_passed", "DKIM passed", GroupVolume, UnitCount, BetterNone, "Messages whose aligned DKIM passed."),
		metric("spf_passed", "SPF passed", GroupVolume, UnitCount, BetterNone, "Messages whose aligned SPF passed."),
		metric("quarantined", "Quarantined", GroupVolume, UnitCount, BetterLower, "Messages the receiver quarantined."),
		metric("rejected", "Rejected", GroupVolume, UnitCount, BetterLower, "Messages the receiver rejected."),
	},
	slot:  24 * time.Hour,
	every: "day",
}

var tlsDataset = Dataset{
	Name:  TLSReports,
	Label: "TLS reports",
	Description: "SMTP TLS reports (RFC 8460) that sending servers sent about their connections to the instance's MX, " +
		"by policy. " + reportTime,
	Dimensions: []Field{
		dimension(DimensionReporter, "Reporter", "Organization that sent the report."),
		dimension(DimensionPolicyDomain, "Policy domain", "Domain whose policy the sessions were checked against."),
		dimension(DimensionPolicyType, "Policy type", "Policy type: sts, tlsa or no-policy-found."),
	},
	Metrics: []Field{
		metric("sessions", "Sessions", GroupVolume, UnitCount, BetterNone, "TLS sessions the reports counted."),
		metric("successful", "Successful", GroupVolume, UnitCount, BetterNone, "Sessions that negotiated TLS under the policy."),
		metric("failed", "Failed", GroupVolume, UnitCount, BetterLower, "Sessions that failed."),
		metric("failed_rate", "Failure rate", GroupRates, UnitRatio, BetterLower, "Failed sessions divided by sessions."),
	},
	slot:  24 * time.Hour,
	every: "day",
}

var replyDataset = Dataset{
	Name:  Replies,
	Label: "Replies",
	Description: "Replies receiving servers gave to delivery attempts, one per attempt, counted at the time each came, " +
		"by code, enhanced code and the category Afluem sorted it into.",
	Dimensions: []Field{
		dimension(DimensionMailbox, "Mailbox", "Mailbox of the recipient, such as gmail; other for every domain not known."),
		dimension(DimensionDomain, "Sending domain", "Domain the message was sent from."),
		dimension(DimensionCode, "Code", "SMTP reply code, such as 421; a filter also takes a class, such as 4xx."),
		dimension(DimensionEnhanced, "Enhanced code", "Enhanced status code, such as 4.7.0; empty when the server sent none."),
		dimension(DimensionCategory, "Category", "Category of the reply, such as rate_limited or recipient; empty for a success."),
	},
	Metrics: []Field{
		metric("attempts", "Attempts", GroupVolume, UnitCount, BetterNone, "Attempts answered with the reply."),
		metric("deferred_first", "Returned after a deferral", GroupVolume, UnitCount, BetterLower, "Returns whose message was deferred earlier with the same category."),
	},
}

var ipDataset = Dataset{
	Name:  IPs,
	Label: "IP addresses",
	Description: "What each delivery attempt from a sending address ended in, by hour, mailbox and address. " +
		"An address counts in the pool it is in now.",
	Dimensions: []Field{
		dimension(DimensionIP, "IP address", "Public sending address."),
		dimension(DimensionMailbox, "Mailbox", "Mailbox of the recipient, such as gmail; other for every domain not known."),
		dimension(DimensionPool, "IP pool", "IP pool the address is in now."),
	},
	Metrics: []Field{
		metric("attempts", "Attempts", GroupVolume, UnitCount, BetterNone, "Delivery attempts from the address."),
		metric("delivered", "Delivered", GroupVolume, UnitCount, BetterNone, "Attempts that delivered."),
		metric("deferred", "Deferred", GroupVolume, UnitCount, BetterLower, "Attempts deferred."),
		metric("returned", "Returned", GroupVolume, UnitCount, BetterLower, "Attempts that returned the message."),
		metric("delivered_rate", "Delivered rate", GroupRates, UnitRatio, BetterHigher, "Deliveries divided by attempts."),
		metric("deferred_rate", "Deferred rate", GroupRates, UnitRatio, BetterLower, "Deferrals divided by attempts."),
		metric("returned_rate", "Returned rate", GroupRates, UnitRatio, BetterLower, "Returns divided by attempts."),
	},
	slot:  time.Hour,
	every: "hour",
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
	switch ds {
	case IPs:
		attempts = c["delivered"] + c["deferred"] + c["returned"]
	case DMARC:
		attempts = c["messages"]
	case TLSReports:
		attempts = c["successful"] + c["failed"]
	case Requests:
		attempts = c["requests"]
	case Engagement:
		attempts = c["unique_opens"]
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
		case "attempts", "sessions":
			v := float64(attempts)
			out[m] = &v
		case "delivered_rate", "deferred_rate", "returned_rate", "passed_rate", "failed_rate":
			out[m] = ratio(c[strings.TrimSuffix(m, "_rate")])
		case "success_rate":
			out[m] = ratio(c["succeeded"])
		case "click_to_open_rate":
			out[m] = ratio(c["unique_clicks"])
		case "duration_avg":
			if attempts > 0 {
				v := float64(c["duration_ms"]) / float64(attempts) / 1000
				out[m] = &v
			} else {
				out[m] = nil
			}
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
	case DMARC:
		return r.dmarcSums(ctx, q)
	case TLSReports:
		return r.tlsSums(ctx, q)
	case Requests:
		return r.requestSums(ctx, q)
	case Engagement:
		return r.engagementSums(ctx, q)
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
	codes, classes := []int32{}, []int32{}
	for _, c := range q.Filters[DimensionCode] {
		if len(c) == 3 && c[0] >= '2' && c[0] <= '5' && strings.ToLower(c[1:]) == "xx" {
			classes = append(classes, int32(c[0]-'0'))
			continue
		}
		n, err := strconv.ParseInt(c, 10, 32)
		if err != nil || n < 200 || n > 599 {
			return nil, invalid("code %q is not a reply code such as 421, or a class such as 4xx", c)
		}
		codes = append(codes, int32(n))
	}
	var rows []store.ReplyReportRow
	err := r.read(ctx, func(tq *store.Queries) error {
		var err error
		rows, err = tq.ReplyReport(ctx, store.ReplyReportParams{
			SlotSeconds: q.Slot.Seconds(), RangeFrom: store.Time(q.From), RangeTo: store.Time(q.To),
			ByMailbox: slices.Contains(q.Dimensions, DimensionMailbox), ByDomain: slices.Contains(q.Dimensions, DimensionDomain),
			ByCode: slices.Contains(q.Dimensions, DimensionCode), ByEnhanced: slices.Contains(q.Dimensions, DimensionEnhanced),
			ByCategory: slices.Contains(q.Dimensions, DimensionCategory),
			Mailboxes:  list(q.Filters[DimensionMailbox], false), SendingDomains: list(q.Filters[DimensionDomain], true),
			Codes: codes, CodeClasses: classes, EnhancedCodes: list(q.Filters[DimensionEnhanced], false), Categories: list(q.Filters[DimensionCategory], false),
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
			Key:    Key{Mailbox: row.Mailbox, Domain: row.SendingDomain, Code: code, Enhanced: row.Enhanced, Category: row.Category},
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
			SlotSeconds: q.Slot.Seconds(), RangeFrom: store.Time(q.From), RangeTo: store.Time(q.To),
			ByIp: slices.Contains(q.Dimensions, DimensionIP), ByMailbox: slices.Contains(q.Dimensions, DimensionMailbox),
			ByPool:    slices.Contains(q.Dimensions, DimensionPool),
			Addresses: list(q.Filters[DimensionIP], false), Mailboxes: list(q.Filters[DimensionMailbox], false), IpPools: list(q.Filters[DimensionPool], false),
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
			Key:    Key{IP: row.Ip, Mailbox: row.Mailbox, Pool: row.IpPool},
			Counts: map[string]int64{"delivered": row.Delivered, "deferred": row.Deferred, "returned": row.Returned},
		}
	}
	return out, nil
}

// dmarcSums reads the records of the DMARC reports that end in q.
func (r *Runner) dmarcSums(ctx context.Context, q Query) ([]Sum, error) {
	by := func(d string) bool { return slices.Contains(q.Dimensions, d) }
	var rows []store.DMARCReportRow
	err := r.read(ctx, func(tq *store.Queries) error {
		var err error
		rows, err = tq.DMARCReport(ctx, store.DMARCReportParams{
			SlotSeconds: q.Slot.Seconds(), RangeFrom: store.Time(q.From), RangeTo: store.Time(q.To),
			ByDomain: by(DimensionDomain), ByReporter: by(DimensionReporter), BySourceIp: by(DimensionSourceIP),
			ByDisposition: by(DimensionDisposition), ByDkim: by(DimensionDKIM), BySpf: by(DimensionSPF),
			Domains: list(q.Filters[DimensionDomain], true), Reporters: list(q.Filters[DimensionReporter], false),
			SourceIps: list(q.Filters[DimensionSourceIP], false), Dispositions: list(q.Filters[DimensionDisposition], false),
			DkimResults: list(q.Filters[DimensionDKIM], false), SpfResults: list(q.Filters[DimensionSPF], false),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]Sum, len(rows))
	for i, row := range rows {
		out[i] = Sum{
			Slot: row.Slot.Time.UTC(),
			Key:  Key{Domain: row.Domain, Reporter: row.Reporter, SourceIP: row.SourceIp, Disposition: row.Disposition, DKIM: row.Dkim, SPF: row.Spf},
			Counts: map[string]int64{"messages": row.Messages, "passed": row.Passed, "dkim_passed": row.DkimPassed, "spf_passed": row.SpfPassed,
				"quarantined": row.Quarantined, "rejected": row.Rejected},
		}
	}
	return out, nil
}

// tlsSums reads the policies of the received TLS reports that end in q.
func (r *Runner) tlsSums(ctx context.Context, q Query) ([]Sum, error) {
	by := func(d string) bool { return slices.Contains(q.Dimensions, d) }
	var rows []store.TLSReportRow
	err := r.read(ctx, func(tq *store.Queries) error {
		var err error
		rows, err = tq.TLSReport(ctx, store.TLSReportParams{
			SlotSeconds: q.Slot.Seconds(), RangeFrom: store.Time(q.From), RangeTo: store.Time(q.To),
			ByReporter: by(DimensionReporter), ByPolicyDomain: by(DimensionPolicyDomain), ByPolicyType: by(DimensionPolicyType),
			Reporters: list(q.Filters[DimensionReporter], false), PolicyDomains: list(q.Filters[DimensionPolicyDomain], true),
			PolicyTypes: list(q.Filters[DimensionPolicyType], false),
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
			Key:    Key{Reporter: row.Reporter, PolicyDomain: row.PolicyDomain, PolicyType: row.PolicyType},
			Counts: map[string]int64{"successful": row.Successful, "failed": row.Failed},
		}
	}
	return out, nil
}

// statusFilter splits status filters into codes and classes such as 4xx.
func statusFilter(values []string, what string, low, high int64) (codes, classes []int32, err error) {
	codes, classes = []int32{}, []int32{}
	for _, c := range values {
		if len(c) == 3 && c[0] >= '1' && c[0] <= '5' && strings.ToLower(c[1:]) == "xx" {
			classes = append(classes, int32(c[0]-'0'))
			continue
		}
		n, perr := strconv.ParseInt(c, 10, 32)
		if perr != nil || n < low || n > high {
			return nil, nil, invalid("%s %q is not a code such as 429, or a class such as 4xx", what, c)
		}
		codes = append(codes, int32(n))
	}
	return codes, classes, nil
}

// requestSums reads the 5-minute request counters of q.
func (r *Runner) requestSums(ctx context.Context, q Query) ([]Sum, error) {
	codes, classes, err := statusFilter(q.Filters[DimensionStatus], "status", 100, 599)
	if err != nil {
		return nil, err
	}
	by := func(d string) bool { return slices.Contains(q.Dimensions, d) }
	var rows []store.RequestReportRow
	err = r.read(ctx, func(tq *store.Queries) error {
		var err error
		rows, err = tq.RequestReport(ctx, store.RequestReportParams{
			SlotSeconds: q.Slot.Seconds(), RangeFrom: store.Time(q.From), RangeTo: store.Time(q.To),
			BySource: by(DimensionReqSource), ByOperation: by(DimensionOperation), ByStatus: by(DimensionStatus), ByActor: by(DimensionActor),
			Sources: list(q.Filters[DimensionReqSource], false), Operations: list(q.Filters[DimensionOperation], false),
			Statuses: codes, StatusClasses: classes, Actors: list(q.Filters[DimensionActor], false),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]Sum, len(rows))
	for i, row := range rows {
		status := ""
		if row.Status != 0 {
			status = strconv.Itoa(int(row.Status))
		}
		out[i] = Sum{
			Slot: row.Slot.Time.UTC(),
			Key:  Key{ReqSource: row.Source, Operation: row.Operation, Status: status, ActorID: row.ActorID, ActorName: row.ActorName},
			Counts: map[string]int64{"requests": row.Requests, "succeeded": row.Succeeded, "client_errors": row.ClientErrors,
				"server_errors": row.ServerErrors, "duration_ms": row.DurationMs},
		}
	}
	return out, nil
}

// engagementSums reads the hourly open and click counters of q.
func (r *Runner) engagementSums(ctx context.Context, q Query) ([]Sum, error) {
	by := func(d string) bool { return slices.Contains(q.Dimensions, d) }
	var rows []store.EngagementReportRow
	err := r.read(ctx, func(tq *store.Queries) error {
		var err error
		rows, err = tq.EngagementReport(ctx, store.EngagementReportParams{
			SlotSeconds: q.Slot.Seconds(), RangeFrom: store.Time(q.From), RangeTo: store.Time(q.To),
			ByDomain: by(DimensionDomain), BySource: by(DimensionSource),
			SendingDomains: list(q.Filters[DimensionDomain], true), SourceIds: list(q.Filters[DimensionSource], false),
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]Sum, len(rows))
	for i, row := range rows {
		out[i] = Sum{
			Slot: row.Slot.Time.UTC(),
			Key:  Key{Domain: row.SendingDomain, SourceType: row.SourceType, SourceID: row.SourceID},
			Counts: map[string]int64{"opens": row.Opens, "unique_opens": row.UniqueOpens, "machine_opens": row.MachineOpens,
				"clicks": row.Clicks, "unique_clicks": row.UniqueClicks, "machine_clicks": row.MachineClicks},
		}
	}
	return out, nil
}
