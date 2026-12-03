package tlsrpt

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Limits of a received report.
const (
	MaxReportBytes = 8 << 20
	MaxPolicies    = 100
	MaxFailures    = 1000
	maxParts       = 16
)

// ErrNoReport means the message carries no TLS report.
var ErrNoReport = errors.New("tlsrpt: no TLS report in the message")

// Address is where the instance takes the TLS reports about mail to its
// own inbound.
func Address(hostname string) string { return "tlsrpt@" + hostname }

// Parse reads the reports a message carries (RFC 8460 section 5.3): as
// its body or as attachments, each JSON or gzipped JSON.
func Parse(r io.Reader) ([]Report, error) {
	msg, err := mail.ReadMessage(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("tlsrpt: message: %w", err)
	}
	var out []Report
	parts := 0
	err = walk(msg.Header, msg.Body, &parts, func(b []byte) error {
		rep, ok, err := unpack(b)
		if ok {
			out = append(out, rep)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNoReport
	}
	return out, nil
}

type header interface{ Get(string) string }

func walk(h header, body io.Reader, parts *int, leaf func([]byte) error) error {
	*parts++
	if *parts > maxParts {
		return fmt.Errorf("tlsrpt: more than %d MIME parts", maxParts)
	}
	media, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err == nil && strings.HasPrefix(media, "multipart/") {
		mr := multipart.NewReader(body, params["boundary"])
		for {
			p, err := mr.NextRawPart()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("tlsrpt: MIME part: %w", err)
			}
			if err := walk(p.Header, p, parts, leaf); err != nil {
				return err
			}
		}
	}
	if strings.HasPrefix(media, "message/") || strings.HasPrefix(media, "text/") {
		return nil
	}
	dec := body
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "base64":
		dec = base64.NewDecoder(base64.StdEncoding, body)
	case "quoted-printable":
		dec = quotedprintable.NewReader(body)
	}
	raw, err := readAtMost(dec)
	if err != nil {
		return err
	}
	return leaf(raw)
}

// unpack reads the report in one part by its first bytes; a part that is
// neither gzip nor a JSON object holds none.
func unpack(b []byte) (Report, bool, error) {
	if bytes.HasPrefix(b, []byte{0x1f, 0x8b}) {
		gr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return Report{}, false, fmt.Errorf("tlsrpt: gzip: %w", err)
		}
		raw, err := readAtMost(gr)
		if err != nil {
			return Report{}, false, err
		}
		b = raw
	}
	if !bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) {
		return Report{}, false, nil
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return Report{}, false, fmt.Errorf("tlsrpt: JSON: %w", err)
	}
	switch {
	case r.OrganizationName == "" || r.ReportID == "":
		return Report{}, false, errors.New("tlsrpt: a report without organization-name or report-id")
	case r.DateRange.Start.IsZero() || r.DateRange.End.Before(r.DateRange.Start):
		return Report{}, false, errors.New("tlsrpt: a report without a valid date-range")
	case len(r.Policies) > MaxPolicies:
		return Report{}, false, fmt.Errorf("tlsrpt: a report with more than %d policies", MaxPolicies)
	}
	for i := range r.Policies {
		p := &r.Policies[i]
		if p.Summary.Successful < 0 || p.Summary.Failed < 0 {
			return Report{}, false, errors.New("tlsrpt: a negative session count")
		}
		if len(p.FailureDetails) > MaxFailures {
			p.FailureDetails = p.FailureDetails[:MaxFailures]
		}
	}
	return r, true, nil
}

func readAtMost(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxReportBytes+1))
	if err != nil {
		return nil, fmt.Errorf("tlsrpt: read: %w", err)
	}
	if len(b) > MaxReportBytes {
		return nil, fmt.Errorf("tlsrpt: a report is over %d bytes", MaxReportBytes)
	}
	return b, nil
}

// Store stores the policies of the reports that are about the instance's
// own inbound, the hostname or bounce.<domain> of a domain known reports,
// and returns how many reports it stored. A report about none of them, or
// one already stored, is skipped.
func Store(ctx context.Context, pool *pgxpool.Pool, hostname string, known func(context.Context, string) (bool, error), reports []Report, now time.Time) (int, error) {
	stored := 0
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		for _, r := range reports {
			var ours []PolicyResult
			for _, p := range r.Policies {
				ok, err := inbound(ctx, hostname, known, p.Policy.Domain)
				if err != nil {
					return err
				}
				if ok {
					ours = append(ours, p)
				}
			}
			if len(ours) == 0 {
				continue
			}
			id, err := q.InsertReceivedTLSReport(ctx, store.InsertReceivedTLSReportParams{
				OrgName: r.OrganizationName, Contact: r.ContactInfo, ReportID: r.ReportID,
				BeginAt: at(r.DateRange.Start), EndAt: at(r.DateRange.End), ReceivedAt: at(now),
			})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return fmt.Errorf("tlsrpt: store the report: %w", err)
			}
			for _, p := range ours {
				failures, err := json.Marshal(nonNil(p.FailureDetails))
				if err != nil {
					return err
				}
				err = q.InsertReceivedTLSPolicy(ctx, store.InsertReceivedTLSPolicyParams{
					ReportID: id, PolicyType: p.Policy.Type, PolicyDomain: domainName(p.Policy.Domain),
					Successful: p.Summary.Successful, Failed: p.Summary.Failed, Failures: failures,
				})
				if err != nil {
					return fmt.Errorf("tlsrpt: store a policy: %w", err)
				}
			}
			stored++
		}
		return nil
	})
	return stored, err
}

// inbound reports whether a policy domain is the hostname or the return
// path of a known domain.
func inbound(ctx context.Context, hostname string, known func(context.Context, string) (bool, error), domain string) (bool, error) {
	d := domainName(domain)
	if d == domainName(hostname) {
		return true, nil
	}
	name, ok := strings.CutPrefix(d, "bounce.")
	if !ok || name == "" || known == nil {
		return false, nil
	}
	return known(ctx, name)
}

func domainName(s string) string {
	b := []byte(strings.TrimSuffix(strings.TrimSpace(s), "."))
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func nonNil(f []Failure) []Failure {
	if f == nil {
		return []Failure{}
	}
	return f
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
