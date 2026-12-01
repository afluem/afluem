// Package httpapi implements the public API described in api/openapi.yaml.
// api.gen.go is generated from that file by oapi-codegen; run `just gen`
// after changing it.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection"
	"github.com/afluem/afluem/internal/version"
)

// Deps are what the API reads and calls.
type Deps struct {
	// Pool is the database.
	Pool *pgxpool.Pool
	// AWS opens the read-only clients of provider accounts.
	AWS connection.AWS
	// Principal is the AWS principal that assumes the roles of connections.
	Principal *connection.Principal
	// Log receives the errors behind 500 answers; nil discards them.
	Log *slog.Logger
}

// Server implements the generated StrictServerInterface.
type Server struct {
	pool      *pgxpool.Pool
	aws       connection.AWS
	principal *connection.Principal
	checker   *connection.Checker
}

var _ StrictServerInterface = Server{}

// GetHealth reports that the API is serving.
func (Server) GetHealth(context.Context, GetHealthRequestObject) (GetHealthResponseObject, error) {
	return GetHealth200JSONResponse{Status: HealthStatusOk, Version: version.String()}, nil
}

// errNotImplemented answers 501 for operations whose contract is published
// at x-stability-level alpha before the server implements them.
var errNotImplemented = errors.New("this operation is not implemented yet")

func notImplemented(checks ...error) error {
	for _, err := range checks {
		if err != nil {
			return err
		}
	}
	return errNotImplemented
}

// badRequest is a parameter the generated code accepts but the contract
// does not: an enum value or a number out of range.
type badRequest string

func (e badRequest) Error() string { return string(e) }

// problem is an error answered with its status and detail.
type problem struct {
	status int
	detail string
}

func (e problem) Error() string { return e.detail }

func notFound(detail string) error      { return problem{http.StatusNotFound, detail} }
func conflict(detail string) error      { return problem{http.StatusConflict, detail} }
func unprocessable(detail string) error { return problem{http.StatusUnprocessableEntity, detail} }

func check(ok bool, msg string) error {
	if ok {
		return nil
	}
	return badRequest(msg)
}

func checkEnum[T interface{ Valid() bool }](v *T, msg string) error {
	return check(v == nil || (*v).Valid(), msg)
}

func checkEnums[T interface{ Valid() bool }](vs *[]T, msg string) error {
	if vs != nil {
		for _, v := range *vs {
			if !v.Valid() {
				return badRequest(msg)
			}
		}
	}
	return nil
}

func checkLimit(limit *int) error {
	return check(limit == nil || (*limit >= 1 && *limit <= 100), "limit must be between 1 and 100")
}

func checkQ(q *string) error {
	return check(q == nil || len([]rune(*q)) <= 200, "q must be at most 200 characters")
}

func checkWindow(window *Window) error {
	return checkEnum(window, "window must be one of 1h, 24h, 7d")
}

func checkFilterID(name string, id *string) error {
	return check(id == nil || (*id != "" && len([]rune(*id)) <= 100),
		name+" must be a "+name+" id of 1 to 100 characters")
}

// maxRange is the longest fixed range the stats and the message list take.
const maxRange = 7 * 24 * time.Hour

func checkRange(window *Window, start, end *time.Time) error {
	if start == nil && end == nil {
		return nil
	}
	if start == nil || end == nil {
		return badRequest("start and end go together")
	}
	if window != nil {
		return badRequest("use window or start and end, not both")
	}
	if !start.Before(*end) {
		return badRequest("start must be before end")
	}
	if end.Sub(*start) > maxRange || time.Since(*start) > maxRange {
		return badRequest("a range must be at most 7 days long and within the last 7 days")
	}
	return nil
}

const (
	msgSort   = "sort must be created_at or -created_at"
	msgStatus = "status must be delivered, deferred or returned"
	msgReason = "reason must be hard_bounce, soft_bounce, complaint, unsubscribe or manual"
	msgDraft  = "status must be draft or in_review"
)

func (Server) GetInstance(context.Context, GetInstanceRequestObject) (GetInstanceResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) GetDeliveryStats(_ context.Context, req GetDeliveryStatsRequestObject) (GetDeliveryStatsResponseObject, error) {
	return nil, notImplemented(checkWindow(req.Params.Window))
}

func (Server) ListSourceStats(_ context.Context, req ListSourceStatsRequestObject) (ListSourceStatsResponseObject, error) {
	return nil, notImplemented(checkWindow(req.Params.Window), checkLimit(req.Params.Limit))
}

func (Server) ListReplyStats(_ context.Context, req ListReplyStatsRequestObject) (ListReplyStatsResponseObject, error) {
	p := req.Params
	return nil, notImplemented(
		checkWindow(p.Window),
		checkLimit(p.Limit),
		checkRange(p.Window, p.Start, p.End),
		checkEnum(p.Class, "class must be deferred or returned"),
		check(p.Samples == nil || (*p.Samples >= 0 && *p.Samples <= 5), "samples must be between 0 and 5"),
	)
}

func (Server) GetStatsMetrics(_ context.Context, req GetStatsMetricsRequestObject) (GetStatsMetricsResponseObject, error) {
	p := req.Params
	metrics := check(len(p.Metrics) >= 1 && len(p.Metrics) <= 32, "metrics must name between 1 and 32 metrics")
	for _, m := range p.Metrics {
		if metrics == nil && !m.Valid() {
			metrics = badRequest("metrics has an unknown metric: " + string(m))
		}
	}
	return nil, notImplemented(
		checkWindow(p.Window),
		checkLimit(p.Limit),
		checkRange(p.Window, p.Start, p.End),
		metrics,
		checkEnum(p.GroupBy, "group_by must be time, provider, sending_domain, source or ip_pool"),
		checkEnum(p.Compare, "compare must be none or previous_period"),
		check(p.TrendPoints == nil || (*p.TrendPoints >= 0 && *p.TrendPoints <= 24), "trend_points must be between 0 and 24"),
	)
}

func (Server) GetStatsQueue(context.Context, GetStatsQueueRequestObject) (GetStatsQueueResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListMessages(_ context.Context, req ListMessagesRequestObject) (ListMessagesResponseObject, error) {
	p := req.Params
	return nil, notImplemented(
		checkWindow(p.Window),
		checkLimit(p.Limit),
		checkQ(p.Q),
		checkFilterID("newsletter", p.Newsletter),
		checkFilterID("journey", p.Journey),
		checkRange(p.Window, p.Start, p.End),
		checkEnum(p.Sort, msgSort),
		checkEnums(p.Status, msgStatus),
	)
}

func (Server) GetMessage(_ context.Context, req GetMessageRequestObject) (GetMessageResponseObject, error) {
	p := req.Params
	return nil, notImplemented(
		checkWindow(p.Window),
		checkFilterID("newsletter", p.Newsletter),
		checkFilterID("journey", p.Journey),
		checkRange(p.Window, p.Start, p.End),
		checkEnum(p.Sort, msgSort),
		checkEnums(p.Status, msgStatus),
	)
}

func (Server) ListDomains(context.Context, ListDomainsRequestObject) (ListDomainsResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) GetDomain(context.Context, GetDomainRequestObject) (GetDomainResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) CheckDomain(context.Context, CheckDomainRequestObject) (CheckDomainResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListIpPools(context.Context, ListIpPoolsRequestObject) (ListIpPoolsResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListSuppressions(_ context.Context, req ListSuppressionsRequestObject) (ListSuppressionsResponseObject, error) {
	return nil, notImplemented(checkLimit(req.Params.Limit), checkEnums(req.Params.Reason, msgReason))
}

func (Server) ListWebhooks(context.Context, ListWebhooksRequestObject) (ListWebhooksResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) GetWebhook(context.Context, GetWebhookRequestObject) (GetWebhookResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListWebhookDeliveries(_ context.Context, req ListWebhookDeliveriesRequestObject) (ListWebhookDeliveriesResponseObject, error) {
	return nil, notImplemented(
		checkLimit(req.Params.Limit),
		checkEnums(req.Params.Status, "status must be delivered, retrying or failed"),
	)
}

func (Server) GetWebhookDelivery(context.Context, GetWebhookDeliveryRequestObject) (GetWebhookDeliveryResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) GetInstanceSettings(context.Context, GetInstanceSettingsRequestObject) (GetInstanceSettingsResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) GetSendingLimits(context.Context, GetSendingLimitsRequestObject) (GetSendingLimitsResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) SendTest(_ context.Context, req SendTestRequestObject) (SendTestResponseObject, error) {
	b := req.Body
	return nil, notImplemented(check(b != nil && b.To != "" && b.From != "" && b.IpPool != "", "to, from and ip_pool are required"))
}

func (Server) GetIp(context.Context, GetIpRequestObject) (GetIpResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) GetSuppression(context.Context, GetSuppressionRequestObject) (GetSuppressionResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) RetryQueue(context.Context, RetryQueueRequestObject) (RetryQueueResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) PauseQueue(context.Context, PauseQueueRequestObject) (PauseQueueResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ResumeQueue(context.Context, ResumeQueueRequestObject) (ResumeQueueResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) DisableWebhook(context.Context, DisableWebhookRequestObject) (DisableWebhookResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) EnableWebhook(context.Context, EnableWebhookRequestObject) (EnableWebhookResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) RedeliverWebhook(context.Context, RedeliverWebhookRequestObject) (RedeliverWebhookResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) AddSuppression(_ context.Context, req AddSuppressionRequestObject) (AddSuppressionResponseObject, error) {
	b := req.Body
	return nil, notImplemented(check(b != nil && b.Recipient != "" && b.Topic != "", "recipient and topic are required"))
}

func (Server) RemoveSuppression(context.Context, RemoveSuppressionRequestObject) (RemoveSuppressionResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) AddDomain(_ context.Context, req AddDomainRequestObject) (AddDomainResponseObject, error) {
	return nil, notImplemented(check(req.Body != nil && req.Body.Name != "", "name is required"))
}

func (Server) AddIp(context.Context, AddIpRequestObject) (AddIpResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListFindings(context.Context, ListFindingsRequestObject) (ListFindingsResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListNewsletters(_ context.Context, req ListNewslettersRequestObject) (ListNewslettersResponseObject, error) {
	return nil, notImplemented(checkEnum(req.Params.Status, "status must be draft, in_review, scheduled or sent"))
}

func (Server) CreateNewsletter(_ context.Context, req CreateNewsletterRequestObject) (CreateNewsletterResponseObject, error) {
	b := req.Body
	return nil, notImplemented(check(b != nil && b.Template != "" && b.Topic != "", "template and topic are required"))
}

func (Server) GetNewsletter(context.Context, GetNewsletterRequestObject) (GetNewsletterResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) UpdateNewsletter(_ context.Context, req UpdateNewsletterRequestObject) (UpdateNewsletterResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("a body is required")
	}
	return nil, notImplemented(checkEnum(req.Body.Status, msgDraft))
}

func (Server) GetNewsletterChecks(context.Context, GetNewsletterChecksRequestObject) (GetNewsletterChecksResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ApproveNewsletter(_ context.Context, req ApproveNewsletterRequestObject) (ApproveNewsletterResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("a body is required")
	}
	return nil, notImplemented(check(b.LocalTime == nil || !*b.LocalTime || b.SendAt != nil, "local_time needs send_at"))
}

func (Server) SendNewsletterTest(_ context.Context, req SendNewsletterTestRequestObject) (SendNewsletterTestResponseObject, error) {
	b := req.Body
	return nil, notImplemented(check(b != nil && len(b.To) >= 1 && len(b.To) <= 5, "to must hold between 1 and 5 addresses"))
}

func (Server) GetNewsletterReport(context.Context, GetNewsletterReportRequestObject) (GetNewsletterReportResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListNewsletterRecipients(_ context.Context, req ListNewsletterRecipientsRequestObject) (ListNewsletterRecipientsResponseObject, error) {
	p := req.Params
	return nil, notImplemented(
		checkLimit(p.Limit),
		checkQ(p.Q),
		checkEnum(p.Outcome, "outcome must be delivered, opened, clicked, returned, complained or unsubscribed"),
	)
}

func (Server) ListNewsletterTemplates(context.Context, ListNewsletterTemplatesRequestObject) (ListNewsletterTemplatesResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListJourneys(_ context.Context, req ListJourneysRequestObject) (ListJourneysResponseObject, error) {
	p := req.Params
	return nil, notImplemented(checkEnum(p.Status, "status must be draft, in_review, live or paused"), checkQ(p.Q))
}

func (Server) CreateJourney(_ context.Context, req CreateJourneyRequestObject) (CreateJourneyResponseObject, error) {
	b := req.Body
	if b == nil || (b.Template == nil && (b.Prompt == nil || *b.Prompt == "")) {
		return nil, badRequest("template or prompt is required")
	}
	return nil, notImplemented(checkEnum(b.Template, "template must be welcome, win_back, event_follow_up, renewal or blank"))
}

func (Server) GetJourney(context.Context, GetJourneyRequestObject) (GetJourneyResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) UpdateJourney(_ context.Context, req UpdateJourneyRequestObject) (UpdateJourneyResponseObject, error) {
	if req.Body == nil || req.Body.Version < 1 {
		return nil, badRequest("version is required")
	}
	return nil, notImplemented(checkEnum(req.Body.Status, msgDraft))
}

func (Server) GetJourneyChecks(context.Context, GetJourneyChecksRequestObject) (GetJourneyChecksResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ActivateJourney(_ context.Context, req ActivateJourneyRequestObject) (ActivateJourneyResponseObject, error) {
	b := req.Body
	if b == nil || b.Version < 1 {
		return nil, badRequest("version is required")
	}
	if len(b.Emails) == 0 {
		return nil, badRequest("emails must hold every email step, rendered")
	}
	for _, e := range b.Emails {
		if e.StepId == "" || e.Html == "" || e.Text == "" {
			return nil, badRequest("each email needs step_id, html and text")
		}
	}
	return nil, errNotImplemented
}

func (Server) PauseJourney(context.Context, PauseJourneyRequestObject) (PauseJourneyResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ResumeJourney(context.Context, ResumeJourneyRequestObject) (ResumeJourneyResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) GetJourneyReport(context.Context, GetJourneyReportRequestObject) (GetJourneyReportResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListJourneyEnrollments(_ context.Context, req ListJourneyEnrollmentsRequestObject) (ListJourneyEnrollmentsResponseObject, error) {
	p := req.Params
	return nil, notImplemented(
		checkLimit(p.Limit),
		checkQ(p.Q),
		checkEnum(p.State, "state must be in_progress, completed or exited"),
	)
}

func (Server) ListTopics(context.Context, ListTopicsRequestObject) (ListTopicsResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ListContacts(_ context.Context, req ListContactsRequestObject) (ListContactsResponseObject, error) {
	p := req.Params
	return nil, notImplemented(
		checkLimit(p.Limit),
		checkEnums(p.Status, "status must be subscribed, unsubscribed or suppressed"),
		checkEnums(p.Reason, msgReason),
	)
}

func (Server) CreateContact(_ context.Context, req CreateContactRequestObject) (CreateContactResponseObject, error) {
	return nil, notImplemented(check(req.Body != nil && req.Body.Email != "", "email is required"))
}

func (Server) GetContact(context.Context, GetContactRequestObject) (GetContactResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) UpdateContact(_ context.Context, req UpdateContactRequestObject) (UpdateContactResponseObject, error) {
	b := req.Body
	return nil, notImplemented(check(b != nil && (b.Name != nil || b.Topics != nil || b.TimeZone != nil), "name, time_zone or topics is required"))
}

func (Server) CreateContactImport(_ context.Context, req CreateContactImportRequestObject) (CreateContactImportResponseObject, error) {
	b := req.Body
	return nil, notImplemented(check(b != nil && b.FileName != "" && b.Csv != "", "file_name and csv are required"))
}

func (Server) GetContactImport(context.Context, GetContactImportRequestObject) (GetContactImportResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) ConfirmContactImport(_ context.Context, req ConfirmContactImportRequestObject) (ConfirmContactImportResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("a body is required")
	}
	emails := 0
	for _, c := range req.Body.Columns {
		if !c.Field.Valid() {
			return nil, badRequest("field must be email, name, first_name, last_name, custom or ignore")
		}
		if c.Field == ContactFieldEmail {
			emails++
		}
	}
	return nil, notImplemented(check(emails == 1, "exactly one column must map to email"))
}

func (Server) GetBrand(context.Context, GetBrandRequestObject) (GetBrandResponseObject, error) {
	return nil, errNotImplemented
}

func (Server) PutBrand(_ context.Context, req PutBrandRequestObject) (PutBrandResponseObject, error) {
	b := req.Body
	if b == nil || b.Name == "" || b.PostalAddress == "" {
		return nil, badRequest("name and postal_address are required")
	}
	return nil, notImplemented(check(b.Font.Valid(), "font must be system, helvetica, georgia or ibm_plex_sans"))
}

// New returns the API handler over d, with RFC 9457 problem details for
// malformed requests, handler errors and paths the API does not define.
func New(d Deps) http.Handler {
	log := d.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	srv := Server{pool: d.Pool, aws: d.AWS, principal: d.Principal,
		checker: &connection.Checker{Pool: d.Pool, AWS: d.AWS, Principal: d.Principal, Log: log}}
	api := HandlerWithOptions(NewStrictHandlerWithOptions(srv, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			if msg, ok := errors.AsType[badRequest](err); ok {
				WriteProblem(w, r, http.StatusBadRequest, msg.Error())
				return
			}
			if p, ok := errors.AsType[problem](err); ok {
				WriteProblem(w, r, p.status, p.detail)
				return
			}
			if errors.Is(err, errNotImplemented) {
				WriteProblem(w, r, http.StatusNotImplemented, err.Error())
				return
			}
			log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			WriteProblem(w, r, http.StatusInternalServerError, "")
		},
	}), StdHTTPServerOptions{
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, err.Error())
		},
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pw := &probe{ResponseWriter: w}
		api.ServeHTTP(pw, r)
		if pw.routeErr != 0 {
			WriteProblem(w, r, pw.routeErr, "")
		}
	})
}

// probe turns the router's plain-text 404 and 405 into problem details;
// responses from the API handlers pass through unchanged.
type probe struct {
	http.ResponseWriter
	routeErr int
	written  bool
}

func (p *probe) WriteHeader(code int) {
	if !p.written && (code == http.StatusNotFound || code == http.StatusMethodNotAllowed) &&
		p.Header().Get("Content-Type") == "text/plain; charset=utf-8" {
		p.routeErr = code
		return
	}
	p.written = true
	p.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach Flush and deadlines.
func (p *probe) Unwrap() http.ResponseWriter { return p.ResponseWriter }

func (p *probe) Write(b []byte) (int, error) {
	if p.routeErr != 0 {
		return len(b), nil
	}
	p.written = true
	return p.ResponseWriter.Write(b)
}

// WriteProblem writes an RFC 9457 problem details response.
func WriteProblem(w http.ResponseWriter, r *http.Request, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Problem{
		Type:     "about:blank",
		Title:    http.StatusText(status),
		Status:   status,
		Detail:   ptr(detail),
		Instance: ptr(r.URL.Path),
	})
}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
