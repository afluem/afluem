package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/reports"
	"github.com/afluem/afluem/internal/store"
)

// maxSavedReports is the most reports an instance saves.
const maxSavedReports = 500

const builtinPrefix = "builtin-"

// builtinReports are the reports every instance has; they do not change
// and can be saved as a copy.
var builtinReports = []struct {
	slug, name, description, definition string
}{
	{"deliveries-by-provider", "Deliveries by provider", "What each mailbox provider did with the mail of the last 7 days, against the 7 before.",
		`{"dataset":"deliveries","metrics":["sent","delivered_rate","deferred_rate","returned_rate","latency_p95"],"dimensions":["provider"],"window":"7d","compare":"previous_period"}`},
	{"returned-by-cause", "Returned by cause", "Returns of the last 30 days by day, split by recipient, policy and expiry.",
		`{"dataset":"deliveries","metrics":["returned","returned_recipient","returned_policy","returned_expired","returned_rate"],"granularity":"day","window":"30d"}`},
	{"deferrals-by-reply-code", "Deferrals by reply code", "The 4xx replies of the last 7 days by code and provider.",
		`{"dataset":"replies","metrics":["attempts"],"dimensions":["code","provider"],"window":"7d","filters":{"code":["4xx"]},"limit":20}`},
	{"tls-by-provider", "TLS by provider", "The share of deliveries over TLS of the last 30 days by mailbox provider.",
		`{"dataset":"deliveries","metrics":["tls_rate","delivered_tls"],"dimensions":["provider"],"window":"30d"}`},
	{"dmarc-pass-by-source", "DMARC pass rate by source", "The addresses that sent mail as the instance's domains in the last 30 days, the least passing first.",
		`{"dataset":"dmarc","metrics":["passed_rate","messages"],"dimensions":["source_ip"],"window":"30d","sort":{"metric":"passed_rate","order":"asc"}}`},
}

func builtin(slug string) (SavedReport, bool) {
	for _, b := range builtinReports {
		if b.slug != slug {
			continue
		}
		var def ReportQuery
		if err := json.Unmarshal([]byte(b.definition), &def); err != nil {
			panic(fmt.Sprintf("built-in report %s: %v", slug, err))
		}
		return SavedReport{Id: builtinPrefix + b.slug, Name: b.name, Description: b.description, Definition: def, Shared: true, Builtin: true}, true
	}
	return SavedReport{}, false
}

func sessionUser(ctx context.Context) store.User {
	user, _ := ctx.Value(userContext{}).(store.User)
	return user
}

// editable says whether user may change and delete r: its author, or an
// admin when it is shared.
func editable(user store.User, r store.GetSavedReportRow) bool {
	return user.ID.Valid && (r.CreatedBy == user.ID || (r.Shared && user.Role == string(UserRoleAdmin)))
}

func savedReportOf(user store.User, r store.GetSavedReportRow) (SavedReport, error) {
	var def ReportQuery
	if err := json.Unmarshal(r.Definition, &def); err != nil {
		return SavedReport{}, fmt.Errorf("saved report %s: definition: %w", r.ID, err)
	}
	out := SavedReport{
		Id: r.ID.String(), Name: r.Name, Description: r.Description, Definition: def, Shared: r.Shared,
		Editable: editable(user, r), CreatedAt: &r.CreatedAt.Time, UpdatedAt: &r.UpdatedAt.Time,
	}
	if r.AuthorName != "" {
		out.Author = &r.AuthorName
	}
	return out, nil
}

var errNoReport = problem{http.StatusNotFound, "no such report"}

// savedReport reads the report id that user may see: its own, or a
// shared one.
func (s Server) savedReport(ctx context.Context, user store.User, id string) (store.GetSavedReportRow, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return store.GetSavedReportRow{}, errNoReport
	}
	r, err := store.New(s.pool).GetSavedReport(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !r.Shared && r.CreatedBy != user.ID {
		return store.GetSavedReportRow{}, errNoReport
	}
	if err != nil {
		return store.GetSavedReportRow{}, fmt.Errorf("saved report: %w", err)
	}
	return r, nil
}

// checkSaved validates what a saved report holds.
func checkSaved(name, description string, def ReportQuery) error {
	if strings.TrimSpace(name) == "" || len(name) > 100 {
		return badRequest("name must hold 1 to 100 characters")
	}
	if len(description) > 500 {
		return badRequest("description holds at most 500 characters")
	}
	d, err := definitionOf(def)
	if err != nil {
		return err
	}
	return reportError(reports.Validate(d))
}

// ListReports lists the built-in reports, then the shared and the
// caller's own by name.
func (s Server) ListReports(ctx context.Context, _ ListReportsRequestObject) (ListReportsResponseObject, error) {
	user := sessionUser(ctx)
	out := ListReports200JSONResponse{Data: []SavedReport{}}
	for _, b := range builtinReports {
		r, _ := builtin(b.slug)
		out.Data = append(out.Data, r)
	}
	rows, err := store.New(s.pool).ListSavedReports(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("list reports: %w", err)
	}
	for _, row := range rows {
		r, err := savedReportOf(user, store.GetSavedReportRow(row))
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
	description := ""
	if b.Description != nil {
		description = *b.Description
	}
	if err := checkSaved(b.Name, description, b.Definition); err != nil {
		return nil, err
	}
	user := sessionUser(ctx)
	def, err := json.Marshal(b.Definition)
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	n, err := q.CountSavedReports(ctx)
	if err != nil {
		return nil, fmt.Errorf("create report: %w", err)
	}
	if n >= maxSavedReports {
		return nil, problem{http.StatusConflict, fmt.Sprintf("this instance holds %d saved reports, the most it keeps; delete one first", maxSavedReports)}
	}
	id, err := q.InsertSavedReport(ctx, store.InsertSavedReportParams{
		Name: b.Name, Description: description, Definition: def, CreatedBy: user.ID, Shared: b.Shared != nil && *b.Shared, At: ts(time.Now()),
	})
	if err != nil {
		return nil, fmt.Errorf("create report: %w", err)
	}
	r, err := s.savedReport(ctx, user, id.String())
	if err != nil {
		return nil, err
	}
	out, err := savedReportOf(user, r)
	if err != nil {
		return nil, err
	}
	return CreateReport201JSONResponse(out), nil
}

// GetReport shows a built-in report, or a saved one the caller may see.
func (s Server) GetReport(ctx context.Context, req GetReportRequestObject) (GetReportResponseObject, error) {
	if r, ok := builtin(strings.TrimPrefix(req.Id, builtinPrefix)); ok && strings.HasPrefix(req.Id, builtinPrefix) {
		return GetReport200JSONResponse(r), nil
	}
	user := sessionUser(ctx)
	r, err := s.savedReport(ctx, user, req.Id)
	if err != nil {
		return nil, err
	}
	out, err := savedReportOf(user, r)
	if err != nil {
		return nil, err
	}
	return GetReport200JSONResponse(out), nil
}

// editableReport reads a saved report the caller may change.
func (s Server) editableReport(ctx context.Context, id string) (store.User, store.GetSavedReportRow, error) {
	if strings.HasPrefix(id, builtinPrefix) {
		if _, ok := builtin(strings.TrimPrefix(id, builtinPrefix)); ok {
			return store.User{}, store.GetSavedReportRow{}, problem{http.StatusConflict, "a built-in report does not change; save a copy"}
		}
	}
	user := sessionUser(ctx)
	r, err := s.savedReport(ctx, user, id)
	if err != nil {
		return user, r, err
	}
	if !editable(user, r) {
		return user, r, problem{http.StatusForbidden, "only the author or an admin may change a shared report"}
	}
	return user, r, nil
}

// UpdateReport changes the fields sent.
func (s Server) UpdateReport(ctx context.Context, req UpdateReportRequestObject) (UpdateReportResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("the body must hold the fields to change")
	}
	user, r, err := s.editableReport(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	current, err := savedReportOf(user, r)
	if err != nil {
		return nil, err
	}
	name, description, def, shared := current.Name, current.Description, current.Definition, current.Shared
	if b.Name != nil {
		name = *b.Name
	}
	if b.Description != nil {
		description = *b.Description
	}
	if b.Definition != nil {
		def = *b.Definition
	}
	if b.Shared != nil {
		shared = *b.Shared
	}
	if err := checkSaved(name, description, def); err != nil {
		return nil, err
	}
	stored, err := json.Marshal(def)
	if err != nil {
		return nil, err
	}
	if err := store.New(s.pool).UpdateSavedReport(ctx, store.UpdateSavedReportParams{
		ID: r.ID, Name: name, Description: description, Definition: stored, Shared: shared, At: ts(time.Now()),
	}); err != nil {
		return nil, fmt.Errorf("update report: %w", err)
	}
	r, err = s.savedReport(ctx, user, req.Id)
	if err != nil {
		return nil, err
	}
	out, err := savedReportOf(user, r)
	if err != nil {
		return nil, err
	}
	return UpdateReport200JSONResponse(out), nil
}

// DeleteReport deletes a saved report the caller may change.
func (s Server) DeleteReport(ctx context.Context, req DeleteReportRequestObject) (DeleteReportResponseObject, error) {
	_, r, err := s.editableReport(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if err := store.New(s.pool).DeleteSavedReport(ctx, r.ID); err != nil {
		return nil, fmt.Errorf("delete report: %w", err)
	}
	return DeleteReport204Response{}, nil
}

// RunReport runs a built-in report or a saved one the caller may see.
func (s Server) RunReport(ctx context.Context, req RunReportRequestObject) (RunReportResponseObject, error) {
	got, err := s.GetReport(ctx, GetReportRequestObject(req))
	if err != nil {
		return nil, err
	}
	def, err := definitionOf(got.(GetReport200JSONResponse).Definition)
	if err != nil {
		return nil, err
	}
	res, err := s.runDefinition(ctx, def)
	if err != nil {
		return nil, err
	}
	return RunReport200JSONResponse(res), nil
}
