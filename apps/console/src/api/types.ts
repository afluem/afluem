import type {
  DeliveryStats,
  FindingList,
  Instance,
  ListMessagesQuery,
  MessageList,
  MessageStatus,
  ReplyStatsList,
  SourceStatsList,
  StatsWindow,
} from "@afluem/api-client";

export type {
  CheckStatus,
  DeliveryBucket,
  DeliveryStats,
  Finding,
  FindingList,
  Instance,
  Listener,
  ListenerState,
  ListMessagesQuery,
  Message,
  MessageList,
  MessageStatus,
  OutcomeCounts,
  Reply,
  ReplyCategory,
  ReplyStats,
  ReplyStatsList,
  SourceStats,
  SourceStatsList,
  SourceType,
  StatsWindow,
} from "@afluem/api-client";

export const STATS_WINDOWS: StatsWindow[] = ["1h", "24h", "7d"];

export const MESSAGE_STATUSES: MessageStatus[] = ["delivered", "deferred", "returned"];

/** The operations the console calls, one method per operationId of api/openapi.yaml. */
export interface Api {
  getInstance(): Promise<Instance>;
  getDeliveryStats(window: StatsWindow): Promise<DeliveryStats>;
  listSourceStats(window: StatsWindow, limit?: number): Promise<SourceStatsList>;
  listReplyStats(window: StatsWindow, limit?: number): Promise<ReplyStatsList>;
  listFindings(): Promise<FindingList>;
  listMessages(query: ListMessagesQuery): Promise<MessageList>;
}
