package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	openapi_types "github.com/oapi-codegen/runtime/types"

	authpkg "github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/version"
)

// MCP returns the MCP server, served over Streamable HTTP at /mcp. Each
// request carries an OAuth access token as a bearer token, and the tools
// run as the person who authorized the client; an API key gets 401. A 401
// points to the protected resource metadata that OAuthMetadata serves.
// Each tool calls the operation of the same name, so it answers what the
// API answers.
func MCP(d Deps) http.Handler {
	srv, log := newServer(d)
	m := mcp.NewServer(&mcp.Implementation{Name: "afluem", Title: "Afluem", Version: version.String()}, &mcp.ServerOptions{
		Instructions: "Tools of one Afluem instance, the open-source email infrastructure platform: sending domains and their DNS records, messages with each delivery attempt and reply, IP pools and warm-up, suppressions, delivery stats, DMARC reports and sending limits.",
	})
	srv.tools(m, log)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return m }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, Logger: log})
	return requestlog.Capture(d.Requests, requestlog.SourceMCP, mcpOperation(auth.RequireBearerToken(srv.verifyToken, &auth.RequireBearerTokenOptions{
		Scopes: []string{MCPScope}, AllowMissingExpiration: true, ResourceMetadataURL: resourceMetadataURL(d.PublicURL),
	})(h)))
}

// mcpMessageLimit is the most of an MCP request the log reads to name it.
const mcpMessageLimit = 1 << 20

// mcpOperation names a recorded MCP request by its tool, or by its
// JSON-RPC method when it calls none, and leaves out notifications and
// what is not a POST.
func mcpOperation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note := requestlog.NoteOf(r.Context())
		if r.Method != http.MethodPost {
			note.Skip()
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, mcpMessageLimit))
		if err != nil {
			http.Error(w, "the request body could not be read", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		var msg struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		switch {
		case json.Unmarshal(body, &msg) != nil:
		case strings.HasPrefix(msg.Method, "notifications/"):
			note.Skip()
		case msg.Method == "tools/call" && msg.Params.Name != "":
			note.SetOperation(msg.Params.Name)
		default:
			note.SetOperation(msg.Method)
		}
		next.ServeHTTP(w, r)
	})
}

func (s Server) verifyToken(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	return s.verifyAccess(ctx, token, time.Now())
}

// verifyAccess takes an OAuth access token that is not expired and whose
// grant is not revoked, as the person who authorized it.
func (s Server) verifyAccess(ctx context.Context, token string, now time.Time) (*auth.TokenInfo, error) {
	if !strings.HasPrefix(token, AccessTokenPrefix) {
		return nil, fmt.Errorf("%w: sign in over OAuth; the MCP server takes no API key", auth.ErrInvalidToken)
	}
	q := store.New(s.pool)
	row, err := q.GetOAuthAccess(ctx, authpkg.TokenHash(token))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !row.ExpiresAt.Time.After(now)) {
		return nil, fmt.Errorf("%w: the access token is unknown, expired or revoked", auth.ErrInvalidToken)
	}
	if err != nil {
		return nil, fmt.Errorf("mcp: %w", err)
	}
	if err := q.TouchOAuthGrant(ctx, store.TouchOAuthGrantParams{ID: row.GrantID, At: ts(now)}); err != nil {
		return nil, fmt.Errorf("mcp: %w", err)
	}
	requestlog.NoteOf(ctx).SetActor(requestlog.Actor{Type: requestlog.ActorMCPClient, ID: row.ClientID, Name: row.ClientName, OnBehalfOf: row.User.Email, Grant: row.GrantID.String()})
	return &auth.TokenInfo{Scopes: strings.Fields(row.Scope), UserID: row.User.ID.String(), Expiration: row.ExpiresAt.Time, Extra: map[string]any{"user": row.User}}, nil
}

var (
	readOnly = &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	checks   = &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(true)}
	changes  = &mcp.ToolAnnotations{DestructiveHint: new(false), OpenWorldHint: new(false)}
	stops    = &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: new(true), OpenWorldHint: new(false)}
)

// tool adds a tool whose handler calls one operation and answers its JSON
// body, or its problem detail as a tool error.
func tool[In any](m *mcp.Server, log *slog.Logger, name, description string, hints *mcp.ToolAnnotations, call func(context.Context, In) (any, error)) {
	mcp.AddTool(m, &mcp.Tool{Name: name, Description: description, Annotations: hints}, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		if info := req.Extra.TokenInfo; info != nil {
			if user, ok := info.Extra["user"].(store.User); ok {
				ctx = context.WithValue(ctx, userContext{}, user)
			}
		}
		out, err := call(ctx, in)
		if err != nil {
			return toolError(ctx, err, name, log), nil, nil
		}
		body, err := json.Marshal(bodyOf(out))
		if err != nil {
			return toolError(ctx, err, name, log), nil, nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil, nil
	})
}

// toolError answers a failed tool and records the status the operation
// answers on /v1, since the MCP answer itself is 200.
func toolError(ctx context.Context, err error, name string, log *slog.Logger) *mcp.CallToolResult {
	text, status := err.Error(), http.StatusInternalServerError
	if p, ok := errors.AsType[problem](err); ok {
		status = p.status
	} else if _, ok := errors.AsType[tooMany](err); ok {
		status = http.StatusTooManyRequests
	} else if _, ok := errors.AsType[badRequest](err); ok {
		status = http.StatusBadRequest
	} else {
		log.Error("mcp: tool failed", "tool", name, "error", err)
		text = "the instance failed to answer; its log has the error"
	}
	requestlog.NoteOf(ctx).SetStatus(status)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// bodyOf returns the Body of a response that also sets headers, or the
// response itself.
func bodyOf(out any) any {
	v := reflect.ValueOf(out)
	if v.Kind() == reflect.Struct {
		if b := v.FieldByName("Body"); b.IsValid() {
			return b.Interface()
		}
	}
	return out
}

func window(w string) *Window {
	if w == "" {
		return nil
	}
	return new(Window(w))
}

func optional[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

type (
	noInput struct{}
	idInput struct {
		ID string `json:"id" jsonschema:"the id the list answered"`
	}
	windowInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 1h, 24h (the default) or 7d"`
	}
	messagesInput struct {
		Q      string   `json:"q,omitempty" jsonschema:"words that must all appear in the recipient, the subject or the message id"`
		Status []string `json:"status,omitempty" jsonschema:"keep messages in any of these states: sent, delivered, deferred, returned"`
		Window string   `json:"window,omitempty" jsonschema:"how far back: 1h, 24h (the default) or 7d"`
		Limit  int      `json:"limit,omitempty" jsonschema:"the most messages to answer, 1 to 100"`
		Cursor string   `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page"`
	}
	ipInput struct {
		Address string `json:"address" jsonschema:"the public IPv4 address"`
	}
	suppressionsInput struct {
		Q      string `json:"q,omitempty" jsonschema:"part of the recipient address"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most records to answer, 1 to 100"`
		Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page"`
	}
	dmarcInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 7d (the default) or 30d"`
		Domain string `json:"domain,omitempty" jsonschema:"keep one domain, by the id list_domains answered"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most rows to answer, 1 to 500"`
	}
	dmarcSourcesInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 7d (the default) or 30d"`
		Domain string `json:"domain,omitempty" jsonschema:"keep one domain, by the id list_domains answered"`
		Class  string `json:"class,omitempty" jsonschema:"keep the sources with mail in one DMARC class: compliant, forwarded, noncompliant or threat"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most rows to answer, 1 to 500"`
	}
	dmarcSeriesInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 7d (the default) or 30d"`
		Domain string `json:"domain,omitempty" jsonschema:"keep one domain, by the id list_domains answered"`
	}
	tlsReportsInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 7d (the default) or 30d"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most reports to answer, 1 to 500"`
	}
	recipientInput struct {
		Recipient string `json:"recipient" jsonschema:"the email address"`
	}
	sourcesInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 1h, 24h (the default) or 7d"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most sources to answer, 1 to 100"`
	}
	queueInput struct {
		Provider      []string `json:"provider,omitempty" jsonschema:"keep mail to any of these mailbox providers, by provider id: gmail, outlook, yahoo, icloud, proton, other"`
		SendingDomain []string `json:"sending_domain,omitempty" jsonschema:"keep mail sent from any of these domains"`
	}
	repliesInput struct {
		Window  string `json:"window,omitempty" jsonschema:"how far back: 1h, 24h (the default) or 7d"`
		Class   string `json:"class,omitempty" jsonschema:"keep deferred (4xx) or returned (5xx and expiries) replies"`
		Limit   int    `json:"limit,omitempty" jsonschema:"the most rows to answer, largest first, 1 to 100"`
		Samples int    `json:"samples,omitempty" jsonschema:"how many reply texts to answer with each row, 0 to 5"`
	}
	providerInput struct {
		Provider string `json:"provider" jsonschema:"the mailbox provider id get_queue answered: gmail, outlook, yahoo, icloud, proton or other"`
	}
	pauseIPInput struct {
		Address string `json:"address" jsonschema:"the public IPv4 address"`
		Reason  string `json:"reason,omitempty" jsonschema:"why, shown with the pause"`
	}
	suppressInput struct {
		Recipient string `json:"recipient" jsonschema:"the email address"`
		Topic     string `json:"topic,omitempty" jsonschema:"* for all mail (the default), *marketing for every marketing message, or a topic name"`
		Note      string `json:"note,omitempty" jsonschema:"why, kept as the record's evidence"`
	}
	unsuppressInput struct {
		Recipient string `json:"recipient" jsonschema:"the email address"`
		Topic     string `json:"topic" jsonschema:"the topic of the record to revoke: *, *marketing or a topic name"`
	}
	domainInput struct {
		Name string `json:"name" jsonschema:"the domain to send from, such as example.com"`
	}
	reportInput struct {
		ID string `json:"id" jsonschema:"the id list_reports answered"`
	}
)

func (s Server) tools(m *mcp.Server, log *slog.Logger) {
	tool(m, log, "list_domains", "Lists the sending domains with their verification status.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListDomains(ctx, ListDomainsRequestObject{})
		})
	tool(m, log, "get_domain", "Shows a sending domain with each DNS record to publish, what DNS answers now and why a record fails.", readOnly,
		func(ctx context.Context, in idInput) (any, error) {
			return s.GetDomain(ctx, GetDomainRequestObject{Id: in.ID})
		})
	tool(m, log, "check_domain", "Checks a sending domain's DNS records now and answers the result.", checks,
		func(ctx context.Context, in idInput) (any, error) {
			return s.CheckDomain(ctx, CheckDomainRequestObject{Id: in.ID})
		})
	tool(m, log, "list_messages", "Lists messages, newest first, with their status, provider and last reply.", readOnly,
		func(ctx context.Context, in messagesInput) (any, error) {
			p := ListMessagesParams{Window: window(in.Window), Q: optional(in.Q), Limit: optional(in.Limit), Cursor: optional(in.Cursor)}
			if len(in.Status) > 0 {
				st := MessageStatusFilter{}
				for _, v := range in.Status {
					st = append(st, MessageStatus(v))
				}
				p.Status = &st
			}
			return s.ListMessages(ctx, ListMessagesRequestObject{Params: p})
		})
	tool(m, log, "get_message", "Shows one message with its events and the SMTP session of each delivery attempt: why it bounced or was deferred.", readOnly,
		func(ctx context.Context, in idInput) (any, error) {
			return s.GetMessage(ctx, GetMessageRequestObject{Id: in.ID})
		})
	tool(m, log, "list_ip_pools", "Lists the IP pools with their sending addresses.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListIpPools(ctx, ListIpPoolsRequestObject{})
		})
	tool(m, log, "get_ip", "Shows a sending address: its provisioning, warm-up day and limit, blocklist listings and recent sends.", readOnly,
		func(ctx context.Context, in ipInput) (any, error) {
			return s.GetIp(ctx, GetIpRequestObject(in))
		})
	tool(m, log, "list_suppressions", "Lists suppression records: addresses the instance does not send to, and why, with how many records each reason holds.", readOnly,
		func(ctx context.Context, in suppressionsInput) (any, error) {
			return s.ListSuppressions(ctx, ListSuppressionsRequestObject{Params: ListSuppressionsParams{Q: optional(in.Q), Limit: optional(in.Limit), Cursor: optional(in.Cursor)}})
		})
	tool(m, log, "get_suppression", "Shows whether an address is suppressed, on which mail and why.", readOnly,
		func(ctx context.Context, in recipientInput) (any, error) {
			return s.GetSuppression(ctx, GetSuppressionRequestObject(in))
		})
	tool(m, log, "get_delivery_stats", "Counts sent, delivered, deferred and returned by the time they happened, for a window, the window before it and each bucket.", readOnly,
		func(ctx context.Context, in windowInput) (any, error) {
			return s.GetDeliveryStats(ctx, GetDeliveryStatsRequestObject{Params: GetDeliveryStatsParams{Window: window(in.Window)}})
		})
	tool(m, log, "list_source_stats", "Counts delivery events by source (API key, test send, account email), the most mail first.", readOnly,
		func(ctx context.Context, in sourcesInput) (any, error) {
			return s.ListSourceStats(ctx, ListSourceStatsRequestObject{Params: ListSourceStatsParams{Window: window(in.Window), Limit: optional(in.Limit)}})
		})
	tool(m, log, "list_reply_stats", "Counts delivery attempts by the reply receiving servers gave (SMTP code, enhanced code and provider), the most first, with sample reply texts: why mail is deferred or returned.", readOnly,
		func(ctx context.Context, in repliesInput) (any, error) {
			p := ListReplyStatsParams{Window: window(in.Window), Limit: optional(in.Limit), Samples: optional(in.Samples)}
			if in.Class != "" {
				p.Class = new(ListReplyStatsParamsClass(in.Class))
			}
			return s.ListReplyStats(ctx, ListReplyStatsRequestObject{Params: p})
		})
	tool(m, log, "get_queue", "Shows what waits to be delivered now: by mailbox provider and age, the oldest message, what expires within 24 hours and the providers paused.", readOnly,
		func(ctx context.Context, in queueInput) (any, error) {
			p := GetStatsQueueParams{}
			if len(in.Provider) > 0 {
				p.Provider = &in.Provider
			}
			if len(in.SendingDomain) > 0 {
				p.SendingDomain = &in.SendingDomain
			}
			return s.GetStatsQueue(ctx, GetStatsQueueRequestObject{Params: p})
		})
	tool(m, log, "get_instance", "Shows the instance's host name and version, each SMTP listener, what waits in the queue and the database size.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.GetInstance(ctx, GetInstanceRequestObject{})
		})
	tool(m, log, "list_findings", "Lists what needs an operator now, failing first and then warnings, each with its code, subject and detail.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListFindings(ctx, ListFindingsRequestObject{})
		})
	tool(m, log, "list_dmarc_sources", "Lists who sends as the instance's domains, from the DMARC aggregate reports receivers sent: by domain and source IP, with the messages that passed DMARC, DKIM and SPF aligned, whether the IP is the instance's, its reverse DNS and known sender, its messages by DMARC class (compliant, forwarded only on evidence, noncompliant from the instance or a known sender, threat from an unknown source) and the fix for its non-compliant mail.", readOnly,
		func(ctx context.Context, in dmarcSourcesInput) (any, error) {
			return s.ListDmarcSources(ctx, ListDmarcSourcesRequestObject{Params: ListDmarcSourcesParams{
				Window: optional(DmarcWindow(in.Window)), Domain: optional(in.Domain), Class: optional(DmarcClass(in.Class)), Limit: optional(in.Limit),
			}})
		})
	tool(m, log, "get_dmarc_series", "Counts the messages of the DMARC aggregate reports by UTC day and DMARC class (compliant, forwarded, noncompliant, threat), every day of the window.", readOnly,
		func(ctx context.Context, in dmarcSeriesInput) (any, error) {
			return s.GetDmarcSeries(ctx, GetDmarcSeriesRequestObject{Params: GetDmarcSeriesParams{Window: optional(DmarcWindow(in.Window)), Domain: optional(in.Domain)}})
		})
	tool(m, log, "list_dmarc_reports", "Lists the DMARC aggregate reports received about the instance's domains, the latest first, with the reporting organization, the period and the messages that passed.", readOnly,
		func(ctx context.Context, in dmarcInput) (any, error) {
			return s.ListDmarcReports(ctx, ListDmarcReportsRequestObject{Params: ListDmarcReportsParams{Window: optional(DmarcWindow(in.Window)), Domain: optional(in.Domain), Limit: optional(in.Limit)}})
		})
	tool(m, log, "list_tls_reports", "Lists the SMTP TLS reports (RFC 8460) senders sent about mail to the instance's inbound, the latest first, with each policy's successful and failed sessions and the failure details, such as an expired certificate.", readOnly,
		func(ctx context.Context, in tlsReportsInput) (any, error) {
			return s.ListTlsReports(ctx, ListTlsReportsRequestObject{Params: ListTlsReportsParams{Window: optional(DmarcWindow(in.Window)), Limit: optional(in.Limit)}})
		})
	tool(m, log, "get_sending_limits", "Shows the instance's sending rate, each provider's limits and backoff, and the API keys' hourly limits with what they sent.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.GetSendingLimits(ctx, GetSendingLimitsRequestObject{})
		})
	tool(m, log, "add_domain", "Adds a sending domain with a new DKIM key and answers the DNS records to publish; check_domain verifies them once published.", changes,
		func(ctx context.Context, in domainInput) (any, error) {
			return s.AddDomain(ctx, AddDomainRequestObject{Body: &AddDomainJSONRequestBody{Name: in.Name}})
		})
	tool(m, log, "add_suppression", "Suppresses an address so the instance sends it no more mail on the topic, as a manual record.", changes,
		func(ctx context.Context, in suppressInput) (any, error) {
			return s.AddSuppression(ctx, AddSuppressionRequestObject{Body: &SuppressionRequest{Recipient: openapi_types.Email(in.Recipient), Topic: in.Topic, Note: optional(in.Note)}})
		})
	tool(m, log, "remove_suppression", "Revokes the active suppression records of an address on a topic, so mail to it is sent again.", stops,
		func(ctx context.Context, in unsuppressInput) (any, error) {
			return s.RemoveSuppression(ctx, RemoveSuppressionRequestObject{Recipient: in.Recipient, Params: RemoveSuppressionParams{Topic: in.Topic}})
		})
	tool(m, log, "pause_queue", "Holds the instance's delivery to a mailbox provider until resume_queue; its mail waits in the queue.", stops,
		func(ctx context.Context, in providerInput) (any, error) {
			return s.PauseQueue(ctx, PauseQueueRequestObject(in))
		})
	tool(m, log, "resume_queue", "Resumes delivery to a paused mailbox provider.", changes,
		func(ctx context.Context, in providerInput) (any, error) {
			return s.ResumeQueue(ctx, ResumeQueueRequestObject(in))
		})
	tool(m, log, "retry_queue", "Moves the next attempt of the mail the instance delivers itself and that waits for a mailbox provider after a deferral to now; refused while the provider is paused.", changes,
		func(ctx context.Context, in providerInput) (any, error) {
			return s.RetryQueue(ctx, RetryQueueRequestObject(in))
		})
	tool(m, log, "pause_ip", "Stops sending from an address until resume_ip; pausing a paused address keeps when it was paused and replaces the reason.", stops,
		func(ctx context.Context, in pauseIPInput) (any, error) {
			return s.PauseIp(ctx, PauseIpRequestObject{Address: in.Address, Body: &PauseIpJSONRequestBody{Reason: optional(in.Reason)}})
		})
	tool(m, log, "resume_ip", "Resumes a paused sending address.", changes,
		func(ctx context.Context, in ipInput) (any, error) {
			return s.ResumeIp(ctx, ResumeIpRequestObject(in))
		})
	tool(m, log, "list_report_fields", "Lists the report datasets with their dimensions and metrics, each with a description and unit, to build a query_report definition.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.GetReportCatalog(ctx, GetReportCatalogRequestObject{})
		})
	tool(m, log, "query_report", "Runs a custom report: a dataset, its metrics, up to two dimensions, filters, a window or start and end, a granularity and the previous period. Answers the range, the totals and the rows as columns and text cells to quote.", readOnly,
		func(ctx context.Context, in ReportQuery) (any, error) {
			def, err := definitionOf(in)
			if err != nil {
				return nil, err
			}
			res, err := s.runDefinition(ctx, def)
			if err != nil {
				return nil, err
			}
			return reportAnswerOf(in, res), nil
		})
	tool(m, log, "list_reports", "Lists the built-in reports, the reports users shared with the instance and the signed-in person's own, with each definition.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListReports(ctx, ListReportsRequestObject{})
		})
	tool(m, log, "run_report", "Runs a report list_reports lists now and answers it as query_report does.", readOnly,
		func(ctx context.Context, in reportInput) (any, error) {
			r, res, err := s.runSaved(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return reportAnswerOf(r.Definition, res), nil
		})
}
