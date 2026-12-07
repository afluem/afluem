package httpapi

import (
	"context"
	"time"

	"github.com/afluem/afluem/internal/tlsrpt"
)

// ListTlsReports lists the TLS reports received about the instance's
// inbound, the latest first, each with its policies.
func (s Server) ListTlsReports(ctx context.Context, req ListTlsReportsRequestObject) (ListTlsReportsResponseObject, error) {
	w, from, _, err := dmarcFilter(req.Params.Window, nil, time.Now())
	if err != nil {
		return nil, err
	}
	offset, limit, err := page(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	reports, hasMore, err := tlsrpt.ListReceived(ctx, s.pool, from, offset, limit)
	if err != nil {
		return nil, err
	}
	resp := ListTlsReports200JSONResponse{Window: w, From: from, Data: []TlsReport{}, HasMore: hasMore}
	if hasMore {
		resp.NextCursor = nextCursor(offset + limit)
	}
	for _, r := range reports {
		ps := []TlsReportPolicy{}
		for _, p := range r.Policies {
			out := TlsReportPolicy{PolicyType: p.PolicyType, PolicyDomain: p.PolicyDomain, Successful: p.Successful, Failed: p.Failed, Failures: []TlsReportFailure{}}
			for _, f := range p.Failures {
				out.Failures = append(out.Failures, TlsReportFailure{
					ResultType: f.ResultType, FailedSessionCount: f.FailedSessionCount,
					SendingMtaIp: optional(f.SendingMTAIP), ReceivingMxHostname: optional(f.ReceivingMXHostname),
					ReceivingIp: optional(f.ReceivingIP), FailureReasonCode: optional(f.FailureReasonCode),
				})
			}
			ps = append(ps, out)
		}
		resp.Data = append(resp.Data, TlsReport{
			Id: r.ID.String(), OrgName: r.OrgName, Contact: optional(r.Contact), ReportId: r.ReportID,
			Begin: r.BeginAt.Time.UTC(), End: r.EndAt.Time.UTC(), ReceivedAt: r.ReceivedAt.Time.UTC(), Policies: ps,
		})
	}
	return resp, nil
}
