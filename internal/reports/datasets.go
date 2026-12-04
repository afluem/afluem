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
)

const reportTime = "A report counts at the last second it covers, so a daily report counts on its day."

var dmarcDataset = Dataset{
	Name: DMARC,
	Description: "DMARC aggregate reports that receiving servers sent about mail from the instance's domains, " +
		"by the source address that sent it and what DKIM, SPF and the policy decided. " + reportTime,
	Dimensions: []Field{
		{Name: DimensionDomain, Description: "Domain of the published DMARC policy."},
		{Name: DimensionReporter, Description: "Organization that sent the report, such as google.com."},
		{Name: DimensionSourceIP, Description: "Address the reported mail came from; the instance's or another sender's."},
		{Name: DimensionDisposition, Description: "What the receiver did under the policy: none, quarantine or reject."},
		{Name: DimensionDKIM, Description: "DKIM result after alignment: pass or fail."},
		{Name: DimensionSPF, Description: "SPF result after alignment: pass or fail."},
	},
	Metrics: []Field{
		{"messages", "Messages the reports counted.", UnitCount},
		{"passed", "Messages that passed DMARC: aligned DKIM or SPF passed.", UnitCount},
		{"passed_rate", "Messages that passed divided by messages.", UnitRatio},
		{"dkim_passed", "Messages whose aligned DKIM passed.", UnitCount},
		{"spf_passed", "Messages whose aligned SPF passed.", UnitCount},
		{"quarantined", "Messages the receiver quarantined.", UnitCount},
		{"rejected", "Messages the receiver rejected.", UnitCount},
	},
	slot:  24 * time.Hour,
	every: "day",
}

var tlsDataset = Dataset{
	Name: TLSReports,
	Description: "SMTP TLS reports (RFC 8460) that sending servers sent about their connections to the instance's MX, " +
		"by policy. " + reportTime,
	Dimensions: []Field{
		{Name: DimensionReporter, Description: "Organization that sent the report."},
		{Name: DimensionPolicyDomain, Description: "Domain whose policy the sessions were checked against."},
		{Name: DimensionPolicyType, Description: "Policy type: sts, tlsa or no-policy-found."},
	},
	Metrics: []Field{
		{"sessions", "TLS sessions the reports counted.", UnitCount},
		{"successful", "Sessions that negotiated TLS under the policy.", UnitCount},
		{"failed", "Sessions that failed.", UnitCount},
		{"failed_rate", "Failed sessions divided by sessions.", UnitRatio},
	},
	slot:  24 * time.Hour,
	every: "day",
}

var replyDataset = Dataset{
	Name: Replies,
	Description: "Replies receiving servers gave to delivery attempts, one per attempt, counted at the time each came, " +
		"by code, enhanced code and the category Afluem sorted it into.",
	Dimensions: []Field{
		{Name: DimensionProvider, Description: "Mailbox provider of the recipient, such as gmail; other for every domain not known."},
		{Name: DimensionDomain, Description: "Domain the message was sent from."},
		{Name: DimensionCode, Description: "SMTP reply code, such as 421; a filter also takes a class, such as 4xx."},
		{Name: DimensionEnhanced, Description: "Enhanced status code, such as 4.7.0; empty when the server sent none."},
		{Name: DimensionCategory, Description: "Category of the reply, such as rate_limited or recipient; empty for a success."},
	},
	Metrics: []Field{
		{"attempts", "Attempts answered with the reply.", UnitCount},
		{"deferred_first", "Returns whose message was deferred earlier with the same category.", UnitCount},
	},
}

var ipDataset = Dataset{
	Name: IPs,
	Description: "What each delivery attempt from a sending address ended in, by hour, mailbox provider and address. " +
		"An address counts in the pool it is in now.",
	Dimensions: []Field{
		{Name: DimensionIP, Description: "Public sending address."},
		{Name: DimensionProvider, Description: "Mailbox provider of the recipient, such as gmail; other for every domain not known."},
		{Name: DimensionPool, Description: "IP pool the address is in now."},
	},
	Metrics: []Field{
		{"attempts", "Delivery attempts from the address.", UnitCount},
		{"delivered", "Attempts that delivered.", UnitCount},
		{"deferred", "Attempts deferred.", UnitCount},
		{"returned", "Attempts that returned the message.", UnitCount},
		{"delivered_rate", "Deliveries divided by attempts.", UnitRatio},
		{"deferred_rate", "Deferrals divided by attempts.", UnitRatio},
		{"returned_rate", "Returns divided by attempts.", UnitRatio},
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
			SlotSeconds: q.Slot.Seconds(), RangeFrom: ts(q.From), RangeTo: ts(q.To),
			ByProvider: slices.Contains(q.Dimensions, DimensionProvider), ByDomain: slices.Contains(q.Dimensions, DimensionDomain),
			ByCode: slices.Contains(q.Dimensions, DimensionCode), ByEnhanced: slices.Contains(q.Dimensions, DimensionEnhanced),
			ByCategory: slices.Contains(q.Dimensions, DimensionCategory),
			Mailboxes:  list(q.Filters[DimensionProvider], false), SendingDomains: list(q.Filters[DimensionDomain], true),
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
			Key:    Key{Provider: row.Mailbox, Domain: row.SendingDomain, Code: code, Enhanced: row.Enhanced, Category: row.Category},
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
			SlotSeconds: q.Slot.Seconds(), RangeFrom: ts(q.From), RangeTo: ts(q.To),
			ByIp: slices.Contains(q.Dimensions, DimensionIP), ByProvider: slices.Contains(q.Dimensions, DimensionProvider),
			ByPool:    slices.Contains(q.Dimensions, DimensionPool),
			Addresses: list(q.Filters[DimensionIP], false), Mailboxes: list(q.Filters[DimensionProvider], false), IpPools: list(q.Filters[DimensionPool], false),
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
			Key:    Key{IP: row.Ip, Provider: row.Mailbox, Pool: row.IpPool},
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
			SlotSeconds: q.Slot.Seconds(), RangeFrom: ts(q.From), RangeTo: ts(q.To),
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
			SlotSeconds: q.Slot.Seconds(), RangeFrom: ts(q.From), RangeTo: ts(q.To),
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
