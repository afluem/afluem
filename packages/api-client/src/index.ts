import createClient from "openapi-fetch";
import type { components, paths } from "./schema.d.ts";

type Schemas = components["schemas"];

export type { components, paths };
export type Health = Schemas["Health"];
export type Problem = Schemas["Problem"];
export type Instance = Schemas["Instance"];
export type Listener = Schemas["Listener"];
export type ListenerState = Schemas["ListenerState"];
export type CheckStatus = Schemas["CheckStatus"];
export type StatsWindow = Schemas["StatsWindow"];
export type OutcomeCounts = Schemas["OutcomeCounts"];
export type DeliveryBucket = Schemas["DeliveryBucket"];
export type DeliveryStats = Schemas["DeliveryStats"];
export type SourceType = Schemas["SourceType"];
export type SourceStats = Schemas["SourceStats"];
export type SourceStatsList = Schemas["SourceStatsList"];
export type ReplyCategory = Schemas["ReplyCategory"];
export type ReplyStats = Schemas["ReplyStats"];
export type ReplyStatsList = Schemas["ReplyStatsList"];
export type Finding = Schemas["Finding"];
export type Domain = Schemas["Domain"];
export type IpPool = Schemas["IpPool"];
export type Webhook = Schemas["Webhook"];
export type QueueRetry = Schemas["QueueRetry"];
export type QueueState = Schemas["QueueState"];
export type TestSend = Schemas["TestSend"];
export type TestSendRequest = Schemas["TestSendRequest"];
export type InstanceSettings = Schemas["InstanceSettings"];
export type ListenerSettings = Schemas["ListenerSettings"];
export type SendingLimits = Schemas["SendingLimits"];
export type MailboxLimit = Schemas["MailboxLimit"];
export type SourceLimit = Schemas["SourceLimit"];
export type WebhookList = Schemas["WebhookList"];
export type WebhookCreate = Schemas["WebhookCreate"];
export type WebhookCreated = Schemas["WebhookCreated"];
export type WebhookFormat = Schemas["WebhookFormat"];
export type WebhookEventType = Schemas["WebhookEventType"];
export type WebhookDelivery = Schemas["WebhookDelivery"];
export type WebhookDeliveryList = Schemas["WebhookDeliveryList"];
export type WebhookDeliveryStatus = Schemas["WebhookDeliveryStatus"];
export type WebhookDeliveryDetail = Schemas["WebhookDeliveryDetail"];
export type WebhookAttempt = Schemas["WebhookAttempt"];
export type HttpExchange = Schemas["HttpExchange"];
export type ListWebhookDeliveriesQuery = NonNullable<
  paths["/v1/webhooks/{id}/deliveries"]["get"]["parameters"]["query"]
>;
export type IpPoolList = Schemas["IpPoolList"];
export type DiscoveredIp = Schemas["DiscoveredIp"];
export type DiscoveredIpList = Schemas["DiscoveredIpList"];
export type IpAddress = Schemas["IpAddress"];
export type IpDetail = Schemas["IpDetail"];
export type Suppression = Schemas["Suppression"];
export type SuppressionDetail = Schemas["SuppressionDetail"];
export type SuppressionRequest = Schemas["SuppressionRequest"];
export type SuppressionCounts = Schemas["SuppressionCounts"];
export type SuppressionList = Schemas["SuppressionList"];
export type SuppressionReason = Schemas["SuppressionReason"];
export type ListSuppressionsQuery = NonNullable<
  paths["/v1/suppressions"]["get"]["parameters"]["query"]
>;
export type AuthState = Schemas["AuthState"];
export type User = Schemas["User"];
export type SignUpRequest = Schemas["SignUpRequest"];
export type LogInRequest = Schemas["LogInRequest"];
export type SignUpPending = Schemas["SignUpPending"];
export type SignUpCode = Schemas["SignUpCode"];
export type SignUpSettings = Schemas["SignUpSettings"];
export type SignUpSettingsUpdate = Schemas["SignUpSettingsUpdate"];
export type InstanceMtaSts = Schemas["InstanceMtaSts"];
export type MtaStsMode = Schemas["MtaStsSettingsUpdate"]["mode"];
export type ApiKey = Schemas["ApiKey"];
export type ApiKeyCreated = Schemas["ApiKeyCreated"];
export type ApiKeyUpdate = Schemas["ApiKeyUpdate"];
export type ApiKeyRequest = Schemas["ApiKeyRequest"];
export type ApiKeyPermission = Schemas["ApiKeyPermission"];
export type ApiKeyList = Schemas["ApiKeyList"];
export type McpClient = Schemas["McpClient"];
export type RequestLog = Schemas["RequestLog"];
export type RequestLogDetail = Schemas["RequestLogDetail"];
export type RequestLogList = Schemas["RequestLogList"];
export type RequestLogSource = Schemas["RequestLogSource"];
export type RequestLogStatusClass = Schemas["RequestLogStatusClass"];
export type ListRequestLogsQuery = NonNullable<
  paths["/v1/request-logs"]["get"]["parameters"]["query"]
>;
export type OAuthConsent = Schemas["OAuthConsent"];
export type OAuthConsentAnswer = Schemas["OAuthConsentAnswer"];
export type OAuthRedirect = Schemas["OAuthRedirect"];
export type GetOAuthConsentQuery = paths["/v1/oauth/consent"]["get"]["parameters"]["query"];
export type McpClientList = Schemas["McpClientList"];
export type ListMcpClientsQuery = NonNullable<
  paths["/v1/mcp/clients"]["get"]["parameters"]["query"]
>;
export type DomainList = Schemas["DomainList"];
export type DomainDetail = Schemas["DomainDetail"];
export type DomainStatus = Schemas["DomainStatus"];
export type DomainTracking = Schemas["DomainTracking"];
export type DomainTrackingState = Schemas["DomainTrackingState"];
export type DomainUpdate = Schemas["DomainUpdate"];
export type DnsRecordCheck = Schemas["DnsRecordCheck"];
export type DnsRecordSummary = Schemas["DnsRecordSummary"];
export type RecordKind = Schemas["RecordKind"];
export type RecordState = Schemas["RecordState"];
export type MessageStatus = Schemas["MessageStatus"];
export type Reply = Schemas["Reply"];
export type Message = Schemas["Message"];
export type MessageList = Schemas["MessageList"];
export type MessageDetail = Schemas["MessageDetail"];
export type MessageEngagement = Schemas["MessageEngagement"];
export type EngagementEvent = Schemas["EngagementEvent"];
export type EngagementMachine = Schemas["EngagementMachine"];
export type Session = Schemas["Session"];
export type TranscriptLine = Schemas["TranscriptLine"];
export type MessageNeighbors = Schemas["MessageNeighbors"];
export type GetMessageQuery = NonNullable<paths["/v1/messages/{id}"]["get"]["parameters"]["query"]>;
export type ListMessagesQuery = NonNullable<paths["/v1/messages"]["get"]["parameters"]["query"]>;
export type ListReplyStatsQuery = NonNullable<
  paths["/v1/stats/replies"]["get"]["parameters"]["query"]
>;
export type StatsMetricsQuery = paths["/v1/stats/metrics"]["get"]["parameters"]["query"];
export type DmarcWindow = Schemas["DmarcWindow"];
export type DmarcSource = Schemas["DmarcSource"];
export type DmarcSourceList = Schemas["DmarcSourceList"];
export type DmarcClass = Schemas["DmarcClass"];
export type DmarcClassCounts = Schemas["DmarcClassCounts"];
export type DmarcSender = Schemas["DmarcSender"];
export type DmarcFix = Schemas["DmarcFix"];
export type DmarcDay = Schemas["DmarcDay"];
export type DmarcSeries = Schemas["DmarcSeries"];
export type DmarcReport = Schemas["DmarcReport"];
export type DmarcReportList = Schemas["DmarcReportList"];
export type ListDmarcSourcesQuery = NonNullable<
  paths["/v1/dmarc/sources"]["get"]["parameters"]["query"]
>;
export type GetDmarcSeriesQuery = NonNullable<
  paths["/v1/dmarc/series"]["get"]["parameters"]["query"]
>;
export type ListDmarcReportsQuery = NonNullable<
  paths["/v1/dmarc/reports"]["get"]["parameters"]["query"]
>;
export type TlsReport = Schemas["TlsReport"];
export type TlsReportList = Schemas["TlsReportList"];
export type TlsReportPolicy = Schemas["TlsReportPolicy"];
export type ListTlsReportsQuery = NonNullable<
  paths["/v1/tlsrpt/reports"]["get"]["parameters"]["query"]
>;
export type StatsQueueQuery = NonNullable<paths["/v1/stats/queue"]["get"]["parameters"]["query"]>;
export type MetricName = Schemas["MetricName"];
export type MetricDimension = Schemas["MetricDimension"];
export type MetricValues = Schemas["MetricValues"];
export type MetricRow = Schemas["MetricRow"];
export type MetricsReport = Schemas["MetricsReport"];
export type ReportCatalog = Schemas["ReportCatalog"];
export type ReportDataset = Schemas["ReportDataset"];
export type ReportField = Schemas["ReportField"];
export type ReportQuery = Schemas["ReportQuery"];
export type ReportResult = Schemas["ReportResult"];
export type ReportRow = Schemas["ReportRow"];
export type ReportValues = Schemas["ReportValues"];
export type SavedReport = Schemas["SavedReport"];
export type SavedReportList = Schemas["SavedReportList"];
export type SavedReportInput = Schemas["SavedReportInput"];
export type SavedReportUpdate = Schemas["SavedReportUpdate"];
export type DimensionValue = Schemas["DimensionValue"];
export type QueueSnapshot = Schemas["QueueSnapshot"];
export type QueueMailboxRow = Schemas["QueueMailboxRow"];
export type Node = Schemas["Node"];
export type NodeList = Schemas["NodeList"];
export type NodeSettings = Schemas["NodeSettings"];
export type EngagementCounts = Schemas["EngagementCounts"];
export type EngagementType = Schemas["EngagementType"];
export type UserRef = Schemas["UserRef"];
export type ReplySampleText = Schemas["ReplySampleText"];
export type FindingList = Schemas["FindingList"];
export type ProviderKind = Schemas["ProviderKind"];
export type ProviderMode = Schemas["ProviderMode"];
export type ProviderCredentials = Schemas["ProviderCredentials"];
export type ProviderEnforcement = Schemas["ProviderEnforcement"];
export type ProviderRegion = Schemas["ProviderRegion"];
export type ProviderRegionList = Schemas["ProviderRegionList"];
export type ProviderConnectionRequest = Schemas["ProviderConnectionRequest"];
export type ProviderConnectionStatus = Schemas["ProviderConnectionStatus"];
export type ProviderConnection = Schemas["ProviderConnection"];
export type ProviderAccessRequest = Schemas["ProviderAccessRequest"];
export type ProviderCheck = Schemas["ProviderCheck"];
export type ProviderCheckGroup = Schemas["ProviderCheckGroup"];
export type ProviderAccessCheck = Schemas["ProviderAccessCheck"];
export type ProviderIdentity = Schemas["ProviderIdentity"];
export type ProviderConfigurationSet = Schemas["ProviderConfigurationSet"];
export type ProviderDiscovery = Schemas["ProviderDiscovery"];
export type ProviderEventRoute = Schemas["ProviderEventRoute"];
export type ProviderEventType = Schemas["ProviderEventType"];
export type ProviderEvent = Schemas["ProviderEvent"];
export type ProviderEventPublishing = Schemas["ProviderEventPublishing"];
export type ProviderEventStreamRequest = Schemas["ProviderEventStreamRequest"];
export type ProviderEventStream = Schemas["ProviderEventStream"];
export type ProviderCheckRun = Schemas["ProviderCheckRun"];
export type ProviderCapabilityState = Schemas["ProviderCapabilityState"];
export type ProviderCapability = Schemas["ProviderCapability"];
export type ProviderConnectionDetail = Schemas["ProviderConnectionDetail"];
export type ProviderDisconnect = Schemas["ProviderDisconnect"];
export type ListProviderConnectionsQuery = NonNullable<
  paths["/v1/providers"]["get"]["parameters"]["query"]
>;

/**
 * A typed client for the Afluem API, generated from api/openapi.yaml. It
 * calls the global fetch at request time, so tests can replace it.
 */
export function createAfluemClient(baseUrl = "") {
  return createClient<paths>({ baseUrl, fetch: (request) => globalThis.fetch(request) });
}
