package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/store"
)

// dmarcFilter reads the window, domain and limit of a DMARC listing.
func dmarcFilter(window *DmarcWindow, domain *DmarcDomain, limit *int, now time.Time) (DmarcWindow, time.Time, pgtype.UUID, int32, error) {
	if err := checkEnum(window, "window must be one of 7d, 30d"); err != nil {
		return "", time.Time{}, pgtype.UUID{}, 0, err
	}
	if err := check(limit == nil || (*limit >= 1 && *limit <= 500), "limit must be between 1 and 500"); err != nil {
		return "", time.Time{}, pgtype.UUID{}, 0, err
	}
	w, days := DmarcWindowN7d, 7
	if window != nil && *window == DmarcWindowN30d {
		w, days = DmarcWindowN30d, 30
	}
	var id pgtype.UUID
	if domain != nil {
		parsed, err := uuid.Parse(*domain)
		if err != nil {
			return "", time.Time{}, pgtype.UUID{}, 0, badRequest("domain must be a domain id")
		}
		id = pgtype.UUID{Bytes: parsed, Valid: true}
	}
	n := 100
	if limit != nil {
		n = *limit
	}
	return w, now.Add(-time.Duration(days) * 24 * time.Hour).UTC(), id, int32(n), nil //nolint:gosec // G115: n is at most 500
}

// dmarcEvidence classifies one share of a source's mail and names its
// sender and, when it is non-compliant, its fix.
func dmarcEvidence(ours bool, ptr *string, confirmed, passed, signed, forwarded, aligned, googleKey bool) (dmarc.Class, dmarc.Fix, *dmarc.Sender) {
	var sender *dmarc.Sender
	if ptr != nil && confirmed {
		if s, ok := dmarc.Identify(*ptr); ok {
			sender = &s
		}
	}
	e := dmarc.Evidence{
		Passed: passed, Ours: ours, Sender: sender, ReceiverForwarded: forwarded, AfluemSigned: signed,
		AlignedSignature: aligned, GoogleDefaultKey: googleKey,
	}
	return dmarc.Classify(e), dmarc.Diagnose(e), sender
}

func addClass(c *DmarcClassCounts, class dmarc.Class, n int64) {
	switch class {
	case dmarc.Compliant:
		c.Compliant += n
	case dmarc.Forwarded:
		c.Forwarded += n
	case dmarc.NonCompliant:
		c.Noncompliant += n
	case dmarc.Threat:
		c.Threat += n
	}
}

func classCount(c DmarcClassCounts, class DmarcClass) int64 {
	switch class {
	case DmarcClassCompliant:
		return c.Compliant
	case DmarcClassForwarded:
		return c.Forwarded
	case DmarcClassNoncompliant:
		return c.Noncompliant
	default:
		return c.Threat
	}
}

// ListDmarcSources counts the messages of DMARC reports by domain and
// source IP, split into the DMARC classes.
func (s Server) ListDmarcSources(ctx context.Context, req ListDmarcSourcesRequestObject) (ListDmarcSourcesResponseObject, error) {
	w, from, domain, limit, err := dmarcFilter(req.Params.Window, req.Params.Domain, req.Params.Limit, time.Now())
	if err != nil {
		return nil, err
	}
	if err := checkEnum(req.Params.Class, "class must be one of compliant, forwarded, noncompliant, threat"); err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).DMARCSourceEvidence(ctx, store.DMARCSourceEvidenceParams{RangeFrom: ts(from), DomainID: domain})
	if err != nil {
		return nil, fmt.Errorf("dmarc sources: %w", err)
	}
	type source struct {
		DmarcSource
		orgs  map[string]bool
		fixes map[dmarc.Fix]int64
	}
	by := map[string]*source{}
	var order []string
	out := ListDmarcSources200JSONResponse{Window: w, From: from, Data: []DmarcSource{}}
	for _, r := range rows {
		k := r.DomainID.String() + "|" + r.SourceIp
		src := by[k]
		if src == nil {
			src = &source{
				DmarcSource: DmarcSource{DomainId: r.DomainID.String(), Domain: r.Domain, SourceIp: r.SourceIp, Ours: r.Ours, Ptr: r.Ptr, PtrConfirmed: r.PtrConfirmed},
				orgs:        map[string]bool{}, fixes: map[dmarc.Fix]int64{},
			}
			by[k] = src
			order = append(order, k)
		}
		class, fix, sender := dmarcEvidence(r.Ours, r.Ptr, r.PtrConfirmed, r.Passed, r.AfluemSigned, r.ReceiverForwarded, r.AlignedSignature, r.GoogleDefaultKey)
		if sender != nil {
			src.Sender = &DmarcSender{Id: sender.ID, Name: sender.Name}
		}
		addClass(&src.Classes, class, r.Messages)
		addClass(&out.Totals, class, r.Messages)
		if fix != "" {
			src.fixes[fix] += r.Messages
		}
		src.Messages += r.Messages
		if r.Passed {
			src.Passed += r.Messages
		}
		src.DkimPassed += r.DkimPassed
		src.SpfPassed += r.SpfPassed
		src.Quarantined += r.Quarantined
		src.Rejected += r.Rejected
		for _, o := range r.Reporters {
			src.orgs[o] = true
		}
		if seen := r.LastSeen.Time.UTC(); seen.After(src.LastSeen) {
			src.LastSeen = seen
		}
	}
	for _, k := range order {
		src := by[k]
		if req.Params.Class != nil && classCount(src.Classes, *req.Params.Class) == 0 {
			continue
		}
		src.Reporters = int64(len(src.orgs))
		var best dmarc.Fix
		for f, n := range src.fixes {
			if best == "" || n > src.fixes[best] || (n == src.fixes[best] && f < best) {
				best = f
			}
		}
		if best != "" {
			fix := DmarcFix(best)
			src.Fix = &fix
		}
		out.Data = append(out.Data, src.DmarcSource)
	}
	rank := func(x DmarcSource) int64 {
		if req.Params.Class != nil {
			return classCount(x.Classes, *req.Params.Class)
		}
		return x.Messages
	}
	slices.SortFunc(out.Data, func(a, b DmarcSource) int {
		return cmp.Or(cmp.Compare(rank(b), rank(a)), cmp.Compare(b.Messages, a.Messages), cmp.Compare(a.Domain, b.Domain), cmp.Compare(a.SourceIp, b.SourceIp))
	})
	if len(out.Data) > int(limit) {
		out.Data = out.Data[:limit]
	}
	return out, nil
}

// GetDmarcSeries counts the messages of DMARC reports by the UTC day a
// report's period ends in and by DMARC class, every day of the window.
func (s Server) GetDmarcSeries(ctx context.Context, req GetDmarcSeriesRequestObject) (GetDmarcSeriesResponseObject, error) {
	now := time.Now()
	w, from, domain, _, err := dmarcFilter(req.Params.Window, req.Params.Domain, nil, now)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).DMARCDailyEvidence(ctx, store.DMARCDailyEvidenceParams{RangeFrom: ts(from), DomainID: domain})
	if err != nil {
		return nil, fmt.Errorf("dmarc series: %w", err)
	}
	out := GetDmarcSeries200JSONResponse{Window: w, From: from, Data: []DmarcDay{}}
	index := map[string]int{}
	for day := from.Truncate(24 * time.Hour); !day.After(now.UTC()); day = day.AddDate(0, 0, 1) {
		index[day.Format(time.DateOnly)] = len(out.Data)
		out.Data = append(out.Data, DmarcDay{Day: openapi_types.Date{Time: day}})
	}
	for _, r := range rows {
		i, ok := index[r.Day.Time.Format(time.DateOnly)]
		if !ok {
			continue
		}
		class, _, _ := dmarcEvidence(r.Ours, r.Ptr, r.PtrConfirmed, r.Passed, r.AfluemSigned, r.ReceiverForwarded, false, false)
		c := DmarcClassCounts{}
		addClass(&c, class, r.Messages)
		d := &out.Data[i]
		d.Compliant += c.Compliant
		d.Forwarded += c.Forwarded
		d.Noncompliant += c.Noncompliant
		d.Threat += c.Threat
	}
	return out, nil
}

// ListDmarcReports lists the DMARC reports received, the latest first.
func (s Server) ListDmarcReports(ctx context.Context, req ListDmarcReportsRequestObject) (ListDmarcReportsResponseObject, error) {
	w, from, domain, limit, err := dmarcFilter(req.Params.Window, req.Params.Domain, req.Params.Limit, time.Now())
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).ListDMARCReports(ctx, store.ListDMARCReportsParams{RangeFrom: ts(from), DomainID: domain, Max: limit})
	if err != nil {
		return nil, fmt.Errorf("dmarc reports: %w", err)
	}
	out := ListDmarcReports200JSONResponse{Window: w, From: from, Data: []DmarcReport{}}
	for _, r := range rows {
		out.Data = append(out.Data, DmarcReport{
			Id: r.ID.String(), DomainId: r.DomainID.String(), Domain: r.Domain, OrgName: r.OrgName, OrgEmail: optional(r.OrgEmail),
			ReportId: r.ReportID, Begin: r.BeginAt.Time.UTC(), End: r.EndAt.Time.UTC(), Policy: r.Policy,
			Messages: r.Messages, Passed: r.Passed, ReceivedAt: r.ReceivedAt.Time.UTC(),
		})
	}
	return out, nil
}
