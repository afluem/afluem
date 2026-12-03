// Package tlsrpt sends SMTP TLS Reporting (RFC 8460) reports: once a UTC
// day ends, each recipient domain whose _smtp._tls record names a rua
// gets the day's TLS results of the sessions to its MX hosts, as gzipped
// JSON by email or HTTPS POST. It also reads and stores the reports
// senders send about mail to the instance's own inbound.
package tlsrpt

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/store"
)

// Report is the JSON report of RFC 8460 section 4.
type Report struct {
	OrganizationName string         `json:"organization-name"`
	DateRange        DateRange      `json:"date-range"`
	ContactInfo      string         `json:"contact-info"`
	ReportID         string         `json:"report-id"`
	Policies         []PolicyResult `json:"policies"`
}

// DateRange is the UTC day a report covers.
type DateRange struct {
	Start time.Time `json:"start-datetime"`
	End   time.Time `json:"end-datetime"`
}

// PolicyResult is the sessions under one policy.
type PolicyResult struct {
	Policy         Policy    `json:"policy"`
	Summary        Summary   `json:"summary"`
	FailureDetails []Failure `json:"failure-details,omitempty"`
}

// Policy names the policy the sessions were checked against.
type Policy struct {
	Type   string   `json:"policy-type"`
	String []string `json:"policy-string,omitempty"`
	Domain string   `json:"policy-domain"`
	MXHost []string `json:"mx-host,omitempty"`
}

// Summary counts the sessions.
type Summary struct {
	Successful int64 `json:"total-successful-session-count"`
	Failed     int64 `json:"total-failure-session-count"`
}

// Failure is the failed sessions of one result type from one address to
// one MX host.
type Failure struct {
	ResultType          string `json:"result-type"`
	SendingMTAIP        string `json:"sending-mta-ip"`
	ReceivingMXHostname string `json:"receiving-mx-hostname"`
	FailedSessionCount  int64  `json:"failed-session-count"`
	ReceivingIP         string `json:"receiving-ip,omitempty"`
	FailureReasonCode   string `json:"failure-reason-code,omitempty"`
	AdditionalInfo      string `json:"additional-information,omitempty"`
}

// RUA is the report destinations of the one v=TLSRPTv1 record among the
// TXT records of _smtp._tls.<domain>: mailto: addresses and https: URLs.
// ok is false when there is not exactly one such record or it names no
// destination the instance can use.
func RUA(records []string) (mailto, https []string, ok bool) {
	var found []string
	for _, r := range records {
		if strings.HasPrefix(r, "v=TLSRPTv1;") {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		return nil, nil, false
	}
	for _, field := range strings.Split(found[0], ";")[1:] {
		k, v, _ := strings.Cut(strings.TrimSpace(field), "=")
		if strings.TrimSpace(k) != "rua" {
			continue
		}
		for raw := range strings.SplitSeq(v, ",") {
			u, err := url.Parse(strings.TrimSpace(raw))
			if err != nil {
				continue
			}
			switch u.Scheme {
			case "mailto":
				if a, err := mail.ParseAddress(u.Opaque); err == nil {
					mailto = append(mailto, a.Address)
				}
			case "https":
				if u.Host != "" {
					https = append(https, u.String())
				}
			}
		}
	}
	return mailto, https, len(mailto)+len(https) > 0
}

// policyString is the policy file of a cached MTA-STS policy.
func policyString(p store.MtaStsPolicy) []string {
	out := []string{"version: STSv1", "mode: " + p.Mode}
	for _, mx := range p.Mx {
		out = append(out, "mx: "+mx)
	}
	return append(out, "max_age: "+strconv.Itoa(int(p.MaxAgeSeconds)))
}

// Build is the report about domain for day from its counted results;
// policy returns the MTA-STS policy with an id, when it is still cached.
func Build(day time.Time, domain, organization, contact string, rows []store.ListTLSResultsRow, policy func(id string) (store.MtaStsPolicy, bool)) Report {
	r := Report{
		OrganizationName: organization,
		DateRange:        DateRange{Start: day, End: day.Add(24*time.Hour - time.Second)},
		ContactInfo:      contact,
		ReportID:         day.Format("2006-01-02") + "_" + domain + "@" + organization,
	}
	var cur *PolicyResult
	key := ""
	for _, row := range rows {
		if k := row.PolicyType + "|" + row.PolicyID; cur == nil || k != key {
			key = k
			r.Policies = append(r.Policies, PolicyResult{Policy: Policy{Type: row.PolicyType, Domain: domain}})
			cur = &r.Policies[len(r.Policies)-1]
			if row.PolicyType == "sts" {
				if p, ok := policy(row.PolicyID); ok {
					cur.Policy.String, cur.Policy.MXHost = policyString(p), p.Mx
				}
			}
		}
		if row.Result == "" {
			cur.Summary.Successful += row.Sessions
			continue
		}
		cur.Summary.Failed += row.Sessions
		cur.FailureDetails = append(cur.FailureDetails, Failure{
			ResultType: row.Result, SendingMTAIP: row.SendingIp, ReceivingMXHostname: row.MxHost, FailedSessionCount: row.Sessions,
		})
	}
	return r
}

// Gzip is the report as gzipped JSON.
func Gzip(r Report) ([]byte, error) {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if err := json.NewEncoder(z).Encode(r); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Message is the report email of RFC 8460 section 5.3: a multipart/report
// of report-type tlsrpt with the gzipped JSON attached.
func Message(r Report, domain, from string, to []string, body []byte, now time.Time) []byte {
	const boundary = "tlsrpt-afluem"
	name := fmt.Sprintf("%s!%s!%d!%d.json.gz", r.OrganizationName, domain, r.DateRange.Start.Unix(), r.DateRange.End.Unix())
	var b strings.Builder
	h := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	h("From", from)
	h("To", strings.Join(to, ", "))
	h("Date", now.UTC().Format(time.RFC1123Z))
	h("Subject", "Report Domain: "+domain+" Submitter: "+r.OrganizationName+" Report-ID: <"+r.ReportID+">")
	h("Message-ID", "<"+strings.ReplaceAll(r.ReportID, "@", ".")+"@"+r.OrganizationName+">")
	h("TLS-Report-Domain", domain)
	h("TLS-Report-Submitter", r.OrganizationName)
	h("MIME-Version", "1.0")
	h("Content-Type", `multipart/report; report-type="tlsrpt"; boundary="`+boundary+`"`)
	b.WriteString("\r\n--" + boundary + "\r\n")
	h("Content-Type", "text/plain; charset=utf-8")
	b.WriteString("\r\nThis is an aggregate TLS report from " + r.OrganizationName + " about the mail it sent to " + domain + " on " + r.DateRange.Start.Format("2006-01-02") + " (UTC).\r\n")
	b.WriteString("\r\n--" + boundary + "\r\n")
	h("Content-Type", mime.FormatMediaType("application/tlsrpt+gzip", map[string]string{"name": name}))
	h("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h("Content-Transfer-Encoding", "base64")
	b.WriteString("\r\n")
	enc := base64.StdEncoding.EncodeToString(body)
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n--" + boundary + "--\r\n")
	return []byte(b.String())
}

// Resolver reads TXT records.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Enqueuer queues a message for delivery.
type Enqueuer interface {
	Enqueue(ctx context.Context, m mta.Message) ([]mta.Queued, error)
}

// Reporter sends the reports of the days that ended.
type Reporter struct {
	Pool     *pgxpool.Pool
	Resolver Resolver
	Enqueuer Enqueuer
	// Client posts reports to https: destinations; it must not reach
	// private addresses.
	Client *http.Client
	// Hostname is the organization that submits the reports.
	Hostname string
	// From is the address reports come from and the contact they give;
	// its domain must be a sending domain.
	From     string
	Interval time.Duration
	// Batch is the most domain days one pass claims.
	Batch int32
	Now   func() time.Time
	Log   *slog.Logger
}

// Run sends reports until ctx is done.
func (r *Reporter) Run(ctx context.Context) error {
	t := time.NewTicker(r.Interval)
	defer t.Stop()
	for {
		if _, err := r.Once(ctx); err != nil && ctx.Err() == nil {
			r.Log.ErrorContext(ctx, "tlsrpt: report", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// MaxAttempts is how many times a report that reached no destination
// is tried before it is given up.
const MaxAttempts = 5

// RetryAfter is the wait before the second try of a report; each later
// try waits twice as long.
const RetryAfter = time.Hour

// Lease is how long a claimed report may stay in sending before another
// pass takes it back, such as after a crash.
const Lease = 15 * time.Minute

// Once claims up to Batch domain days that ended, and reports due for
// another try or left in sending past Lease, and sends their reports; it
// answers how many it claimed. A report that reached no destination is
// tried again after RetryAfter, doubling, up to MaxAttempts. A day's
// counts are deleted once its report is sent or given up.
func (r *Reporter) Once(ctx context.Context) (int, error) {
	now := r.Now().UTC()
	q := store.New(r.Pool)
	at := pgtype.Timestamptz{Time: now, Valid: true}
	fresh, err := q.ClaimTLSReports(ctx, store.ClaimTLSReportsParams{
		Now: at, Today: pgtype.Date{Time: now.Truncate(24 * time.Hour), Valid: true}, Batch: r.Batch,
	})
	if err != nil {
		return 0, fmt.Errorf("tlsrpt: claim: %w", err)
	}
	again, err := q.ReclaimTLSReports(ctx, store.ReclaimTLSReportsParams{Now: at, StaleBefore: pgtype.Timestamptz{Time: now.Add(-Lease), Valid: true}, Batch: r.Batch})
	if err != nil {
		return 0, fmt.Errorf("tlsrpt: reclaim: %w", err)
	}
	claimed := make([]store.ClaimTLSReportsRow, 0, len(fresh)+len(again))
	claimed = append(claimed, fresh...)
	for _, c := range again {
		claimed = append(claimed, store.ClaimTLSReportsRow(c))
	}
	for _, c := range claimed {
		status, detail := r.report(ctx, c.Day.Time.UTC(), c.Domain)
		if status == "failed" && c.Attempts < MaxAttempts {
			next := now.Add(RetryAfter << (c.Attempts - 1))
			if err := q.RetryTLSReport(ctx, store.RetryTLSReportParams{Day: c.Day, Domain: c.Domain, Detail: detail, Next: pgtype.Timestamptz{Time: next, Valid: true}}); err != nil {
				return 0, fmt.Errorf("tlsrpt: retry: %w", err)
			}
			continue
		}
		if err := q.FinishTLSReport(ctx, store.FinishTLSReportParams{Day: c.Day, Domain: c.Domain, Status: status, Detail: detail, At: pgtype.Timestamptz{Time: r.Now(), Valid: true}}); err != nil {
			return 0, fmt.Errorf("tlsrpt: finish: %w", err)
		}
		if err := q.DeleteTLSResults(ctx, store.DeleteTLSResultsParams{Day: c.Day, Domain: c.Domain}); err != nil {
			return 0, fmt.Errorf("tlsrpt: delete the counts: %w", err)
		}
	}
	if err := q.PruneTLSReports(ctx, pgtype.Date{Time: now.Add(-30 * 24 * time.Hour), Valid: true}); err != nil {
		return 0, fmt.Errorf("tlsrpt: prune: %w", err)
	}
	return len(claimed), nil
}

// report sends one domain's report for day and says how it went.
func (r *Reporter) report(ctx context.Context, day time.Time, domain string) (status, detail string) {
	records, err := r.Resolver.LookupTXT(ctx, "_smtp._tls."+domain)
	var dnsErr *net.DNSError
	if err != nil && (!errors.As(err, &dnsErr) || !dnsErr.IsNotFound) {
		return "failed", "look up _smtp._tls." + domain + ": " + err.Error()
	}
	mailto, https, ok := RUA(records)
	if !ok {
		return "no_rua", ""
	}
	q := store.New(r.Pool)
	rows, err := q.ListTLSResults(ctx, store.ListTLSResultsParams{Day: pgtype.Date{Time: day, Valid: true}, Domain: domain})
	if err != nil {
		return "failed", "read the counts: " + err.Error()
	}
	rep := Build(day, domain, r.Hostname, r.From, rows, func(id string) (store.MtaStsPolicy, bool) {
		p, err := q.GetMTASTSPolicyByID(ctx, store.GetMTASTSPolicyByIDParams{Domain: domain, PolicyID: id})
		return p, err == nil
	})
	body, err := Gzip(rep)
	if err != nil {
		return "failed", err.Error()
	}
	var sent int
	var problems []string
	switch {
	case len(mailto) > 0 && r.Enqueuer == nil:
		problems = append(problems, "set AFLUEM_SECRET_KEY: the report email is signed with the sender domain's DKIM key")
	case len(mailto) > 0:
		_, err := r.Enqueuer.Enqueue(ctx, mta.Message{
			Raw: Message(rep, domain, r.From, mailto, body, r.Now()), To: mailto,
			Origin: mta.Origin{Type: "account", ID: "tlsrpt"},
		})
		if err != nil {
			problems = append(problems, "queue the email: "+err.Error())
		} else {
			sent++
		}
	}
	for _, u := range https {
		if err := r.post(ctx, u, body); err != nil {
			problems = append(problems, u+": "+err.Error())
		} else {
			sent++
		}
	}
	if sent == 0 {
		return "failed", strings.Join(problems, "; ")
	}
	return "sent", strings.Join(problems, "; ")
}

func (r *Reporter) post(ctx context.Context, u string, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/tlsrpt+gzip")
	res, err := r.Client.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return errors.New("answered " + res.Status)
	}
	return nil
}
