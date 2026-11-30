import type {
  DeliveryStats,
  DomainDetail,
  DomainList,
  FindingList,
  GetMessageQuery,
  Instance,
  InstanceSettings,
  IpAddress,
  IpDetail,
  IpPoolList,
  ListMessagesQuery,
  ListReplyStatsQuery,
  ListSuppressionsQuery,
  ListWebhookDeliveriesQuery,
  MessageDetail,
  MessageList,
  MessageStatus,
  MetricsReport,
  QueueRetry,
  QueueSnapshot,
  QueueState,
  ReplyStatsList,
  SendingLimits,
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
  Webhook,
  WebhookDeliveryDetail,
  WebhookDeliveryList,
  WebhookList,
} from "@afluem/api-client";

export type {
  CheckStatus,
  DeliveryBucket,
  DeliveryStats,
  DimensionValue,
  DnsRecordCheck,
  DnsRecordSummary,
  Domain,
  DomainDetail,
  DomainList,
  DomainStatus,
  Finding,
  FindingList,
  GetMessageQuery,
  HttpExchange,
  Instance,
  InstanceSettings,
  IpAddress,
  IpDetail,
  IpPool,
  IpPoolList,
  Listener,
  ListenerSettings,
  ListenerState,
  ListMessagesQuery,
  ListReplyStatsQuery,
  ListSuppressionsQuery,
  ListWebhookDeliveriesQuery,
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
  OutcomeCounts,
  ProviderLimit,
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
  SendingLimits,
  Session,
  SourceLimit,
  SourceStats,
  SourceStatsList,
  SourceType,
  StatsMetricsQuery,
  StatsQueueQuery,
  StatsWindow,
  Suppression,
  SuppressionDetail,
  SuppressionList,
  SuppressionReason,
  SuppressionRequest,
  TestSend,
  TestSendRequest,
  TranscriptLine,
  Webhook,
  WebhookAttempt,
  WebhookDelivery,
  WebhookDeliveryDetail,
  WebhookDeliveryList,
  WebhookDeliveryStatus,
  WebhookEventType,
  WebhookList,
} from "@afluem/api-client";

export const STATS_WINDOWS: StatsWindow[] = ["1h", "24h", "7d"];

export const MESSAGE_STATUSES: MessageStatus[] = ["delivered", "deferred", "returned"];

/** The operations the console calls, one method per operationId of api/openapi.yaml. */
export interface Api {
  getInstance(): Promise<Instance>;
  getDeliveryStats(window: StatsWindow): Promise<DeliveryStats>;
  listSourceStats(window: StatsWindow, limit?: number): Promise<SourceStatsList>;
  listReplyStats(query: ListReplyStatsQuery): Promise<ReplyStatsList>;
  getStatsMetrics(query: StatsMetricsQuery): Promise<MetricsReport>;
  getStatsQueue(query: StatsQueueQuery): Promise<QueueSnapshot>;
  listFindings(): Promise<FindingList>;
  listDomains(): Promise<DomainList>;
  addDomain(name: string): Promise<DomainDetail>;
  listIpPools(): Promise<IpPoolList>;
  getIp(address: string): Promise<IpDetail>;
  addIp(pool: string, address: string): Promise<IpAddress>;
  sendTest(request: TestSendRequest): Promise<TestSend>;
  retryQueue(provider: string): Promise<QueueRetry>;
  pauseQueue(provider: string): Promise<QueueState>;
  resumeQueue(provider: string): Promise<QueueState>;
  getInstanceSettings(): Promise<InstanceSettings>;
  getSendingLimits(): Promise<SendingLimits>;
  listWebhooks(): Promise<WebhookList>;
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
}
