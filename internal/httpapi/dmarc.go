package httpapi

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/afluem/afluem/internal/dmarc"
)

// dmarcFilter reads the window and domain of a DMARC listing.
func dmarcFilter(window *DmarcWindow, domain *DmarcDomain, now time.Time) (DmarcWindow, time.Time, pgtype.UUID, error) {
	if err := checkEnum(window, "window must be one of 7d, 30d"); err != nil {
		return "", time.Time{}, pgtype.UUID{}, err
	}
	w, days := DmarcWindowN7d, 7
	if window != nil && *window == DmarcWindowN30d {
		w, days = DmarcWindowN30d, 30
	}
	var id pgtype.UUID
	if domain != nil {
		parsed, err := uuid.Parse(*domain)
		if err != nil {
			return "", time.Time{}, pgtype.UUID{}, badRequest("domain must be a domain id")
		}
		id = pgtype.UUID{Bytes: parsed, Valid: true}
	}
	return w, now.Add(-time.Duration(days) * 24 * time.Hour).UTC(), id, nil
}

func classCounts(c dmarc.Counts) DmarcClassCounts {
	return DmarcClassCounts{Compliant: c[dmarc.Compliant], Forwarded: c[dmarc.Forwarded], Noncompliant: c[dmarc.NonCompliant], Threat: c[dmarc.Threat]}
}

// ListDmarcSources counts the messages of DMARC reports by domain and
// source IP, split into the DMARC classes.
func (s Server) ListDmarcSources(ctx context.Context, req ListDmarcSourcesRequestObject) (ListDmarcSourcesResponseObject, error) {
	w, from, domain, err := dmarcFilter(req.Params.Window, req.Params.Domain, time.Now())
	if err != nil {
		return nil, err
	}
	offset, limit, err := page(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	if err := checkEnum(req.Params.Class, "class must be one of compliant, forwarded, noncompliant, threat"); err != nil {
		return nil, err
	}
	var class dmarc.Class
	if req.Params.Class != nil {
		class = dmarc.Class(*req.Params.Class)
	}
	sources, totals, err := dmarc.Sources(ctx, s.pool, from, domain, class)
	if err != nil {
		return nil, err
	}
	out := ListDmarcSources200JSONResponse{Window: w, From: from, Data: []DmarcSource{}, Totals: classCounts(totals)}
	sources = sources[min(offset, len(sources)):]
	if len(sources) > limit {
		sources = sources[:limit]
		out.HasMore, out.NextCursor = true, nextCursor(offset+limit)
	}
	for _, src := range sources {
		row := DmarcSource{
			DomainId: src.DomainID.String(), Domain: src.Domain, SourceIp: src.SourceIP, Ours: src.Ours, Ptr: src.Ptr, PtrConfirmed: src.PtrConfirmed,
			Classes: classCounts(src.Classes), Messages: src.Messages, Passed: src.Passed, DkimPassed: src.DKIMPassed, SpfPassed: src.SPFPassed,
			Quarantined: src.Quarantined, Rejected: src.Rejected, Reporters: src.Reporters, LastSeenAt: src.LastSeenAt,
		}
		if src.Sender != nil {
			row.Sender = &DmarcSender{Id: src.Sender.ID, Name: src.Sender.Name}
		}
		if src.Fix != "" {
			fix := DmarcFix(src.Fix)
			row.Fix = &fix
		}
		out.Data = append(out.Data, row)
	}
	return out, nil
}

// GetDmarcSeries counts the messages of DMARC reports by the UTC day a
// report's period ends in and by DMARC class, every day of the window.
func (s Server) GetDmarcSeries(ctx context.Context, req GetDmarcSeriesRequestObject) (GetDmarcSeriesResponseObject, error) {
	now := time.Now()
	w, from, domain, err := dmarcFilter(req.Params.Window, req.Params.Domain, now)
	if err != nil {
		return nil, err
	}
	days, err := dmarc.Series(ctx, s.pool, from, now, domain)
	if err != nil {
		return nil, err
	}
	out := GetDmarcSeries200JSONResponse{Window: w, From: from, Data: make([]DmarcDay, 0, len(days))}
	for _, d := range days {
		c := classCounts(d.Classes)
		out.Data = append(out.Data, DmarcDay{Day: openapi_types.Date{Time: d.Day}, Compliant: c.Compliant, Forwarded: c.Forwarded, Noncompliant: c.Noncompliant, Threat: c.Threat})
	}
	return out, nil
}

// ListDmarcReports lists the DMARC reports received, the latest first.
func (s Server) ListDmarcReports(ctx context.Context, req ListDmarcReportsRequestObject) (ListDmarcReportsResponseObject, error) {
	w, from, domain, err := dmarcFilter(req.Params.Window, req.Params.Domain, time.Now())
	if err != nil {
		return nil, err
	}
	offset, limit, err := page(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	rows, more, err := dmarc.Reports(ctx, s.pool, from, domain, offset, limit)
	if err != nil {
		return nil, err
	}
	out := ListDmarcReports200JSONResponse{Window: w, From: from, Data: []DmarcReport{}}
	if more {
		out.HasMore, out.NextCursor = true, nextCursor(offset+limit)
	}
	for _, r := range rows {
		out.Data = append(out.Data, DmarcReport{
			Id: r.ID.String(), DomainId: r.DomainID.String(), Domain: r.Domain, OrgName: r.OrgName, OrgEmail: optional(r.OrgEmail),
			ReportId: r.ReportID, Begin: r.BeginAt.Time.UTC(), End: r.EndAt.Time.UTC(), Policy: r.Policy,
			Messages: r.Messages, Passed: r.Passed, ReceivedAt: r.ReceivedAt.Time.UTC(),
		})
	}
	return out, nil
}
