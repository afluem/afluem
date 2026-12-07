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

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/afluem/afluem/internal/oauth"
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
	inner := auth.RequireBearerToken(srv.verifyToken, &auth.RequireBearerTokenOptions{
		Scopes: []string{MCPScope}, AllowMissingExpiration: true, ResourceMetadataURL: resourceMetadataURL(d.PublicURL),
	})(mcpOperation(h))
	return requestlog.Capture(d.Requests, requestlog.SourceMCP, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limitBody(w, r, BodyLimit) {
			inner.ServeHTTP(w, r)
		}
	}))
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
	if !strings.HasPrefix(token, oauth.AccessTokenPrefix) {
		return nil, fmt.Errorf("%w: sign in over OAuth; the MCP server takes no API key", auth.ErrInvalidToken)
	}
	row, err := oauth.Access(ctx, s.pool, token, now)
	if errors.Is(err, oauth.ErrInvalidAccess) {
		return nil, fmt.Errorf("%w: the access token is unknown, expired or revoked", auth.ErrInvalidToken)
	}
	if err != nil {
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

// tool adds a tool whose handler calls the operation op and answers its
// JSON body, or its problem as a tool error. The role op needs is checked
// here, since a tool does not pass the /v1 middleware.
func tool[In any](m *mcp.Server, log *slog.Logger, name, op, description string, hints *mcp.ToolAnnotations, call func(context.Context, In) (any, error)) {
	mcp.AddTool(m, &mcp.Tool{Name: name, Description: description, Annotations: hints}, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		if info := req.Extra.TokenInfo; info != nil {
			if user, ok := info.Extra["user"].(store.User); ok {
				ctx = context.WithValue(ctx, userContext{}, user)
			}
		}
		if err := requireRole(ctx, op); err != nil {
			return toolError(ctx, err, name, log), nil, nil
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

// toolError answers a failed tool with the status, code and detail the
// operation answers on /v1, and records the status, since the MCP answer
// itself is 200.
func toolError(ctx context.Context, err error, name string, log *slog.Logger) *mcp.CallToolResult {
	a, ok := answerOf(err)
	if !ok {
		log.Error("mcp: tool failed", "tool", name, "error", err)
		a.detail = "the instance failed to answer; its log has the error"
	}
	requestlog.NoteOf(ctx).SetStatus(a.status)
	body, _ := json.Marshal(struct {
		Status int    `json:"status"`
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}{a.status, a.code, a.detail})
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}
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

func list(v []string) *[]string {
	if len(v) == 0 {
		return nil
	}
	return &v
}

func enumList[T ~string](v []string) *[]T {
	if len(v) == 0 {
		return nil
	}
	out := make([]T, len(v))
	for i, s := range v {
		out[i] = T(s)
	}
	return &out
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
		Q             string     `json:"q,omitempty" jsonschema:"one term: a message whose id, provider message id or Message-ID header equals it, or whose recipient or subject starts with it"`
		Status        []string   `json:"status,omitempty" jsonschema:"keep messages in any of these states: sent, delivered, deferred, returned"`
		Source        []string   `json:"source,omitempty" jsonschema:"keep messages from any of these sources, by source id"`
		Mailbox       []string   `json:"mailbox,omitempty" jsonschema:"keep messages to any of these mailboxes: gmail, outlook, yahoo, icloud, proton, other"`
		SendingDomain []string   `json:"sending_domain,omitempty" jsonschema:"keep messages sent from any of these domains"`
		IpPool        []string   `json:"ip_pool,omitempty" jsonschema:"keep messages sent through any of these IP pools, by name"`
		Ip            []string   `json:"ip,omitempty" jsonschema:"keep messages sent from any of these addresses"`
		Engagement    []string   `json:"engagement,omitempty" jsonschema:"keep messages a person opened or clicked: opened, clicked"`
		Window        string     `json:"window,omitempty" jsonschema:"how far back: 1h, 24h (the default) or 7d"`
		Start         *time.Time `json:"start,omitempty" jsonschema:"the start of a fixed range, inclusive, instead of window"`
		End           *time.Time `json:"end,omitempty" jsonschema:"the end of a fixed range, exclusive"`
		Sort          string     `json:"sort,omitempty" jsonschema:"-created_at (newest first, the default) or created_at"`
		Limit         int        `json:"limit,omitempty" jsonschema:"the most messages to answer, 1 to 100"`
		Cursor        string     `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page"`
	}
	ipInput struct {
		Address string `json:"address" jsonschema:"the public IPv4 address"`
	}
	suppressionsInput struct {
		Q      string   `json:"q,omitempty" jsonschema:"part of the recipient address"`
		Reason []string `json:"reason,omitempty" jsonschema:"keep records of any of these reasons: hard_bounce, complaint, manual"`
		Limit  int      `json:"limit,omitempty" jsonschema:"the most records to answer, 1 to 100"`
		Cursor string   `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page"`
	}
	dmarcInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 7d (the default) or 30d"`
		Domain string `json:"domain,omitempty" jsonschema:"keep one domain, by the id list_domains answered"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most rows to answer, 1 to 100"`
		Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page"`
	}
	dmarcSourcesInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 7d (the default) or 30d"`
		Domain string `json:"domain,omitempty" jsonschema:"keep one domain, by the id list_domains answered"`
		Class  string `json:"class,omitempty" jsonschema:"keep the sources with mail in one DMARC class: compliant, forwarded, noncompliant or threat"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most rows to answer, 1 to 100"`
		Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page"`
	}
	dmarcSeriesInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 7d (the default) or 30d"`
		Domain string `json:"domain,omitempty" jsonschema:"keep one domain, by the id list_domains answered"`
	}
	tlsReportsInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 7d (the default) or 30d"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most reports to answer, 1 to 100"`
		Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page"`
	}
	recipientInput struct {
		Recipient string `json:"recipient" jsonschema:"the email address"`
	}
	sourcesInput struct {
		Window string `json:"window,omitempty" jsonschema:"how far back: 1h, 24h (the default) or 7d"`
		Limit  int    `json:"limit,omitempty" jsonschema:"the most sources to answer, 1 to 100"`
	}
	queueInput struct {
		Mailbox       []string `json:"mailbox,omitempty" jsonschema:"keep mail to any of these mailboxes: gmail, outlook, yahoo, icloud, proton, other"`
		SendingDomain []string `json:"sending_domain,omitempty" jsonschema:"keep mail sent from any of these domains"`
	}
	repliesInput struct {
		Window  string `json:"window,omitempty" jsonschema:"how far back: 1h, 24h (the default) or 7d"`
		Class   string `json:"class,omitempty" jsonschema:"keep deferred (4xx) or returned (5xx and expiries) replies"`
		Limit   int    `json:"limit,omitempty" jsonschema:"the most rows to answer, largest first, 1 to 100"`
		Samples int    `json:"samples,omitempty" jsonschema:"how many reply texts to answer with each row, 0 to 5"`
	}
	mailboxInput struct {
		Mailbox string `json:"mailbox" jsonschema:"the mailbox id get_queue answered: gmail, outlook, yahoo, icloud, proton or other"`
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
	tool(m, log, "list_domains", "ListDomains", "Lists the sending domains with their verification status.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListDomains(ctx, ListDomainsRequestObject{})
		})
	tool(m, log, "get_domain", "GetDomain", "Shows a sending domain with each DNS record to publish, what DNS answers now and why a record fails.", readOnly,
		func(ctx context.Context, in idInput) (any, error) {
			return s.GetDomain(ctx, GetDomainRequestObject{Id: in.ID})
		})
	tool(m, log, "check_domain", "CheckDomain", "Checks a sending domain's DNS records now and answers the result.", checks,
		func(ctx context.Context, in idInput) (any, error) {
			return s.CheckDomain(ctx, CheckDomainRequestObject{Id: in.ID})
		})
	tool(m, log, "list_messages", "ListMessages", "Lists messages, newest first, with their status, mailbox, engagement and last reply, filtered as GET /v1/messages filters.", readOnly,
		func(ctx context.Context, in messagesInput) (any, error) {
			p := ListMessagesParams{
				Window: window(in.Window), Q: optional(in.Q), Start: in.Start, End: in.End, Limit: optional(in.Limit), Cursor: optional(in.Cursor),
				Status: enumList[MessageStatus](in.Status), Source: list(in.Source), Mailbox: list(in.Mailbox), SendingDomain: list(in.SendingDomain),
				IpPool: list(in.IpPool), Ip: list(in.Ip), Engagement: enumList[EngagementType](in.Engagement),
			}
			if in.Sort != "" {
				p.Sort = new(MessageSort(in.Sort))
			}
			return s.ListMessages(ctx, ListMessagesRequestObject{Params: p})
		})
	tool(m, log, "get_message", "GetMessage", "Shows one message with its events and the SMTP session of each delivery attempt: why it bounced or was deferred.", readOnly,
		func(ctx context.Context, in idInput) (any, error) {
			return s.GetMessage(ctx, GetMessageRequestObject{Id: in.ID})
		})
	tool(m, log, "list_ip_pools", "ListIpPools", "Lists the IP pools with their sending addresses.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListIpPools(ctx, ListIpPoolsRequestObject{})
		})
	tool(m, log, "get_ip", "GetIp", "Shows a sending address: its provisioning, warm-up day and limit, blocklist listings and recent sends.", readOnly,
		func(ctx context.Context, in ipInput) (any, error) {
			return s.GetIp(ctx, GetIpRequestObject(in))
		})
	tool(m, log, "list_webhooks", "ListWebhooks", "Lists the webhook endpoints with their format (afluem or a provider's, such as resend), events, status and the last day's deliveries.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListWebhooks(ctx, ListWebhooksRequestObject{})
		})
	tool(m, log, "list_suppressions", "ListSuppressions", "Lists suppression records: addresses the instance does not send to, and why, with how many records each reason holds.", readOnly,
		func(ctx context.Context, in suppressionsInput) (any, error) {
			return s.ListSuppressions(ctx, ListSuppressionsRequestObject{Params: ListSuppressionsParams{Q: optional(in.Q), Reason: enumList[SuppressionReason](in.Reason), Limit: optional(in.Limit), Cursor: optional(in.Cursor)}})
		})
	tool(m, log, "get_suppression", "GetSuppression", "Shows whether an address is suppressed, on which mail and why.", readOnly,
		func(ctx context.Context, in recipientInput) (any, error) {
			return s.GetSuppression(ctx, GetSuppressionRequestObject(in))
		})
	tool(m, log, "get_delivery_stats", "GetDeliveryStats", "Counts sent, delivered, deferred and returned by the time they happened, for a window, the window before it and each bucket.", readOnly,
		func(ctx context.Context, in windowInput) (any, error) {
			return s.GetDeliveryStats(ctx, GetDeliveryStatsRequestObject{Params: GetDeliveryStatsParams{Window: window(in.Window)}})
		})
	tool(m, log, "list_source_stats", "ListSourceStats", "Counts delivery events by source (API key, test send, account email), the most mail first.", readOnly,
		func(ctx context.Context, in sourcesInput) (any, error) {
			return s.ListSourceStats(ctx, ListSourceStatsRequestObject{Params: ListSourceStatsParams{Window: window(in.Window), Limit: optional(in.Limit)}})
		})
	tool(m, log, "list_reply_stats", "ListReplyStats", "Counts delivery attempts by the reply receiving servers gave (SMTP code, enhanced code and mailbox), the most first, with sample reply texts: why mail is deferred or returned.", readOnly,
		func(ctx context.Context, in repliesInput) (any, error) {
			p := ListReplyStatsParams{Window: window(in.Window), Limit: optional(in.Limit), Samples: optional(in.Samples)}
			if in.Class != "" {
				p.Class = new(ListReplyStatsParamsClass(in.Class))
			}
			return s.ListReplyStats(ctx, ListReplyStatsRequestObject{Params: p})
		})
	tool(m, log, "get_queue", "GetStatsQueue", "Shows what waits to be delivered now: by mailbox and age, the oldest message, what expires within 24 hours and the mailboxes paused.", readOnly,
		func(ctx context.Context, in queueInput) (any, error) {
			return s.GetStatsQueue(ctx, GetStatsQueueRequestObject{Params: GetStatsQueueParams{Mailbox: list(in.Mailbox), SendingDomain: list(in.SendingDomain)}})
		})
	tool(m, log, "get_instance", "GetInstance", "Shows the instance's host name and version, each SMTP listener, what waits in the queue and the database size.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.GetInstance(ctx, GetInstanceRequestObject{})
		})
	tool(m, log, "list_findings", "ListFindings", "Lists what needs an operator now, failing first and then warnings, each with its code, subject and detail.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListFindings(ctx, ListFindingsRequestObject{})
		})
	tool(m, log, "list_dmarc_sources", "ListDmarcSources", "Lists who sends as the instance's domains, from the DMARC aggregate reports receivers sent: by domain and source IP, with the messages that passed DMARC, DKIM and SPF aligned, whether the IP is the instance's, its reverse DNS and known sender, its messages by DMARC class (compliant, forwarded only on evidence, noncompliant from the instance or a known sender, threat from an unknown source) and the fix for its non-compliant mail.", readOnly,
		func(ctx context.Context, in dmarcSourcesInput) (any, error) {
			return s.ListDmarcSources(ctx, ListDmarcSourcesRequestObject{Params: ListDmarcSourcesParams{
				Window: optional(DmarcWindow(in.Window)), Domain: optional(in.Domain), Class: optional(DmarcClass(in.Class)), Limit: optional(in.Limit), Cursor: optional(in.Cursor),
			}})
		})
	tool(m, log, "get_dmarc_series", "GetDmarcSeries", "Counts the messages of the DMARC aggregate reports by UTC day and DMARC class (compliant, forwarded, noncompliant, threat), every day of the window.", readOnly,
		func(ctx context.Context, in dmarcSeriesInput) (any, error) {
			return s.GetDmarcSeries(ctx, GetDmarcSeriesRequestObject{Params: GetDmarcSeriesParams{Window: optional(DmarcWindow(in.Window)), Domain: optional(in.Domain)}})
		})
	tool(m, log, "list_dmarc_reports", "ListDmarcReports", "Lists the DMARC aggregate reports received about the instance's domains, the latest first, with the reporting organization, the period and the messages that passed.", readOnly,
		func(ctx context.Context, in dmarcInput) (any, error) {
			return s.ListDmarcReports(ctx, ListDmarcReportsRequestObject{Params: ListDmarcReportsParams{Window: optional(DmarcWindow(in.Window)), Domain: optional(in.Domain), Limit: optional(in.Limit), Cursor: optional(in.Cursor)}})
		})
	tool(m, log, "list_tls_reports", "ListTlsReports", "Lists the SMTP TLS reports (RFC 8460) senders sent about mail to the instance's inbound, the latest first, with each policy's successful and failed sessions and the failure details, such as an expired certificate.", readOnly,
		func(ctx context.Context, in tlsReportsInput) (any, error) {
			return s.ListTlsReports(ctx, ListTlsReportsRequestObject{Params: ListTlsReportsParams{Window: optional(DmarcWindow(in.Window)), Limit: optional(in.Limit), Cursor: optional(in.Cursor)}})
		})
	tool(m, log, "get_sending_limits", "GetSendingLimits", "Shows the instance's sending rate, each mailbox's session limits, and the API keys' hourly limits with what they sent.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.GetSendingLimits(ctx, GetSendingLimitsRequestObject{})
		})
	tool(m, log, "add_domain", "AddDomain", "Adds a sending domain with a new DKIM key and answers the DNS records to publish; check_domain verifies them once published. Admin only.", changes,
		func(ctx context.Context, in domainInput) (any, error) {
			return s.AddDomain(ctx, AddDomainRequestObject{Body: &AddDomainJSONRequestBody{Name: in.Name}})
		})
	tool(m, log, "add_suppression", "AddSuppression", "Suppresses an address so the instance sends it no more mail on the topic, as a manual record. Admin only.", changes,
		func(ctx context.Context, in suppressInput) (any, error) {
			return s.AddSuppression(ctx, AddSuppressionRequestObject{Body: &SuppressionRequest{Recipient: openapi_types.Email(in.Recipient), Topic: in.Topic, Note: optional(in.Note)}})
		})
	tool(m, log, "remove_suppression", "RemoveSuppression", "Revokes the active suppression records of an address on a topic, so mail to it is sent again. Admin only.", stops,
		func(ctx context.Context, in unsuppressInput) (any, error) {
			return s.RemoveSuppression(ctx, RemoveSuppressionRequestObject{Recipient: in.Recipient, Params: RemoveSuppressionParams{Topic: in.Topic}})
		})
	tool(m, log, "pause_queue", "PauseQueue", "Holds the instance's delivery to a mailbox until resume_queue; its mail waits in the queue. Admin only.", stops,
		func(ctx context.Context, in mailboxInput) (any, error) {
			return s.PauseQueue(ctx, PauseQueueRequestObject(in))
		})
	tool(m, log, "resume_queue", "ResumeQueue", "Resumes delivery to a paused mailbox. Admin only.", changes,
		func(ctx context.Context, in mailboxInput) (any, error) {
			return s.ResumeQueue(ctx, ResumeQueueRequestObject(in))
		})
	tool(m, log, "retry_queue", "RetryQueue", "Moves the next attempt of the mail the instance delivers itself and that waits for a mailbox after a deferral to now; refused while the mailbox is paused. Admin only.", changes,
		func(ctx context.Context, in mailboxInput) (any, error) {
			return s.RetryQueue(ctx, RetryQueueRequestObject(in))
		})
	tool(m, log, "pause_ip", "PauseIp", "Stops sending from an address until resume_ip; pausing a paused address keeps when it was paused and replaces the reason. Admin only.", stops,
		func(ctx context.Context, in pauseIPInput) (any, error) {
			return s.PauseIp(ctx, PauseIpRequestObject{Address: in.Address, Body: &PauseIpJSONRequestBody{Reason: optional(in.Reason)}})
		})
	tool(m, log, "resume_ip", "ResumeIp", "Resumes a paused sending address. Admin only.", changes,
		func(ctx context.Context, in ipInput) (any, error) {
			return s.ResumeIp(ctx, ResumeIpRequestObject(in))
		})
	tool(m, log, "list_report_fields", "GetReportCatalog", "Lists the report datasets with their dimensions and metrics, each with a description and unit, to build a query_report definition.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.GetReportCatalog(ctx, GetReportCatalogRequestObject{})
		})
	tool(m, log, "query_report", "QueryReport", "Runs a custom report: a dataset, its metrics, up to two dimensions, filters, a window or start and end, a granularity and the previous period. Answers the range, the totals and the rows as columns and text cells to quote.", readOnly,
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
	tool(m, log, "list_reports", "ListReports", "Lists the built-in reports, the reports users shared with the instance and the signed-in person's own, with each definition.", readOnly,
		func(ctx context.Context, _ noInput) (any, error) {
			return s.ListReports(ctx, ListReportsRequestObject{})
		})
	tool(m, log, "run_report", "RunReport", "Runs a report list_reports lists now and answers it as query_report does.", readOnly,
		func(ctx context.Context, in reportInput) (any, error) {
			r, res, err := s.runSaved(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return reportAnswerOf(r.Definition, res), nil
		})
}
