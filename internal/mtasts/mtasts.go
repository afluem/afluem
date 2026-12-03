// Package mtasts finds the SMTP MTA Strict Transport Security policy
// (RFC 8461) of a recipient domain: the _mta-sts TXT record announces a
// policy, the policy file at https://mta-sts.<domain>/.well-known/mta-sts.txt
// names the MX hosts that present a valid certificate, and a policy in
// enforce mode forbids delivery to any other host or without TLS.
package mtasts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Mode is how a sender applies a policy.
type Mode string

// The modes of RFC 8461 section 5.
const (
	ModeEnforce Mode = "enforce"
	ModeTesting Mode = "testing"
	ModeNone    Mode = "none"
)

// MaxPolicyBytes is the largest policy file read.
const MaxPolicyBytes = 64 << 10

// MaxAge is the longest a policy may be cached, as RFC 8461 bounds max_age.
const MaxAge = 31557600 * time.Second

// FetchTimeout bounds the HTTPS request for a policy file.
const FetchTimeout = 30 * time.Second

// Policy is one domain's policy.
type Policy struct {
	ID     string
	Mode   Mode
	MX     []string
	MaxAge time.Duration
}

// Enforced reports whether the policy forbids delivery without a valid
// certificate on a host it names.
func (p *Policy) Enforced() bool { return p != nil && p.Mode == ModeEnforce }

// Matches reports whether host is one of the policy's MX patterns: a name,
// or *. and a name that matches one more label on the left. Names compare
// without ASCII case, as in DNS (RFC 4343): a non-ASCII byte matches only
// itself.
func (p *Policy) Matches(host string) bool {
	host = lowerASCII(strings.TrimSuffix(host, "."))
	for _, pattern := range p.MX {
		pattern = lowerASCII(pattern)
		if suffix, ok := strings.CutPrefix(pattern, "*."); ok {
			label, rest, found := strings.Cut(host, ".")
			if found && label != "" && rest == suffix {
				return true
			}
			continue
		}
		if host == pattern {
			return true
		}
	}
	return false
}

var recordID = regexp.MustCompile(`^[A-Za-z0-9]{1,32}$`)

// RecordID is the id of the one v=STSv1 record among the TXT records of
// _mta-sts.<domain>; ok is false when there is none, more than one, or
// the one is invalid, which RFC 8461 treats as no policy.
func RecordID(records []string) (id string, ok bool) {
	var found []string
	for _, r := range records {
		if strings.HasPrefix(r, "v=STSv1;") || r == "v=STSv1" {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		return "", false
	}
	for _, field := range strings.Split(found[0], ";")[1:] {
		k, v, _ := strings.Cut(strings.TrimSpace(field), "=")
		if k == "id" {
			id = v
		}
	}
	return id, recordID.MatchString(id)
}

// ParsePolicy reads a policy file: key: value lines with version STSv1,
// a mode, max_age and, other than in mode none, one mx line or more.
func ParsePolicy(id, body string) (Policy, error) {
	p := Policy{ID: id}
	version, age := "", ""
	for line := range strings.SplitSeq(body, "\n") {
		k, v, ok := strings.Cut(strings.TrimRight(line, "\r"), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "version":
			version = v
		case "mode":
			p.Mode = Mode(v)
		case "max_age":
			age = v
		case "mx":
			p.MX = append(p.MX, v)
		}
	}
	if version != "STSv1" {
		return Policy{}, fmt.Errorf("mta-sts: version is %q, want STSv1", version)
	}
	switch p.Mode {
	case ModeEnforce, ModeTesting:
		if len(p.MX) == 0 {
			return Policy{}, errors.New("mta-sts: the policy names no mx")
		}
	case ModeNone:
	default:
		return Policy{}, fmt.Errorf("mta-sts: mode is %q, want enforce, testing or none", p.Mode)
	}
	seconds, err := strconv.ParseInt(age, 10, 64)
	if err != nil || seconds < 0 || time.Duration(seconds)*time.Second > MaxAge {
		return Policy{}, fmt.Errorf("mta-sts: max_age is %q, want 0 to %d", age, int64(MaxAge.Seconds()))
	}
	p.MaxAge = time.Duration(seconds) * time.Second
	return p, nil
}

// Resolver reads TXT records.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Policies finds and caches policies in the database, so every worker
// shares them.
type Policies struct {
	Pool     *pgxpool.Pool
	Resolver Resolver
	// Client fetches policy files; it must verify certificates and not
	// follow redirects.
	Client *http.Client
	Now    func() time.Time
}

// Lookup is the policy of domain, or nil when it has none. A cached
// policy stands while the TXT record keeps its id, while the record
// cannot be read, and while a changed policy cannot be fetched.
func (p *Policies) Lookup(ctx context.Context, domain string) (*Policy, error) {
	domain = lowerASCII(strings.TrimSuffix(domain, "."))
	now := p.Now()
	q := store.New(p.Pool)
	row, err := q.GetMTASTSPolicy(ctx, store.GetMTASTSPolicyParams{Domain: domain, Now: pgtype.Timestamptz{Time: now, Valid: true}})
	var cached *Policy
	switch {
	case err == nil:
		cached = &Policy{ID: row.PolicyID, Mode: Mode(row.Mode), MX: row.Mx, MaxAge: time.Duration(row.MaxAgeSeconds) * time.Second}
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, fmt.Errorf("mta-sts: cached policy: %w", err)
	}
	records, err := p.Resolver.LookupTXT(ctx, "_mta-sts."+domain)
	id, ok := RecordID(records)
	if err != nil || !ok || (cached != nil && cached.ID == id) {
		return cached, nil
	}
	fetched, err := p.fetch(ctx, domain, id)
	if err != nil {
		return cached, nil //nolint:nilerr // RFC 8461 5.1: a failed fetch keeps the cached policy, or none
	}
	if err := q.PutMTASTSPolicy(ctx, store.PutMTASTSPolicyParams{
		Domain: domain, PolicyID: fetched.ID, Mode: string(fetched.Mode), Mx: append([]string{}, fetched.MX...),
		MaxAgeSeconds: int32(fetched.MaxAge.Seconds()), FetchedAt: pgtype.Timestamptz{Time: now, Valid: true},
		ExpiresAt: pgtype.Timestamptz{Time: now.Add(fetched.MaxAge), Valid: true},
	}); err != nil {
		return nil, fmt.Errorf("mta-sts: cache the policy: %w", err)
	}
	return &fetched, nil
}

func (p *Policies) fetch(ctx context.Context, domain, id string) (Policy, error) {
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+net.JoinHostPort("mta-sts."+domain, "443")+"/.well-known/mta-sts.txt", nil)
	if err != nil {
		return Policy{}, err
	}
	res, err := p.Client.Do(req)
	if err != nil {
		return Policy{}, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return Policy{}, fmt.Errorf("mta-sts: policy answered %d", res.StatusCode)
	}
	if media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); media != "text/plain" {
		return Policy{}, fmt.Errorf("mta-sts: policy is %q, want text/plain", media)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxPolicyBytes+1))
	if err != nil {
		return Policy{}, err
	}
	if len(body) > MaxPolicyBytes {
		return Policy{}, fmt.Errorf("mta-sts: policy over %d bytes", MaxPolicyBytes)
	}
	return ParsePolicy(id, string(body))
}

// lowerASCII maps A-Z to a-z and leaves every other byte as it is.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
