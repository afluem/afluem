package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/tlsrpt"
)

// ListTlsReports lists the TLS reports received about the instance's
// inbound, the latest first, each with its policies.
func (s Server) ListTlsReports(ctx context.Context, req ListTlsReportsRequestObject) (ListTlsReportsResponseObject, error) {
	w, from, _, limit, err := dmarcFilter(req.Params.Window, nil, req.Params.Limit, time.Now())
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	rows, err := q.ListReceivedTLSReports(ctx, store.ListReceivedTLSReportsParams{RangeFrom: ts(from), Max: limit})
	if err != nil {
		return nil, fmt.Errorf("tls reports: %w", err)
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	policies, err := q.ListReceivedTLSPolicies(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("tls reports: policies: %w", err)
	}
	byReport := map[pgtype.UUID][]TlsReportPolicy{}
	for _, p := range policies {
		var failures []tlsrpt.Failure
		if err := json.Unmarshal(p.Failures, &failures); err != nil {
			return nil, fmt.Errorf("tls reports: failures: %w", err)
		}
		out := TlsReportPolicy{PolicyType: p.PolicyType, PolicyDomain: p.PolicyDomain, Successful: p.Successful, Failed: p.Failed, Failures: []TlsReportFailure{}}
		for _, f := range failures {
			out.Failures = append(out.Failures, TlsReportFailure{
				ResultType: f.ResultType, FailedSessionCount: f.FailedSessionCount,
				SendingMtaIp: optional(f.SendingMTAIP), ReceivingMxHostname: optional(f.ReceivingMXHostname),
				ReceivingIp: optional(f.ReceivingIP), FailureReasonCode: optional(f.FailureReasonCode),
			})
		}
		byReport[p.ReportID] = append(byReport[p.ReportID], out)
	}
	resp := ListTlsReports200JSONResponse{Window: w, From: from, Data: []TlsReport{}}
	for _, r := range rows {
		ps := byReport[r.ID]
		if ps == nil {
			ps = []TlsReportPolicy{}
		}
		resp.Data = append(resp.Data, TlsReport{
			Id: r.ID.String(), OrgName: r.OrgName, Contact: optional(r.Contact), ReportId: r.ReportID,
			Begin: r.BeginAt.Time.UTC(), End: r.EndAt.Time.UTC(), ReceivedAt: r.ReceivedAt.Time.UTC(), Policies: ps,
		})
	}
	return resp, nil
}
