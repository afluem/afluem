import type {
  ApiKey,
  ApiKeyCreated,
  ApiKeyList,
  ApiKeyRequest,
  ApiKeyUpdate,
  AuthState,
  DeliveryStats,
  DiscoveredIpList,
  DmarcReportList,
  DmarcSeries,
  DmarcSourceList,
  DmarcWindow,
  DomainDetail,
  DomainList,
  DomainUpdate,
  EngagementType,
  FindingList,
  GetDmarcSeriesQuery,
  GetMessageQuery,
  GetOAuthConsentQuery,
  Instance,
  InstanceMtaSts,
  InstanceSettings,
  IpAddress,
  IpDetail,
  IpPool,
  IpPoolList,
  ListDmarcReportsQuery,
  ListDmarcSourcesQuery,
  ListMcpClientsQuery,
  ListMessagesQuery,
  ListProviderConnectionsQuery,
  ListReplyStatsQuery,
  ListRequestLogsQuery,
  ListSuppressionsQuery,
  ListTlsReportsQuery,
  ListWebhookDeliveriesQuery,
  LogInRequest,
  McpClientList,
  MessageDetail,
  MessageList,
  MessageStatus,
  MetricsReport,
  MtaStsMode,
  NodeList,
  OAuthConsent,
  OAuthConsentAnswer,
  OAuthRedirect,
  ProviderAccessCheck,
  ProviderAccessRequest,
  ProviderConnection,
  ProviderConnectionDetail,
  ProviderConnectionRequest,
  ProviderDisconnect,
  ProviderDiscovery,
  ProviderEventStream,
  ProviderEventStreamRequest,
  ProviderRegionList,
  QueueRetry,
  QueueSnapshot,
  QueueState,
  ReplyStatsList,
  ReportCatalog,
  ReportQuery,
  ReportResult,
  RequestLogDetail,
  RequestLogList,
  SavedReport,
  SavedReportInput,
  SavedReportList,
  SavedReportUpdate,
  SendingLimits,
  SignUpCode,
  SignUpPending,
  SignUpRequest,
  SignUpSettings,
  SignUpSettingsUpdate,
  SourceStatsList,
  StatsMetricsQuery,
  StatsQueueQuery,
  StatsWindow,
  Suppression,
  SuppressionDetail,
  SuppressionList,
  SuppressionRequest,
  TestSend,
  TestSendRequest,
  TlsReportList,
  User,
  Webhook,
  WebhookCreate,
  WebhookCreated,
  WebhookDeliveryDetail,
  WebhookDeliveryList,
  WebhookList,
} from "@afluem/api-client";

export type {
  ApiKey,
  ApiKeyCreated,
  ApiKeyList,
  ApiKeyPermission,
  ApiKeyRequest,
  ApiKeyUpdate,
  AuthState,
  CheckStatus,
  DeliveryBucket,
  DeliveryStats,
  DiscoveredIp,
  DiscoveredIpList,
  DmarcClass,
  DmarcClassCounts,
  DmarcFix,
  DmarcReport,
  DmarcReportList,
  DmarcSender,
  DmarcSeries,
  DmarcSource,
  DmarcSourceList,
  DmarcWindow,
  DnsRecordCheck,
  Domain,
  DomainDetail,
  DomainList,
  DomainStatus,
  DomainTracking,
  DomainTrackingState,
  DomainUpdate,
  EngagementCounts,
  EngagementEvent,
  EngagementMachine,
  EngagementType,
  Finding,
  GetDmarcSeriesQuery,
  GetMessageQuery,
  GetOAuthConsentQuery,
  HttpExchange,
  Instance,
  InstanceMtaSts,
  InstanceSettings,
  IpAddress,
  IpDetail,
  IpPool,
  IpPoolList,
  ListDmarcReportsQuery,
  ListDmarcSourcesQuery,
  Listener,
  ListenerSettings,
  ListenerState,
  ListMcpClientsQuery,
  ListMessagesQuery,
  ListProviderConnectionsQuery,
  ListReplyStatsQuery,
  ListRequestLogsQuery,
  ListSuppressionsQuery,
  ListTlsReportsQuery,
  ListWebhookDeliveriesQuery,
  LogInRequest,
  MailboxLimit,
  McpClient,
  McpClientList,
  Message,
  MessageDetail,
  MessageEngagement,
  MessageList,
  MessageStatus,
  MetricDimension,
  MetricName,
  MetricRow,
  MetricsReport,
  MetricValues,
  MtaStsMode,
  Node,
  NodeList,
  NodeSettings,
  OAuthConsent,
  OAuthConsentAnswer,
  OAuthRedirect,
  OutcomeCounts,
  ProviderAccessCheck,
  ProviderAccessRequest,
  ProviderCapability,
  ProviderCapabilityState,
  ProviderCheckGroup,
  ProviderCheckRun,
  ProviderConfigurationSet,
  ProviderConnection,
  ProviderConnectionDetail,
  ProviderConnectionRequest,
  ProviderCredentials,
  ProviderDiscovery,
  ProviderEvent,
  ProviderEventPublishing,
  ProviderEventRoute,
  ProviderEventStream,
  ProviderEventStreamRequest,
  ProviderEventType,
  ProviderIdentity,
  ProviderRegion,
  ProviderRegionList,
  QueueMailboxRow,
  QueueRetry,
  QueueSnapshot,
  QueueState,
  RecordKind,
  RecordState,
  Reply,
  ReplyCategory,
  ReplyStats,
  ReplyStatsList,
  ReportCatalog,
  ReportDataset,
  ReportField,
  ReportQuery,
  ReportResult,
  ReportRow,
  ReportValues,
  RequestLog,
  RequestLogDetail,
  RequestLogList,
  RequestLogSource,
  RequestLogStatusClass,
  SavedReport,
  SavedReportInput,
  SavedReportList,
  SavedReportUpdate,
  SendingLimits,
  Session,
  SignUpCode,
  SignUpPending,
  SignUpRequest,
  SignUpSettings,
  SignUpSettingsUpdate,
  SourceLimit,
  SourceStats,
  SourceStatsList,
  SourceType,
  StatsMetricsQuery,
  StatsQueueQuery,
  StatsWindow,
  Suppression,
  SuppressionCounts,
  SuppressionDetail,
  SuppressionList,
  SuppressionReason,
  SuppressionRequest,
  TestSend,
  TestSendRequest,
  TlsReport,
  TlsReportList,
  TranscriptLine,
  User,
  UserRef,
  Webhook,
  WebhookAttempt,
  WebhookCreate,
  WebhookCreated,
  WebhookDelivery,
  WebhookDeliveryDetail,
  WebhookDeliveryList,
  WebhookDeliveryStatus,
  WebhookEventType,
  WebhookFormat,
  WebhookList,
} from "@afluem/api-client";

export const STATS_WINDOWS: StatsWindow[] = ["1h", "24h", "7d"];

export const DMARC_WINDOWS: DmarcWindow[] = ["7d", "30d"];

export const MESSAGE_STATUSES: MessageStatus[] = ["sent", "delivered", "deferred", "returned"];

export const ENGAGEMENT_TYPES: EngagementType[] = ["opened", "clicked"];

/** The operations the console calls, one method per operationId of api/openapi.yaml. */
export interface Api {
  getInstance(): Promise<Instance>;
  getDeliveryStats(window: StatsWindow): Promise<DeliveryStats>;
  listSourceStats(window: StatsWindow, limit?: number): Promise<SourceStatsList>;
  listReplyStats(query: ListReplyStatsQuery): Promise<ReplyStatsList>;
  getStatsMetrics(query: StatsMetricsQuery): Promise<MetricsReport>;
  getReportCatalog(): Promise<ReportCatalog>;
  queryReport(query: ReportQuery): Promise<ReportResult>;
  listReports(): Promise<SavedReportList>;
  getReport(id: string): Promise<SavedReport>;
  createReport(report: SavedReportInput): Promise<SavedReport>;
  updateReport(id: string, update: SavedReportUpdate): Promise<SavedReport>;
  deleteReport(id: string): Promise<void>;
  getStatsQueue(query: StatsQueueQuery): Promise<QueueSnapshot>;
  listFindings(): Promise<FindingList>;
  getAuthState(): Promise<AuthState>;
  /** The first admin, signed in; later, a pending sign up whose code went by email. */
  signUp(request: SignUpRequest): Promise<User | SignUpPending>;
  verifySignUp(request: SignUpCode): Promise<User>;
  getSignUpSettings(): Promise<SignUpSettings>;
  updateSignUpSettings(request: SignUpSettingsUpdate): Promise<SignUpSettings>;
  updateMtaStsSettings(mode: MtaStsMode): Promise<InstanceMtaSts>;
  logIn(request: LogInRequest): Promise<User>;
  logOut(): Promise<void>;
  getMe(): Promise<User>;
  listApiKeys(): Promise<ApiKeyList>;
  createApiKey(request: ApiKeyRequest): Promise<ApiKeyCreated>;
  updateApiKey(id: string, update: ApiKeyUpdate): Promise<ApiKey>;
  revokeApiKey(id: string): Promise<void>;
  listMcpClients(query: ListMcpClientsQuery): Promise<McpClientList>;
  listRequestLogs(query: ListRequestLogsQuery): Promise<RequestLogList>;
  getRequestLog(id: string): Promise<RequestLogDetail>;
  disconnectMcpClient(id: string): Promise<void>;
  getOAuthConsent(query: GetOAuthConsentQuery): Promise<OAuthConsent>;
  answerOAuthConsent(answer: OAuthConsentAnswer): Promise<OAuthRedirect>;
  listDomains(): Promise<DomainList>;
  listDmarcSources(query: ListDmarcSourcesQuery): Promise<DmarcSourceList>;
  getDmarcSeries(query: GetDmarcSeriesQuery): Promise<DmarcSeries>;
  listDmarcReports(query: ListDmarcReportsQuery): Promise<DmarcReportList>;
  listTlsReports(query: ListTlsReportsQuery): Promise<TlsReportList>;
  addDomain(name: string): Promise<DomainDetail>;
  listIpPools(): Promise<IpPoolList>;
  listNodes(): Promise<NodeList>;
  getIp(address: string): Promise<IpDetail>;
  addIp(pool: string): Promise<IpAddress>;
  replaceIp(address: string): Promise<IpAddress>;
  listDiscoveredIps(): Promise<DiscoveredIpList>;
  adoptIp(pool: string, allocationId: string): Promise<IpAddress>;
  createIpPool(name: string): Promise<IpPool>;
  deleteIpPool(pool: string): Promise<void>;
  moveIp(address: string, pool: string): Promise<IpAddress>;
  pauseIp(address: string, reason?: string): Promise<IpAddress>;
  resumeIp(address: string): Promise<IpAddress>;
  sendTest(request: TestSendRequest): Promise<TestSend>;
  retryQueue(mailbox: string): Promise<QueueRetry>;
  pauseQueue(mailbox: string): Promise<QueueState>;
  resumeQueue(mailbox: string): Promise<QueueState>;
  getInstanceSettings(): Promise<InstanceSettings>;
  getSendingLimits(): Promise<SendingLimits>;
  listWebhooks(): Promise<WebhookList>;
  createWebhook(request: WebhookCreate): Promise<WebhookCreated>;
  deleteWebhook(id: string): Promise<void>;
  getWebhook(id: string): Promise<Webhook>;
  listWebhookDeliveries(
    id: string,
    query: ListWebhookDeliveriesQuery,
  ): Promise<WebhookDeliveryList>;
  getWebhookDelivery(id: string, deliveryId: string): Promise<WebhookDeliveryDetail>;
  disableWebhook(id: string): Promise<Webhook>;
  enableWebhook(id: string): Promise<Webhook>;
  redeliverWebhook(id: string, deliveryId: string): Promise<WebhookDeliveryDetail>;
  listSuppressions(query: ListSuppressionsQuery): Promise<SuppressionList>;
  getSuppression(recipient: string): Promise<SuppressionDetail>;
  addSuppression(request: SuppressionRequest): Promise<Suppression>;
  removeSuppression(recipient: string, topic: string): Promise<void>;
  getDomain(id: string): Promise<DomainDetail>;
  checkDomain(id: string): Promise<DomainDetail>;
  updateDomain(id: string, request: DomainUpdate): Promise<DomainDetail>;
  listMessages(query: ListMessagesQuery): Promise<MessageList>;
  getMessage(id: string, query: GetMessageQuery): Promise<MessageDetail>;
  listProviderConnections(query: ListProviderConnectionsQuery): Promise<ProviderRegionList>;
  createProviderConnection(request: ProviderConnectionRequest): Promise<ProviderConnection>;
  getProviderConnection(id: string): Promise<ProviderConnectionDetail>;
  verifyProviderAccess(id: string, request: ProviderAccessRequest): Promise<ProviderAccessCheck>;
  getProviderDiscovery(id: string): Promise<ProviderDiscovery>;
  getProviderEventStream(id: string): Promise<ProviderEventStream>;
  putProviderEventStream(
    id: string,
    request: ProviderEventStreamRequest,
  ): Promise<ProviderEventStream>;
  checkProviderConnection(id: string): Promise<ProviderConnectionDetail>;
  disconnectProviderConnection(id: string, request: ProviderDisconnect): Promise<void>;
}
