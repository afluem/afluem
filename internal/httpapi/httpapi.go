// Package httpapi implements the public API described in api/openapi.yaml.
// api.gen.go is generated from that file by oapi-codegen; run `just gen`
// after changing it.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/afluem/afluem/internal/version"
)

// Server implements the generated StrictServerInterface.
type Server struct{}

var _ StrictServerInterface = Server{}

// GetHealth reports that the API is serving.
func (Server) GetHealth(context.Context, GetHealthRequestObject) (GetHealthResponseObject, error) {
	return GetHealth200JSONResponse{Status: HealthStatusOk, Version: version.String()}, nil
}

// errNotImplemented answers 501 for operations whose contract is published
// at x-stability-level alpha before the server implements them.
var errNotImplemented = errors.New("this operation is not implemented yet")

// GetInstance is not implemented yet.
func (Server) GetInstance(context.Context, GetInstanceRequestObject) (GetInstanceResponseObject, error) {
	return nil, errNotImplemented
}

// GetDeliveryStats is not implemented yet.
func (Server) GetDeliveryStats(_ context.Context, req GetDeliveryStatsRequestObject) (GetDeliveryStatsResponseObject, error) {
	if err := checkStatsParams(req.Params.Window, nil); err != nil {
		return nil, err
	}
	return nil, errNotImplemented
}

// ListSourceStats is not implemented yet.
func (Server) ListSourceStats(_ context.Context, req ListSourceStatsRequestObject) (ListSourceStatsResponseObject, error) {
	if err := checkStatsParams(req.Params.Window, req.Params.Limit); err != nil {
		return nil, err
	}
	return nil, errNotImplemented
}

// ListReplyStats is not implemented yet.
func (Server) ListReplyStats(_ context.Context, req ListReplyStatsRequestObject) (ListReplyStatsResponseObject, error) {
	p := req.Params
	if err := checkStatsParams(p.Window, p.Limit); err != nil {
		return nil, err
	}
	if err := checkRange(p.Window, p.Start, p.End); err != nil {
		return nil, err
	}
	if p.Class != nil && !p.Class.Valid() {
		return nil, badRequest("class must be deferred or returned")
	}
	if p.Samples != nil && (*p.Samples < 0 || *p.Samples > 5) {
		return nil, badRequest("samples must be between 0 and 5")
	}
	return nil, errNotImplemented
}

// GetStatsMetrics is not implemented yet.
func (Server) GetStatsMetrics(_ context.Context, req GetStatsMetricsRequestObject) (GetStatsMetricsResponseObject, error) {
	p := req.Params
	if err := checkStatsParams(p.Window, p.Limit); err != nil {
		return nil, err
	}
	if err := checkRange(p.Window, p.Start, p.End); err != nil {
		return nil, err
	}
	if len(p.Metrics) == 0 || len(p.Metrics) > 32 {
		return nil, badRequest("metrics must name between 1 and 32 metrics")
	}
	for _, m := range p.Metrics {
		if !m.Valid() {
			return nil, badRequest("metrics has an unknown metric: " + string(m))
		}
	}
	if p.GroupBy != nil && !p.GroupBy.Valid() {
		return nil, badRequest("group_by must be time, provider, sending_domain, source or ip_pool")
	}
	if p.Compare != nil && !p.Compare.Valid() {
		return nil, badRequest("compare must be none or previous_period")
	}
	if p.TrendPoints != nil && (*p.TrendPoints < 0 || *p.TrendPoints > 24) {
		return nil, badRequest("trend_points must be between 0 and 24")
	}
	return nil, errNotImplemented
}

// GetStatsQueue is not implemented yet.
func (Server) GetStatsQueue(context.Context, GetStatsQueueRequestObject) (GetStatsQueueResponseObject, error) {
	return nil, errNotImplemented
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

// badRequest is a parameter the generated code accepts but the contract
// does not: an enum value or a number out of range.
type badRequest string

func (e badRequest) Error() string { return string(e) }

func checkStatsParams(window *Window, limit *Limit) error {
	if window != nil && !window.Valid() {
		return badRequest("window must be one of 1h, 24h, 7d")
	}
	if limit != nil && (*limit < 1 || *limit > 100) {
		return badRequest("limit must be between 1 and 100")
	}
	return nil
}

// ListMessages is not implemented yet.
func (Server) ListMessages(_ context.Context, req ListMessagesRequestObject) (ListMessagesResponseObject, error) {
	p := req.Params
	if err := checkStatsParams(p.Window, nil); err != nil {
		return nil, err
	}
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return nil, badRequest("limit must be between 1 and 100")
	}
	if p.Q != nil && len([]rune(*p.Q)) > 200 {
		return nil, badRequest("q must be at most 200 characters")
	}
	if err := checkNewsletterFilter(p.Newsletter); err != nil {
		return nil, err
	}
	if err := checkJourneyFilter(p.Journey); err != nil {
		return nil, err
	}
	if err := checkRange(p.Window, p.Start, p.End); err != nil {
		return nil, err
	}
	if p.Sort != nil && !p.Sort.Valid() {
		return nil, badRequest("sort must be created_at or -created_at")
	}
	if p.Status != nil {
		for _, s := range *p.Status {
			if !s.Valid() {
				return nil, badRequest("status must be delivered, deferred or returned")
			}
		}
	}
	return nil, errNotImplemented
}

// GetMessage is not implemented yet.
func (Server) GetMessage(_ context.Context, req GetMessageRequestObject) (GetMessageResponseObject, error) {
	p := req.Params
	if err := checkStatsParams(p.Window, nil); err != nil {
		return nil, err
	}
	if err := checkNewsletterFilter(p.Newsletter); err != nil {
		return nil, err
	}
	if err := checkJourneyFilter(p.Journey); err != nil {
		return nil, err
	}
	if err := checkRange(p.Window, p.Start, p.End); err != nil {
		return nil, err
	}
	if p.Sort != nil && !p.Sort.Valid() {
		return nil, badRequest("sort must be created_at or -created_at")
	}
	if p.Status != nil {
		for _, s := range *p.Status {
			if !s.Valid() {
				return nil, badRequest("status must be delivered, deferred or returned")
			}
		}
	}
	return nil, errNotImplemented
}

func checkNewsletterFilter(newsletter *NewsletterFilter) error {
	if newsletter != nil && (*newsletter == "" || len([]rune(*newsletter)) > 100) {
		return badRequest("newsletter must be a newsletter id of 1 to 100 characters")
	}
	return nil
}

func checkJourneyFilter(journey *JourneyFilter) error {
	if journey != nil && (*journey == "" || len([]rune(*journey)) > 100) {
		return badRequest("journey must be a journey id of 1 to 100 characters")
	}
	return nil
}

// ListDomains is not implemented yet.
func (Server) ListDomains(context.Context, ListDomainsRequestObject) (ListDomainsResponseObject, error) {
	return nil, errNotImplemented
}

// GetDomain is not implemented yet.
func (Server) GetDomain(context.Context, GetDomainRequestObject) (GetDomainResponseObject, error) {
	return nil, errNotImplemented
}

// CheckDomain is not implemented yet.
func (Server) CheckDomain(context.Context, CheckDomainRequestObject) (CheckDomainResponseObject, error) {
	return nil, errNotImplemented
}

// ListIpPools is not implemented yet.
func (Server) ListIpPools(context.Context, ListIpPoolsRequestObject) (ListIpPoolsResponseObject, error) {
	return nil, errNotImplemented
}

// ListSuppressions is not implemented yet.
func (Server) ListSuppressions(_ context.Context, req ListSuppressionsRequestObject) (ListSuppressionsResponseObject, error) {
	p := req.Params
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return nil, badRequest("limit must be between 1 and 100")
	}
	if p.Reason != nil {
		for _, r := range *p.Reason {
			if !r.Valid() {
				return nil, badRequest("reason must be hard_bounce, soft_bounce, complaint, unsubscribe or manual")
			}
		}
	}
	return nil, errNotImplemented
}

// ListWebhooks is not implemented yet.
func (Server) ListWebhooks(context.Context, ListWebhooksRequestObject) (ListWebhooksResponseObject, error) {
	return nil, errNotImplemented
}

// GetWebhook is not implemented yet.
func (Server) GetWebhook(context.Context, GetWebhookRequestObject) (GetWebhookResponseObject, error) {
	return nil, errNotImplemented
}

// ListWebhookDeliveries is not implemented yet.
func (Server) ListWebhookDeliveries(_ context.Context, req ListWebhookDeliveriesRequestObject) (ListWebhookDeliveriesResponseObject, error) {
	p := req.Params
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return nil, badRequest("limit must be between 1 and 100")
	}
	if p.Status != nil {
		for _, s := range *p.Status {
			if !s.Valid() {
				return nil, badRequest("status must be delivered, retrying or failed")
			}
		}
	}
	return nil, errNotImplemented
}

// GetWebhookDelivery is not implemented yet.
func (Server) GetWebhookDelivery(context.Context, GetWebhookDeliveryRequestObject) (GetWebhookDeliveryResponseObject, error) {
	return nil, errNotImplemented
}

// GetInstanceSettings is not implemented yet.
func (Server) GetInstanceSettings(context.Context, GetInstanceSettingsRequestObject) (GetInstanceSettingsResponseObject, error) {
	return nil, errNotImplemented
}

// GetSendingLimits is not implemented yet.
func (Server) GetSendingLimits(context.Context, GetSendingLimitsRequestObject) (GetSendingLimitsResponseObject, error) {
	return nil, errNotImplemented
}

// SendTest is not implemented yet.
func (Server) SendTest(_ context.Context, req SendTestRequestObject) (SendTestResponseObject, error) {
	if req.Body == nil || req.Body.To == "" || req.Body.From == "" || req.Body.IpPool == "" {
		return nil, badRequest("to, from and ip_pool are required")
	}
	return nil, errNotImplemented
}

// GetIp is not implemented yet.
func (Server) GetIp(context.Context, GetIpRequestObject) (GetIpResponseObject, error) {
	return nil, errNotImplemented
}

// GetSuppression is not implemented yet.
func (Server) GetSuppression(context.Context, GetSuppressionRequestObject) (GetSuppressionResponseObject, error) {
	return nil, errNotImplemented
}

// RetryQueue is not implemented yet.
func (Server) RetryQueue(context.Context, RetryQueueRequestObject) (RetryQueueResponseObject, error) {
	return nil, errNotImplemented
}

// PauseQueue is not implemented yet.
func (Server) PauseQueue(context.Context, PauseQueueRequestObject) (PauseQueueResponseObject, error) {
	return nil, errNotImplemented
}

// ResumeQueue is not implemented yet.
func (Server) ResumeQueue(context.Context, ResumeQueueRequestObject) (ResumeQueueResponseObject, error) {
	return nil, errNotImplemented
}

// DisableWebhook is not implemented yet.
func (Server) DisableWebhook(context.Context, DisableWebhookRequestObject) (DisableWebhookResponseObject, error) {
	return nil, errNotImplemented
}

// EnableWebhook is not implemented yet.
func (Server) EnableWebhook(context.Context, EnableWebhookRequestObject) (EnableWebhookResponseObject, error) {
	return nil, errNotImplemented
}

// RedeliverWebhook is not implemented yet.
func (Server) RedeliverWebhook(context.Context, RedeliverWebhookRequestObject) (RedeliverWebhookResponseObject, error) {
	return nil, errNotImplemented
}

// AddSuppression is not implemented yet.
func (Server) AddSuppression(_ context.Context, req AddSuppressionRequestObject) (AddSuppressionResponseObject, error) {
	if req.Body == nil || req.Body.Recipient == "" || req.Body.Topic == "" {
		return nil, badRequest("recipient and topic are required")
	}
	return nil, errNotImplemented
}

// RemoveSuppression is not implemented yet.
func (Server) RemoveSuppression(context.Context, RemoveSuppressionRequestObject) (RemoveSuppressionResponseObject, error) {
	return nil, errNotImplemented
}

// AddDomain is not implemented yet.
func (Server) AddDomain(_ context.Context, req AddDomainRequestObject) (AddDomainResponseObject, error) {
	if req.Body == nil || req.Body.Name == "" {
		return nil, badRequest("name is required")
	}
	return nil, errNotImplemented
}

// AddIp is not implemented yet.
func (Server) AddIp(context.Context, AddIpRequestObject) (AddIpResponseObject, error) {
	return nil, errNotImplemented
}

// ListFindings is not implemented yet.
func (Server) ListFindings(context.Context, ListFindingsRequestObject) (ListFindingsResponseObject, error) {
	return nil, errNotImplemented
}

// ListNewsletters is not implemented yet.
func (Server) ListNewsletters(_ context.Context, req ListNewslettersRequestObject) (ListNewslettersResponseObject, error) {
	if req.Params.Status != nil && !req.Params.Status.Valid() {
		return nil, badRequest("status must be draft, in_review, scheduled or sent")
	}
	return nil, errNotImplemented
}

// CreateNewsletter is not implemented yet.
func (Server) CreateNewsletter(_ context.Context, req CreateNewsletterRequestObject) (CreateNewsletterResponseObject, error) {
	if req.Body == nil || req.Body.Template == "" || req.Body.Topic == "" {
		return nil, badRequest("template and topic are required")
	}
	return nil, errNotImplemented
}

// GetNewsletter is not implemented yet.
func (Server) GetNewsletter(context.Context, GetNewsletterRequestObject) (GetNewsletterResponseObject, error) {
	return nil, errNotImplemented
}

// UpdateNewsletter is not implemented yet.
func (Server) UpdateNewsletter(_ context.Context, req UpdateNewsletterRequestObject) (UpdateNewsletterResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("a body is required")
	}
	if req.Body.Status != nil && !req.Body.Status.Valid() {
		return nil, badRequest("status must be draft or in_review")
	}
	return nil, errNotImplemented
}

// GetNewsletterChecks is not implemented yet.
func (Server) GetNewsletterChecks(context.Context, GetNewsletterChecksRequestObject) (GetNewsletterChecksResponseObject, error) {
	return nil, errNotImplemented
}

// ApproveNewsletter is not implemented yet.
func (Server) ApproveNewsletter(_ context.Context, req ApproveNewsletterRequestObject) (ApproveNewsletterResponseObject, error) {
	if req.Body == nil {
		return nil, badRequest("a body is required")
	}
	if req.Body.LocalTime != nil && *req.Body.LocalTime && req.Body.SendAt == nil {
		return nil, badRequest("local_time needs send_at")
	}
	return nil, errNotImplemented
}

// SendNewsletterTest is not implemented yet.
func (Server) SendNewsletterTest(_ context.Context, req SendNewsletterTestRequestObject) (SendNewsletterTestResponseObject, error) {
	if req.Body == nil || len(req.Body.To) == 0 || len(req.Body.To) > 5 {
		return nil, badRequest("to must hold between 1 and 5 addresses")
	}
	return nil, errNotImplemented
}

// GetNewsletterReport is not implemented yet.
func (Server) GetNewsletterReport(context.Context, GetNewsletterReportRequestObject) (GetNewsletterReportResponseObject, error) {
	return nil, errNotImplemented
}

// ListNewsletterRecipients is not implemented yet.
func (Server) ListNewsletterRecipients(_ context.Context, req ListNewsletterRecipientsRequestObject) (ListNewsletterRecipientsResponseObject, error) {
	p := req.Params
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return nil, badRequest("limit must be between 1 and 100")
	}
	if p.Q != nil && len([]rune(*p.Q)) > 200 {
		return nil, badRequest("q must be at most 200 characters")
	}
	if p.Outcome != nil && !p.Outcome.Valid() {
		return nil, badRequest("outcome must be delivered, opened, clicked, returned, complained or unsubscribed")
	}
	return nil, errNotImplemented
}

// ListNewsletterTemplates is not implemented yet.
func (Server) ListNewsletterTemplates(context.Context, ListNewsletterTemplatesRequestObject) (ListNewsletterTemplatesResponseObject, error) {
	return nil, errNotImplemented
}

// ListJourneys is not implemented yet.
func (Server) ListJourneys(_ context.Context, req ListJourneysRequestObject) (ListJourneysResponseObject, error) {
	p := req.Params
	if p.Status != nil && !p.Status.Valid() {
		return nil, badRequest("status must be draft, in_review, live or paused")
	}
	if p.Q != nil && len([]rune(*p.Q)) > 200 {
		return nil, badRequest("q must be at most 200 characters")
	}
	return nil, errNotImplemented
}

// CreateJourney is not implemented yet.
func (Server) CreateJourney(_ context.Context, req CreateJourneyRequestObject) (CreateJourneyResponseObject, error) {
	b := req.Body
	if b == nil || (b.Template == nil && (b.Prompt == nil || *b.Prompt == "")) {
		return nil, badRequest("template or prompt is required")
	}
	if b.Template != nil && !b.Template.Valid() {
		return nil, badRequest("template must be welcome, win_back, event_follow_up, renewal or blank")
	}
	return nil, errNotImplemented
}

// GetJourney is not implemented yet.
func (Server) GetJourney(context.Context, GetJourneyRequestObject) (GetJourneyResponseObject, error) {
	return nil, errNotImplemented
}

// UpdateJourney is not implemented yet.
func (Server) UpdateJourney(_ context.Context, req UpdateJourneyRequestObject) (UpdateJourneyResponseObject, error) {
	if req.Body == nil || req.Body.Version < 1 {
		return nil, badRequest("version is required")
	}
	if req.Body.Status != nil && !req.Body.Status.Valid() {
		return nil, badRequest("status must be draft or in_review")
	}
	return nil, errNotImplemented
}

// GetJourneyChecks is not implemented yet.
func (Server) GetJourneyChecks(context.Context, GetJourneyChecksRequestObject) (GetJourneyChecksResponseObject, error) {
	return nil, errNotImplemented
}

// ActivateJourney is not implemented yet.
func (Server) ActivateJourney(_ context.Context, req ActivateJourneyRequestObject) (ActivateJourneyResponseObject, error) {
	if req.Body == nil || req.Body.Version < 1 {
		return nil, badRequest("version is required")
	}
	if len(req.Body.Emails) == 0 {
		return nil, badRequest("emails must hold every email step, rendered")
	}
	for _, e := range req.Body.Emails {
		if e.StepId == "" || e.Html == "" || e.Text == "" {
			return nil, badRequest("each email needs step_id, html and text")
		}
	}
	return nil, errNotImplemented
}

// PauseJourney is not implemented yet.
func (Server) PauseJourney(context.Context, PauseJourneyRequestObject) (PauseJourneyResponseObject, error) {
	return nil, errNotImplemented
}

// ResumeJourney is not implemented yet.
func (Server) ResumeJourney(context.Context, ResumeJourneyRequestObject) (ResumeJourneyResponseObject, error) {
	return nil, errNotImplemented
}

// GetJourneyReport is not implemented yet.
func (Server) GetJourneyReport(context.Context, GetJourneyReportRequestObject) (GetJourneyReportResponseObject, error) {
	return nil, errNotImplemented
}

// ListJourneyEnrollments is not implemented yet.
func (Server) ListJourneyEnrollments(_ context.Context, req ListJourneyEnrollmentsRequestObject) (ListJourneyEnrollmentsResponseObject, error) {
	p := req.Params
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return nil, badRequest("limit must be between 1 and 100")
	}
	if p.Q != nil && len([]rune(*p.Q)) > 200 {
		return nil, badRequest("q must be at most 200 characters")
	}
	if p.State != nil && !p.State.Valid() {
		return nil, badRequest("state must be in_progress, completed or exited")
	}
	return nil, errNotImplemented
}

// ListTopics is not implemented yet.
func (Server) ListTopics(context.Context, ListTopicsRequestObject) (ListTopicsResponseObject, error) {
	return nil, errNotImplemented
}

// ListContacts is not implemented yet.
func (Server) ListContacts(_ context.Context, req ListContactsRequestObject) (ListContactsResponseObject, error) {
	p := req.Params
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return nil, badRequest("limit must be between 1 and 100")
	}
	if p.Status != nil {
		for _, s := range *p.Status {
			if !s.Valid() {
				return nil, badRequest("status must be subscribed, unsubscribed or suppressed")
			}
		}
	}
	if p.Reason != nil {
		for _, r := range *p.Reason {
			if !r.Valid() {
				return nil, badRequest("reason must be hard_bounce, soft_bounce, complaint, unsubscribe or manual")
			}
		}
	}
	return nil, errNotImplemented
}

// CreateContact is not implemented yet.
func (Server) CreateContact(_ context.Context, req CreateContactRequestObject) (CreateContactResponseObject, error) {
	if req.Body == nil || req.Body.Email == "" {
		return nil, badRequest("email is required")
	}
	return nil, errNotImplemented
}

// GetContact is not implemented yet.
func (Server) GetContact(context.Context, GetContactRequestObject) (GetContactResponseObject, error) {
	return nil, errNotImplemented
}

// UpdateContact is not implemented yet.
func (Server) UpdateContact(_ context.Context, req UpdateContactRequestObject) (UpdateContactResponseObject, error) {
	if req.Body == nil || (req.Body.Name == nil && req.Body.Topics == nil && req.Body.TimeZone == nil) {
		return nil, badRequest("name, time_zone or topics is required")
	}
	return nil, errNotImplemented
}

// CreateContactImport is not implemented yet.
func (Server) CreateContactImport(_ context.Context, req CreateContactImportRequestObject) (CreateContactImportResponseObject, error) {
	if req.Body == nil || req.Body.FileName == "" || req.Body.Csv == "" {
		return nil, badRequest("file_name and csv are required")
	}
	return nil, errNotImplemented
}

// GetContactImport is not implemented yet.
func (Server) GetContactImport(context.Context, GetContactImportRequestObject) (GetContactImportResponseObject, error) {
	return nil, errNotImplemented
}

// ConfirmContactImport is not implemented yet.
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
	if emails != 1 {
		return nil, badRequest("exactly one column must map to email")
	}
	return nil, errNotImplemented
}

// GetBrand is not implemented yet.
func (Server) GetBrand(context.Context, GetBrandRequestObject) (GetBrandResponseObject, error) {
	return nil, errNotImplemented
}

// PutBrand is not implemented yet.
func (Server) PutBrand(_ context.Context, req PutBrandRequestObject) (PutBrandResponseObject, error) {
	if req.Body == nil || req.Body.Name == "" || req.Body.PostalAddress == "" {
		return nil, badRequest("name and postal_address are required")
	}
	if !req.Body.Font.Valid() {
		return nil, badRequest("font must be system, helvetica, georgia or ibm_plex_sans")
	}
	return nil, errNotImplemented
}

// New returns the API handler, with RFC 9457 problem details for
// malformed requests, handler errors and paths the API does not define.
func New() http.Handler {
	api := HandlerWithOptions(NewStrictHandlerWithOptions(Server{}, nil, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			if msg, ok := errors.AsType[badRequest](err); ok {
				WriteProblem(w, r, http.StatusBadRequest, msg.Error())
				return
			}
			if errors.Is(err, errNotImplemented) {
				WriteProblem(w, r, http.StatusNotImplemented, err.Error())
				return
			}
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
