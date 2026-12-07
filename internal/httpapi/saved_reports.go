package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/afluem/afluem/internal/reports"
	"github.com/afluem/afluem/internal/store"
)

// builtinReports are the reports every instance has, under fixed ids;
// they do not change and can be saved as a copy.
var builtinReports = []struct {
	id, name, description, definition string
}{
	{"00000000-0000-7000-8000-000000000001", "Deliveries by mailbox", "What each mailbox did with the mail of the last 7 days, against the 7 before.",
		`{"dataset":"deliveries","metrics":["sent","delivered_rate","deferred_rate","returned_rate","latency_p95"],"dimensions":["mailbox"],"window":"7d","compare":"previous_period"}`},
	{"00000000-0000-7000-8000-000000000002", "Returned by cause", "Returns of the last 30 days by day, split by recipient, policy and expiry.",
		`{"dataset":"deliveries","metrics":["returned","returned_recipient","returned_policy","returned_expired","returned_rate"],"granularity":"day","window":"30d"}`},
	{"00000000-0000-7000-8000-000000000003", "Deferrals by reply code", "The 4xx replies of the last 7 days by code and mailbox.",
		`{"dataset":"replies","metrics":["attempts"],"dimensions":["code","mailbox"],"window":"7d","filters":{"code":["4xx"]},"limit":20}`},
	{"00000000-0000-7000-8000-000000000004", "TLS by mailbox", "The share of deliveries over TLS of the last 30 days by mailbox.",
		`{"dataset":"deliveries","metrics":["tls_rate","delivered_tls"],"dimensions":["mailbox"],"window":"30d"}`},
	{"00000000-0000-7000-8000-000000000005", "DMARC pass rate by source", "The addresses that sent mail as the instance's domains in the last 30 days, the least passing first.",
		`{"dataset":"dmarc","metrics":["passed_rate","messages"],"dimensions":["source_ip"],"window":"30d","sort":{"metric":"passed_rate","order":"asc"}}`},
}

func builtin(id string) (SavedReport, bool) {
	for _, b := range builtinReports {
		if b.id != id {
			continue
		}
		var def ReportQuery
		if err := json.Unmarshal([]byte(b.definition), &def); err != nil {
			panic(fmt.Sprintf("built-in report %s: %v", id, err))
		}
		return SavedReport{Id: b.id, Name: b.name, Description: b.description, Definition: def, Shared: true, Builtin: true}, true
	}
	return SavedReport{}, false
}

func sessionUser(ctx context.Context) store.User {
	user, _ := ctx.Value(userContext{}).(store.User)
	return user
}

func savedReportOf(user store.User, r reports.Saved) (SavedReport, error) {
	var def ReportQuery
	if err := json.Unmarshal(r.Definition, &def); err != nil {
		return SavedReport{}, fmt.Errorf("saved report %s: definition: %w", r.ID, err)
	}
	out := SavedReport{
		Id: r.ID.String(), Name: r.Name, Description: r.Description, Definition: def, Shared: r.Shared,
		Editable: reports.Editable(user, r), CreatedAt: &r.CreatedAt.Time, UpdatedAt: &r.UpdatedAt.Time,
	}
	if r.AuthorName != "" {
		out.Author = &r.AuthorName
	}
	return out, nil
}

// checkDefinition validates a stored definition.
func checkDefinition(b []byte) error {
	var def ReportQuery
	if err := json.Unmarshal(b, &def); err != nil {
		return err
	}
	d, err := definitionOf(def)
	if err != nil {
		return err
	}
	return reportError(reports.Validate(d))
}

// savedError answers an error of reports about a saved report.
func savedError(err error) error {
	if bad, ok := errors.AsType[reports.InvalidSaved](err); ok {
		return badRequest(bad.Error())
	}
	switch {
	case errors.Is(err, reports.ErrNoReport):
		return problem{http.StatusNotFound, "", "no such report"}
	case errors.Is(err, reports.ErrNotEditable):
		return problem{http.StatusForbidden, codeAdminRequired, err.Error()[len("reports: "):]}
	case errors.Is(err, reports.ErrFull):
		return problem{http.StatusConflict, "", err.Error()[len("reports: "):]}
	}
	return err
}

// ListReports lists the built-in reports, then the shared and the
// caller's own by name.
func (s Server) ListReports(ctx context.Context, _ ListReportsRequestObject) (ListReportsResponseObject, error) {
	user := sessionUser(ctx)
	out := ListReports200JSONResponse{Data: []SavedReport{}}
	for _, b := range builtinReports {
		r, _ := builtin(b.id)
		out.Data = append(out.Data, r)
	}
	rows, err := reports.ListSaved(ctx, s.pool, user)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		r, err := savedReportOf(user, row)
		if err != nil {
			return nil, err
		}
		out.Data = append(out.Data, r)
	}
	return out, nil
}

// CreateReport saves a report for the caller.
func (s Server) CreateReport(ctx context.Context, req CreateReportRequestObject) (CreateReportResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("the body must be a report to save")
	}
	def, err := json.Marshal(b.Definition)
	if err != nil {
		return nil, err
	}
	user := sessionUser(ctx)
	r, err := reports.Save(ctx, s.pool, user, b.Name, store.Deref(b.Description), def, b.Shared != nil && *b.Shared, checkDefinition, time.Now())
	if err != nil {
		return nil, savedError(err)
	}
	out, err := savedReportOf(user, r)
	if err != nil {
		return nil, err
	}
	return CreateReport201JSONResponse(out), nil
}

// GetReport shows a built-in report, or a saved one the caller may see.
func (s Server) GetReport(ctx context.Context, req GetReportRequestObject) (GetReportResponseObject, error) {
	if r, ok := builtin(req.Id); ok {
		return GetReport200JSONResponse(r), nil
	}
	user := sessionUser(ctx)
	r, err := reports.GetSaved(ctx, s.pool, req.Id, user)
	if err != nil {
		return nil, savedError(err)
	}
	out, err := savedReportOf(user, r)
	if err != nil {
		return nil, err
	}
	return GetReport200JSONResponse(out), nil
}

var errBuiltin = problem{http.StatusConflict, "", "a built-in report does not change; save a copy"}

// UpdateReport changes the fields sent.
func (s Server) UpdateReport(ctx context.Context, req UpdateReportRequestObject) (UpdateReportResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("the body must hold the fields to change")
	}
	if _, ok := builtin(req.Id); ok {
		return nil, errBuiltin
	}
	change := reports.Change{Name: b.Name, Description: b.Description, Shared: b.Shared}
	if b.Definition != nil {
		def, err := json.Marshal(*b.Definition)
		if err != nil {
			return nil, err
		}
		change.Definition = def
	}
	user := sessionUser(ctx)
	r, err := reports.Update(ctx, s.pool, req.Id, user, change, checkDefinition, time.Now())
	if err != nil {
		return nil, savedError(err)
	}
	out, err := savedReportOf(user, r)
	if err != nil {
		return nil, err
	}
	return UpdateReport200JSONResponse(out), nil
}

// DeleteReport deletes a saved report the caller may change.
func (s Server) DeleteReport(ctx context.Context, req DeleteReportRequestObject) (DeleteReportResponseObject, error) {
	if _, ok := builtin(req.Id); ok {
		return nil, errBuiltin
	}
	if err := reports.Delete(ctx, s.pool, req.Id, sessionUser(ctx)); err != nil {
		return nil, savedError(err)
	}
	return DeleteReport204Response{}, nil
}

// RunReport runs a built-in report or a saved one the caller may see.
func (s Server) RunReport(ctx context.Context, req RunReportRequestObject) (RunReportResponseObject, error) {
	_, res, err := s.runSaved(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return RunReport200JSONResponse(res), nil
}
