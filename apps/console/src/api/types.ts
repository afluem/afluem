import type {
  DeliveryStats,
  DomainDetail,
  DomainList,
  FindingList,
  GetMessageQuery,
  Instance,
  ListMessagesQuery,
  ListReplyStatsQuery,
  MessageDetail,
  MessageList,
  MessageStatus,
  MetricsReport,
  QueueSnapshot,
  ReplyStatsList,
  SourceStatsList,
  StatsMetricsQuery,
  StatsQueueQuery,
  StatsWindow,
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
  Instance,
  Listener,
  ListenerState,
  ListMessagesQuery,
  ListReplyStatsQuery,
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
  QueueProviderRow,
  QueueSnapshot,
  RecordKind,
  RecordState,
  Reply,
  ReplyCategory,
  ReplySampleText,
  ReplyStats,
  ReplyStatsList,
  Session,
  SourceStats,
  SourceStatsList,
  SourceType,
  StatsMetricsQuery,
  StatsQueueQuery,
  StatsWindow,
  TranscriptLine,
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
  getDomain(id: string): Promise<DomainDetail>;
  checkDomain(id: string): Promise<DomainDetail>;
  listMessages(query: ListMessagesQuery): Promise<MessageList>;
  getMessage(id: string, query: GetMessageQuery): Promise<MessageDetail>;
}
