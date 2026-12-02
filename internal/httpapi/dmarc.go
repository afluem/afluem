package httpapi

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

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

// ListDmarcSources counts the messages of DMARC reports by domain and
// source IP.
func (s Server) ListDmarcSources(ctx context.Context, req ListDmarcSourcesRequestObject) (ListDmarcSourcesResponseObject, error) {
	w, from, domain, limit, err := dmarcFilter(req.Params.Window, req.Params.Domain, req.Params.Limit, time.Now())
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).DMARCSources(ctx, store.DMARCSourcesParams{RangeFrom: ts(from), DomainID: domain, Max: limit})
	if err != nil {
		return nil, fmt.Errorf("dmarc sources: %w", err)
	}
	out := ListDmarcSources200JSONResponse{Window: w, From: from, Data: []DmarcSource{}}
	for _, r := range rows {
		out.Data = append(out.Data, DmarcSource{
			DomainId: r.DomainID.String(), Domain: r.Domain, SourceIp: r.SourceIp, Ours: r.Ours,
			Messages: r.Messages, Passed: r.Passed, DkimPassed: r.DkimPassed, SpfPassed: r.SpfPassed,
			Quarantined: r.Quarantined, Rejected: r.Rejected, Reporters: r.Reporters, LastSeen: r.LastSeen.Time.UTC(),
		})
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
