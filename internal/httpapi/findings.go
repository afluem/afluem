package httpapi

import (
	"context"
	"time"

	"github.com/afluem/afluem/internal/findings"
)

// ListFindings answers what needs an operator now, failing findings
// first, then warnings, the oldest first within each.
func (s Server) ListFindings(ctx context.Context, _ ListFindingsRequestObject) (ListFindingsResponseObject, error) {
	list, err := findings.List(ctx, s.pool, time.Now())
	if err != nil {
		return nil, err
	}
	out := make([]Finding, 0, len(list))
	for _, f := range list {
		out = append(out, Finding{
			Id: f.ID, Severity: FindingSeverity(f.Severity), Code: f.Code, Title: f.Title, Detail: f.Detail,
			Subject: FindingSubject{Type: f.Subject.Type, Id: f.Subject.ID, Name: f.Subject.Name}, FirstSeenAt: f.FirstSeenAt,
		})
	}
	return ListFindings200JSONResponse{Data: out}, nil
}
