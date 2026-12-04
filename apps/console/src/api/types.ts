import type {
  ApiKey,
  ApiKeyCreated,
  ApiKeyList,
  ApiKeyPermission,
  ApiKeyUpdate,
  AuthState,
  Brand,
  ContactDetail,
  ContactImport,
  ContactImportConfirmation,
  ContactImportRequest,
  ContactList,
  ContactRequest,
  ContactUpdate,
  DeliveryStats,
  DiscoveredIpList,
  DmarcReportList,
  DmarcSeries,
  DmarcSourceList,
  DmarcWindow,
  DomainDetail,
  DomainList,
  FindingList,
  GetDmarcSeriesQuery,
  GetMessageQuery,
  Instance,
  InstanceMtaSts,
  InstanceSettings,
  IpAddress,
  IpDetail,
  IpPool,
  IpPoolList,
  JourneyActivation,
  JourneyChecks,
  JourneyDetail,
  JourneyEnrollmentList,
  JourneyList,
  JourneyReport,
  JourneyRequest,
  JourneyUpdate,
  ListContactsQuery,
  ListDmarcReportsQuery,
  ListDmarcSourcesQuery,
  ListJourneyEnrollmentsQuery,
  ListJourneysQuery,
  ListMessagesQuery,
  ListNewsletterRecipientsQuery,
  ListProviderConnectionsQuery,
  ListReplyStatsQuery,
  ListSuppressionsQuery,
  ListTlsReportsQuery,
  ListWebhookDeliveriesQuery,
  LogInRequest,
  MessageDetail,
  MessageList,
  MessageStatus,
  MetricsReport,
  MtaStsMode,
  NewsletterApproval,
  NewsletterChecks,
  NewsletterDetail,
  NewsletterList,
  NewsletterRecipientList,
  NewsletterReport,
  NewsletterRequest,
  NewsletterStatus,
  NewsletterTemplateList,
  NewsletterTest,
  NewsletterTestRequest,
  NewsletterUpdate,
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
  ReportDataset,
  ReportField,
  ReportQuery,
  ReportResult,
  ReportRow,
  ReportValues,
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
  SuppressionCounts,
  SuppressionDetail,
  SuppressionList,
  SuppressionRequest,
  TestSend,
  TestSendRequest,
  TlsReportList,
  TopicList,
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
  ApiKeyUpdate,
  Author,
  AuthState,
  BlockKind,
  Brand,
  CheckAction,
  CheckStatus,
  Contact,
  ContactCounts,
  ContactDetail,
  ContactField,
  ContactImport,
  ContactImportColumn,
  ContactImportConfirmation,
  ContactImportFindings,
  ContactImportMapping,
  ContactImportRequest,
  ContactImportResult,
  ContactImportRow,
  ContactImportSkip,
  ContactList,
  ContactOutcome,
  ContactReceived,
  ContactRequest,
  ContactSource,
  ContactStatus,
  ContactTopicLeft,
  ContactUpdate,
  DeliveryBucket,
  DeliveryStats,
  DimensionValue,
  DiscoveredIp,
  DiscoveredIpList,
  DmarcClass,
  DmarcClassCounts,
  DmarcDay,
  DmarcFix,
  DmarcReport,
  DmarcReportList,
  DmarcSender,
  DmarcSeries,
  DmarcSource,
  DmarcSourceList,
  DmarcWindow,
  DnsRecordCheck,
  DnsRecordSummary,
  Domain,
  DomainDetail,
  DomainList,
  DomainStatus,
  Finding,
  FindingList,
  GetDmarcSeriesQuery,
  GetMessageQuery,
  HttpExchange,
  Instance,
  InstanceMtaSts,
  InstanceSettings,
  IpAddress,
  IpDetail,
  IpPool,
  IpPoolList,
  Journey,
  JourneyActivation,
  JourneyChange,
  JourneyCheck,
  JourneyCheckGroup,
  JourneyChecks,
  JourneyCondition,
  JourneyConditionKind,
  JourneyCounts,
  JourneyDetail,
  JourneyEdge,
  JourneyEmail,
  JourneyEnrollment,
  JourneyEnrollmentCounts,
  JourneyEnrollmentList,
  JourneyEnrollmentState,
  JourneyList,
  JourneyRenderedEmail,
  JourneyReport,
  JourneyRequest,
  JourneyStatus,
  JourneyStep,
  JourneyStepKind,
  JourneyStepReport,
  JourneyTrigger,
  JourneyTriggerKind,
  JourneyUpdate,
  ListContactsQuery,
  ListDmarcReportsQuery,
  ListDmarcSourcesQuery,
  Listener,
  ListenerSettings,
  ListenerState,
  ListJourneyEnrollmentsQuery,
  ListJourneysQuery,
  ListMessagesQuery,
  ListNewsletterRecipientsQuery,
  ListProviderConnectionsQuery,
  ListReplyStatsQuery,
  ListSuppressionsQuery,
  ListTlsReportsQuery,
  ListWebhookDeliveriesQuery,
  LogInRequest,
  Message,
  MessageDetail,
  MessageList,
  MessageNeighbors,
  MessageStatus,
  MetricDimension,
  MetricName,
  MetricRow,
  MetricsReport,
  MetricValues,
  MtaStsMode,
  Newsletter,
  NewsletterApproval,
  NewsletterBlock,
  NewsletterCheck,
  NewsletterCheckGroup,
  NewsletterChecks,
  NewsletterCounts,
  NewsletterDetail,
  NewsletterList,
  NewsletterRates,
  NewsletterRecipient,
  NewsletterRecipientCounts,
  NewsletterRecipientList,
  NewsletterReport,
  NewsletterReportRates,
  NewsletterRequest,
  NewsletterReview,
  NewsletterStatus,
  NewsletterTemplate,
  NewsletterTemplateList,
  NewsletterTest,
  NewsletterTestRequest,
  NewsletterTotals,
  NewsletterUpdate,
  OutcomeCounts,
  ProviderAccessCheck,
  ProviderAccessRequest,
  ProviderCapability,
  ProviderCapabilityState,
  ProviderCheck,
  ProviderCheckGroup,
  ProviderCheckRun,
  ProviderConfigurationSet,
  ProviderConnection,
  ProviderConnectionDetail,
  ProviderConnectionRequest,
  ProviderConnectionStatus,
  ProviderCredentials,
  ProviderDisconnect,
  ProviderDiscovery,
  ProviderEnforcement,
  ProviderEvent,
  ProviderEventPublishing,
  ProviderEventRoute,
  ProviderEventStream,
  ProviderEventStreamRequest,
  ProviderEventType,
  ProviderIdentity,
  ProviderKind,
  ProviderLimit,
  ProviderMode,
  ProviderRegion,
  ProviderRegionList,
  QueueProviderRow,
  QueueRetry,
  QueueSnapshot,
  QueueState,
  RecordKind,
  RecordState,
  Reply,
  ReplyCategory,
  ReplySampleText,
  ReplyStats,
  ReplyStatsList,
  ReportCatalog,
  ReportDataset,
  ReportField,
  ReportQuery,
  ReportResult,
  ReportRow,
  ReportValues,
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
  TlsReportPolicy,
  Topic,
  TopicList,
  TranscriptLine,
  User,
  Webhook,
  WebhookAttempt,
  WebhookCreate,
  WebhookCreated,
  WebhookDelivery,
  WebhookDeliveryDetail,
  WebhookDeliveryList,
  WebhookDeliveryStatus,
  WebhookEventType,
  WebhookList,
} from "@afluem/api-client";

export const STATS_WINDOWS: StatsWindow[] = ["1h", "24h", "7d"];

export const DMARC_WINDOWS: DmarcWindow[] = ["7d", "30d"];

export const MESSAGE_STATUSES: MessageStatus[] = ["sent", "delivered", "deferred", "returned"];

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
  createApiKey(
    name: string,
    permission: ApiKeyPermission,
    messagesPerHour?: number,
  ): Promise<ApiKeyCreated>;
  updateApiKey(id: string, update: ApiKeyUpdate): Promise<ApiKey>;
  revokeApiKey(id: string): Promise<void>;
  listDomains(): Promise<DomainList>;
  listDmarcSources(query: ListDmarcSourcesQuery): Promise<DmarcSourceList>;
  getDmarcSeries(query: GetDmarcSeriesQuery): Promise<DmarcSeries>;
  listDmarcReports(query: ListDmarcReportsQuery): Promise<DmarcReportList>;
  listTlsReports(query: ListTlsReportsQuery): Promise<TlsReportList>;
  addDomain(name: string): Promise<DomainDetail>;
  listIpPools(): Promise<IpPoolList>;
  getIp(address: string): Promise<IpDetail>;
  addIp(pool: string): Promise<IpAddress>;
  replaceIp(address: string): Promise<IpAddress>;
  listDiscoveredIps(): Promise<DiscoveredIpList>;
  adoptIp(pool: string, allocationId: string): Promise<IpAddress>;
  createIpPool(name: string): Promise<IpPool>;
  deleteIpPool(id: string): Promise<void>;
  moveIp(address: string, pool: string): Promise<IpAddress>;
  pauseIp(address: string, reason?: string): Promise<IpAddress>;
  resumeIp(address: string): Promise<IpAddress>;
  sendTest(request: TestSendRequest): Promise<TestSend>;
  retryQueue(provider: string): Promise<QueueRetry>;
  pauseQueue(provider: string): Promise<QueueState>;
  resumeQueue(provider: string): Promise<QueueState>;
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
  listMessages(query: ListMessagesQuery): Promise<MessageList>;
  getMessage(id: string, query: GetMessageQuery): Promise<MessageDetail>;
  listNewsletters(status?: NewsletterStatus): Promise<NewsletterList>;
  createNewsletter(request: NewsletterRequest): Promise<NewsletterDetail>;
  getNewsletter(id: string): Promise<NewsletterDetail>;
  updateNewsletter(id: string, update: NewsletterUpdate): Promise<NewsletterDetail>;
  getNewsletterChecks(id: string): Promise<NewsletterChecks>;
  approveNewsletter(id: string, approval: NewsletterApproval): Promise<NewsletterDetail>;
  sendNewsletterTest(id: string, request: NewsletterTestRequest): Promise<NewsletterTest>;
  getNewsletterReport(id: string): Promise<NewsletterReport>;
  listNewsletterRecipients(
    id: string,
    query: ListNewsletterRecipientsQuery,
  ): Promise<NewsletterRecipientList>;
  listNewsletterTemplates(): Promise<NewsletterTemplateList>;
  listTopics(): Promise<TopicList>;
  listContacts(query: ListContactsQuery): Promise<ContactList>;
  createContact(request: ContactRequest): Promise<ContactDetail>;
  getContact(id: string): Promise<ContactDetail>;
  updateContact(id: string, update: ContactUpdate): Promise<ContactDetail>;
  createContactImport(request: ContactImportRequest): Promise<ContactImport>;
  getContactImport(id: string): Promise<ContactImport>;
  confirmContactImport(id: string, confirmation: ContactImportConfirmation): Promise<ContactImport>;
  listJourneys(query: ListJourneysQuery): Promise<JourneyList>;
  createJourney(request: JourneyRequest): Promise<JourneyDetail>;
  getJourney(id: string): Promise<JourneyDetail>;
  updateJourney(id: string, update: JourneyUpdate): Promise<JourneyDetail>;
  getJourneyChecks(id: string): Promise<JourneyChecks>;
  activateJourney(id: string, activation: JourneyActivation): Promise<JourneyDetail>;
  pauseJourney(id: string): Promise<JourneyDetail>;
  resumeJourney(id: string): Promise<JourneyDetail>;
  getJourneyReport(id: string): Promise<JourneyReport>;
  listJourneyEnrollments(
    id: string,
    query: ListJourneyEnrollmentsQuery,
  ): Promise<JourneyEnrollmentList>;
  getBrand(): Promise<Brand>;
  putBrand(brand: Brand): Promise<Brand>;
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
