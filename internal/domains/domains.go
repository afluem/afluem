// Package domains keeps the sending domains of the instance: each one's
// DKIM key, sealed under AFLUEM_SECRET_KEY, and the DNS records it needs,
// checked against DNS on demand and every 15 minutes.
package domains

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/net/publicsuffix"

	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

// Selector is the DKIM selector of a new domain's key.
const Selector = "afl1"

// Kinds of record a domain needs, in the order they are shown.
const (
	KindSPF        = "spf"
	KindDKIM       = "dkim"
	KindDMARC      = "dmarc"
	KindReturnPath = "return_path"
	// KindTracking points the tracking host, <subdomain>.<domain>, at the
	// instance's track host (TrackHost); a domain needs it only while
	// open or click tracking is on.
	KindTracking = "tracking"
	// KindDMARCReport authorizes the instance, in its own DNS zone, to
	// receive the domain's DMARC reports (RFC 7489 section 7.1); a domain
	// in the same organizational domain as the instance needs none.
	KindDMARCReport = "dmarc_report"
	// KindMTASTS points _mta-sts.bounce.<domain> at the instance's
	// _mta-sts record, which announces the MTA-STS policy of the return
	// path's inbound (RFC 8461 section 3.1).
	KindMTASTS = "mta_sts"
	// KindMTASTSHost points mta-sts.bounce.<domain>, the policy host, at
	// the instance, which serves the policy there (RFC 8461 section 8.2).
	KindMTASTSHost = "mta_sts_host"
	// KindTLSRPT points _smtp._tls.bounce.<domain> at the instance's
	// _smtp._tls record, so TLS reports about mail to the return path
	// reach the instance (RFC 8460 section 3).
	KindTLSRPT = "tls_rpt"
)

// Kinds lists them in order.
var Kinds = []string{KindSPF, KindDKIM, KindDMARC, KindReturnPath, KindTracking, KindMTASTS, KindMTASTSHost, KindTLSRPT, KindDMARCReport}

// States of a checked record.
const (
	Verified = "verified"
	Missing  = "missing"
	Mismatch = "mismatch"
)

// Errors of Add.
var (
	ErrName       = errors.New("domains: name must be a domain name, such as mail.example.com")
	ErrExists     = errors.New("domains: the domain is already on this instance")
	ErrNoHostname = errors.New("domains: set AFLUEM_HOSTNAME: every domain's records name the instance")
)

var namePattern = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// Normalize lowercases name and drops a final dot, or returns ErrName.
func Normalize(name string) (string, error) {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if len(n) > 253 || !namePattern.MatchString(n) {
		return "", ErrName
	}
	return n, nil
}

// Record is one record a domain needs: where to publish it and what.
type Record struct {
	Kind, Type, Host, Value string
}

// Expected returns the records d needs on an instance named hostname.
func Expected(d store.Domain, hostname string) []Record {
	out := []Record{
		{KindSPF, "TXT", "@", "v=spf1 include:_spf." + hostname + " -all"},
		{KindDKIM, "TXT", d.DkimSelector + "._domainkey", "v=DKIM1; k=rsa; p=" + d.DkimPublicKey},
		{KindDMARC, "TXT", "_dmarc", "v=DMARC1; p=none; rua=mailto:" + port.DMARCAddress(hostname)},
		{KindReturnPath, "CNAME", "bounce", hostname},
	}
	if Tracking(d) {
		out = append(out, Record{KindTracking, "CNAME", d.TrackingSubdomain, TrackHost(hostname)})
	}
	out = append(out, []Record{
		{KindMTASTS, "CNAME", "_mta-sts.bounce", "_mta-sts." + hostname},
		{KindMTASTSHost, "CNAME", "mta-sts.bounce", hostname},
		{KindTLSRPT, "CNAME", "_smtp._tls.bounce", "_smtp._tls." + hostname},
	}...)
	if !sameOrganization(d.Name, hostname) {
		out = append(out, Record{KindDMARCReport, "TXT", d.Name + "._report._dmarc." + hostname + ".", "v=DMARC1"})
	}
	return out
}

// ErrSubdomain means a tracking subdomain is not one DNS label.
var ErrSubdomain = errors.New("domains: the tracking subdomain must be one DNS label of letters, digits and hyphens, such as click")

var labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeSubdomain lowercases a tracking subdomain, or returns
// ErrSubdomain.
func NormalizeSubdomain(label string) (string, error) {
	l := strings.ToLower(strings.TrimSpace(label))
	if !labelPattern.MatchString(l) {
		return "", ErrSubdomain
	}
	return l, nil
}

// Tracking reports whether d tracks opens or clicks.
func Tracking(d store.Domain) bool { return d.OpenTracking || d.ClickTracking }

// TrackingHost is the host of d's tracked links and open pixel,
// <subdomain>.<domain>.
func TrackingHost(d store.Domain) string { return d.TrackingSubdomain + "." + d.Name }

// TrackHost is the instance's track host, track.<hostname>, which
// every tracking host is a CNAME to; the operator points it at the track
// role.
func TrackHost(hostname string) string { return "track." + hostname }

// sameOrganization says whether a and b share their organizational
// domain, the registered domain under a public suffix.
func sameOrganization(a, b string) bool {
	oa, errA := publicsuffix.EffectiveTLDPlusOne(a)
	ob, errB := publicsuffix.EffectiveTLDPlusOne(b)
	return errA == nil && errB == nil && oa == ob
}

// FQDN is host under the domain; @ is the domain itself, and a host that
// ends in a dot is already absolute.
func FQDN(host, domain string) string {
	switch {
	case host == "@":
		return domain
	case strings.HasSuffix(host, "."):
		return strings.TrimSuffix(host, ".")
	}
	return host + "." + domain
}

// Add generates the domain's DKIM key, seals the private half and stores
// the domain, unchecked.
func Add(ctx context.Context, pool *pgxpool.Pool, box *secrets.Box, name, hostname string) (store.Domain, error) {
	n, err := Normalize(name)
	if err != nil {
		return store.Domain{}, err
	}
	if hostname == "" {
		return store.Domain{}, ErrNoHostname
	}
	if box == nil {
		return store.Domain{}, secrets.ErrNoKey
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return store.Domain{}, fmt.Errorf("domains: generate key: %w", err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return store.Domain{}, err
	}
	public, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return store.Domain{}, err
	}
	sealed, err := box.Seal(private, n)
	if err != nil {
		return store.Domain{}, err
	}
	d, err := store.New(pool).InsertDomain(ctx, store.InsertDomainParams{
		Name: n, DkimSelector: Selector, DkimPublicKey: base64.StdEncoding.EncodeToString(public), DkimPrivateKey: sealed,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Domain{}, ErrExists
	}
	return d, err
}

// Known reports whether the instance has the domain name.
func Known(pool *pgxpool.Pool) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, name string) (bool, error) {
		_, err := store.New(pool).GetDomainByName(ctx, name)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return false, nil
		case err != nil:
			return false, fmt.Errorf("domains: %w", err)
		}
		return true, nil
	}
}

// PrivateKey opens the domain's DKIM signing key.
func PrivateKey(box *secrets.Box, d store.Domain) (*rsa.PrivateKey, error) {
	der, err := box.Open(d.DkimPrivateKey, d.Name)
	if err != nil {
		return nil, err
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("domains: parse key of %s: %w", d.Name, err)
	}
	k, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("domains: the key of %s is not RSA", d.Name)
	}
	return k, nil
}

// Resolver looks the records up.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupCNAME(ctx context.Context, name string) (string, error)
}

// Query is one DNS question of a check and its answer.
type Query struct {
	Kind     string  `json:"kind"`
	Question string  `json:"question"`
	Answer   string  `json:"answer"`
	MS       float64 `json:"ms"`
}

// LastCheck is what a check asked and when.
type LastCheck struct {
	Resolver string  `json:"resolver"`
	Queries  []Query `json:"queries"`
}

// Result is the state of one record after a check.
type Result struct {
	Kind, State, Found string
}

// Check queries every record d needs, stores the results and returns d
// with its check time.
func Check(ctx context.Context, pool *pgxpool.Pool, r Resolver, d store.Domain, hostname string, now time.Time) (store.Domain, error) {
	var last LastCheck
	last.Resolver = "system resolver"
	results := make([]Result, 0, len(Kinds))
	for _, rec := range Expected(d, hostname) {
		res, q := checkOne(ctx, r, rec, d, hostname)
		results = append(results, res)
		last.Queries = append(last.Queries, q)
	}
	raw, err := json.Marshal(last)
	if err != nil {
		return d, err
	}
	var out store.Domain
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		for _, res := range results {
			var found *string
			if res.Found != "" {
				found = &res.Found
			}
			if err := q.UpsertDomainRecord(ctx, store.UpsertDomainRecordParams{DomainID: d.ID, Kind: res.Kind, State: res.State, Found: found}); err != nil {
				return err
			}
		}
		var err error
		out, err = q.SetDomainChecked(ctx, store.SetDomainCheckedParams{ID: d.ID, At: pgtype.Timestamptz{Time: now, Valid: true}, LastCheck: raw})
		return err
	})
	return out, err
}

func checkOne(ctx context.Context, r Resolver, rec Record, d store.Domain, hostname string) (Result, Query) {
	name := FQDN(rec.Host, d.Name)
	q := Query{Kind: rec.Kind, Question: rec.Type + " " + name}
	start := time.Now()
	res := Result{Kind: rec.Kind, State: Missing}
	if rec.Type == "CNAME" {
		target, err := r.LookupCNAME(ctx, name)
		q.MS = ms(start)
		switch {
		case err != nil:
			q.Answer = answerOf(err)
		case canonical(target) == canonical(name):
			q.Answer = "no CNAME"
			res.State, res.Found = Mismatch, name+" has addresses but no CNAME"
		default:
			q.Answer = canonical(target)
			res.State = Verified
			if canonical(target) != canonical(rec.Value) {
				res.State, res.Found = Mismatch, canonical(target)
			}
		}
		return res, q
	}
	txts, err := r.LookupTXT(ctx, name)
	q.MS = ms(start)
	if err != nil {
		q.Answer = answerOf(err)
		return res, q
	}
	q.Answer = strings.Join(quoted(txts), " ")
	var prefix string
	switch rec.Kind {
	case KindSPF:
		prefix = "v=spf1"
	case KindDKIM:
		prefix = "v=DKIM1"
	case KindDMARC, KindDMARCReport:
		prefix = "v=DMARC1"
	}
	var matching []string
	for _, t := range txts {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(t)), strings.ToLower(prefix)) || (rec.Kind == KindDKIM && strings.Contains(t, "p=")) {
			matching = append(matching, t)
		}
	}
	switch {
	case len(matching) == 0:
	case len(matching) > 1 && rec.Kind != KindDKIM:
		res.State, res.Found = Mismatch, strings.Join(matching, " | ")
	default:
		res.State, res.Found = Mismatch, matching[0]
		if satisfies(rec, matching[0], d, hostname) {
			res.State, res.Found = Verified, ""
		}
	}
	return res, q
}

// satisfies says whether a published record does what rec asks: SPF
// includes the instance's record, DKIM carries the domain's public key,
// DMARC exists with a policy, which is the domain owner's to choose, and
// the report authorization exists.
func satisfies(rec Record, found string, d store.Domain, hostname string) bool {
	switch rec.Kind {
	case KindSPF:
		for _, term := range strings.Fields(strings.ToLower(found)) {
			if strings.TrimPrefix(term, "+") == "include:_spf."+strings.ToLower(hostname) {
				return true
			}
		}
		return false
	case KindDKIM:
		return dkimKey(found) == d.DkimPublicKey
	case KindDMARC:
		return strings.Contains(strings.ToLower(strings.ReplaceAll(found, " ", "")), "p=")
	case KindDMARCReport:
		return true
	}
	return false
}

func dkimKey(record string) string {
	for _, tag := range strings.Split(record, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(tag), "=")
		if ok && strings.TrimSpace(k) == "p" {
			return strings.Join(strings.Fields(v), "")
		}
	}
	return ""
}

func canonical(name string) string { return strings.TrimSuffix(strings.ToLower(name), ".") }

func quoted(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = `"` + s + `"`
	}
	return out
}

func answerOf(err error) string {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return "NXDOMAIN"
	}
	return "error: " + err.Error()
}

func ms(start time.Time) float64 {
	return float64(time.Since(start).Microseconds()) / 1000
}

// Checker checks the domains not checked for Interval, every minute.
type Checker struct {
	Pool     *pgxpool.Pool
	Resolver Resolver
	Hostname string
	Log      *slog.Logger
	Interval time.Duration
	Now      func() time.Time
}

// Once checks up to 50 domains that are due.
func (c *Checker) Once(ctx context.Context) error {
	now := c.Now()
	due, err := store.New(c.Pool).ListDomainsDue(ctx, store.ListDomainsDueParams{Before: pgtype.Timestamptz{Time: now.Add(-c.Interval), Valid: true}, Max: 50})
	if err != nil {
		return err
	}
	for _, d := range due {
		if _, err := Check(ctx, c.Pool, c.Resolver, d, c.Hostname, now); err != nil {
			return fmt.Errorf("domains: check %s: %w", d.Name, err)
		}
	}
	return nil
}
