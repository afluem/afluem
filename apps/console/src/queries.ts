import {
  infiniteQueryOptions,
  keepPreviousData,
  MutationCache,
  QueryCache,
  QueryClient,
  queryOptions,
  useQuery,
} from "@tanstack/react-query";
import { useEffect } from "react";
import {
  ApiError,
  api,
  currentScenario,
  type GetDmarcSeriesQuery,
  type GetMessageQuery,
  type ListDmarcReportsQuery,
  type ListDmarcSourcesQuery,
  type ListMessagesQuery,
  type ListReplyStatsQuery,
  type ListRequestLogsQuery,
  type ListSuppressionsQuery,
  type ListTlsReportsQuery,
  type ListWebhookDeliveriesQuery,
  type ReportQuery,
  type StatsMetricsQuery,
  type StatsQueueQuery,
  type StatsWindow,
} from "./api/index.ts";

/** The longest Retry-After, in seconds, a query waits out before it asks once more. */
export const MAX_RETRY_AFTER = 30;

/** A 429 or 503 whose Retry-After the console waits out once instead of showing the error. */
const waits = (error: ApiError) =>
  (error.status === 429 || error.status === 503) &&
  error.retryAfter !== undefined &&
  error.retryAfter <= MAX_RETRY_AFTER;

/**
 * One client for the app and its tests, so both retry the same way. A query
 * that failed without an answer is asked once more; a 429 or 503 is asked once
 * more after its Retry-After, when that is at most MAX_RETRY_AFTER seconds. A
 * 401 while a user is signed in drops the user once, so the console shows Log in.
 */
export function createQueryClient() {
  const signOut = (error: Error) => {
    if (!(error instanceof ApiError) || error.status !== 401) return;
    const { queryKey } = meQuery();
    const me = client.getQueryState(queryKey);
    if (!me?.data) return;
    void client.resetQueries({ queryKey, exact: true });
  };
  const client: QueryClient = new QueryClient({
    queryCache: new QueryCache({ onError: signOut }),
    mutationCache: new MutationCache({ onError: signOut }),
    defaultOptions: {
      queries: {
        retry: (failures, error) => failures < 1 && (!(error instanceof ApiError) || waits(error)),
        retryDelay: (_failures, error) =>
          error instanceof ApiError && waits(error) ? (error.retryAfter ?? 0) * 1000 : 500,
      },
    },
  });
  return client;
}

const key = (...parts: unknown[]) => [...parts, { scenario: currentScenario() ?? null }];

export const PAGE_SIZE = 25;

const LIVE = 30_000;
const PROVISIONING = 2_000;

const pages = <P extends { has_more: boolean; next_cursor?: string }>(
  queryKey: unknown[],
  fetch: (cursor: string | undefined) => Promise<P>,
) =>
  infiniteQueryOptions({
    queryKey,
    queryFn: ({ pageParam }) => fetch(pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    placeholderData: keepPreviousData,
  });

/** Every page of a list, read in turn, as one page. */
async function every<T, P extends { data: T[]; has_more: boolean; next_cursor?: string }>(
  fetch: (cursor: string | undefined) => Promise<P>,
): Promise<P> {
  let page = await fetch(undefined);
  const data = [...page.data];
  while (page.has_more && page.next_cursor) {
    page = await fetch(page.next_cursor);
    data.push(...page.data);
  }
  return { ...page, data, has_more: false, next_cursor: undefined };
}

export function useWantedPages<T>(
  list: {
    data?: { pages: { data: T[]; total: number; total_capped?: boolean }[] };
    hasNextPage: boolean;
    isFetchingNextPage: boolean;
    isPlaceholderData: boolean;
    fetchNextPage: () => Promise<unknown>;
  },
  wanted: number,
) {
  const { data, hasNextPage, isFetchingNextPage, isPlaceholderData, fetchNextPage } = list;
  const loaded = data?.pages.length ?? 0;
  useEffect(() => {
    if (data && !isPlaceholderData && loaded < wanted && hasNextPage && !isFetchingNextPage)
      void fetchNextPage();
  }, [data, isPlaceholderData, loaded, wanted, hasNextPage, isFetchingNextPage, fetchNextPage]);
  const rows = data?.pages.flatMap((p) => p.data).slice(0, wanted * PAGE_SIZE) ?? [];
  const total = data?.pages[0]?.total ?? 0;
  const totalCapped = data?.pages[0]?.total_capped ?? false;
  return {
    rows,
    total,
    more: {
      shown: rows.length,
      total,
      totalCapped,
      step: PAGE_SIZE,
      loading: isFetchingNextPage || (loaded < wanted && hasNextPage),
    },
  };
}

export const instanceQuery = () =>
  queryOptions({
    queryKey: key("instance"),
    queryFn: () => api.getInstance(),
    refetchInterval: 30_000,
  });

export const deliveryStatsQuery = (window: StatsWindow, live = false) =>
  queryOptions({
    queryKey: key("stats", "delivery", window),
    queryFn: () => api.getDeliveryStats(window),
    placeholderData: keepPreviousData,
    refetchInterval: live ? LIVE : false,
  });

export const sourceStatsQuery = (window: StatsWindow, live = false) =>
  queryOptions({
    queryKey: key("stats", "sources", window),
    queryFn: () => api.listSourceStats(window, 10),
    placeholderData: keepPreviousData,
    refetchInterval: live ? LIVE : false,
  });

export const replyStatsQuery = (window: StatsWindow, live = false) =>
  queryOptions({
    queryKey: key("stats", "replies", window),
    queryFn: () => api.listReplyStats({ window, limit: 5 }),
    placeholderData: keepPreviousData,
    refetchInterval: live ? LIVE : false,
  });

export const findingsQuery = (live = false) =>
  queryOptions({
    queryKey: key("findings"),
    queryFn: () => api.listFindings(),
    refetchInterval: live ? LIVE : false,
  });

/** The pages of one list of messages; the page in the URL decides how many are fetched. */
export const messagesQuery = (filter: Omit<ListMessagesQuery, "cursor" | "limit">) =>
  pages(key("messages", filter), (cursor) =>
    api.listMessages({ ...filter, limit: PAGE_SIZE, cursor }),
  );

export const metricsQuery = (query: StatsMetricsQuery, live: boolean) =>
  queryOptions({
    queryKey: key("stats", "metrics", query),
    queryFn: () => api.getStatsMetrics(query),
    placeholderData: keepPreviousData,
    refetchInterval: live ? LIVE : false,
  });

export const queueQuery = (query: StatsQueueQuery, live = true) =>
  queryOptions({
    queryKey: key("stats", "queue", query),
    queryFn: () => api.getStatsQueue(query),
    placeholderData: keepPreviousData,
    refetchInterval: live ? LIVE : false,
  });

export const replyQuery = (query: ListReplyStatsQuery, live: boolean) =>
  queryOptions({
    queryKey: key("stats", "replies", query),
    queryFn: () => api.listReplyStats(query),
    placeholderData: keepPreviousData,
    refetchInterval: live ? LIVE : false,
  });

export const messageQuery = (id: string, list: GetMessageQuery) =>
  queryOptions({
    queryKey: key("message", id, list),
    queryFn: () => api.getMessage(id, list),
    placeholderData: keepPreviousData,
  });

export const domainsQuery = () =>
  queryOptions({ queryKey: key("domains"), queryFn: () => api.listDomains() });

export const domainQuery = (id: string) =>
  queryOptions({ queryKey: key("domains", id), queryFn: () => api.getDomain(id) });

export const dmarcSourcesQuery = (query: ListDmarcSourcesQuery) =>
  queryOptions({
    queryKey: key("dmarc-sources", query),
    queryFn: () => every((cursor) => api.listDmarcSources({ ...query, cursor })),
    placeholderData: keepPreviousData,
  });

export const dmarcSeriesQuery = (query: GetDmarcSeriesQuery) =>
  queryOptions({
    queryKey: key("dmarc-series", query),
    queryFn: () => api.getDmarcSeries(query),
    placeholderData: keepPreviousData,
  });

export const dmarcReportsQuery = (query: ListDmarcReportsQuery) =>
  queryOptions({
    queryKey: key("dmarc-reports", query),
    queryFn: () => every((cursor) => api.listDmarcReports({ ...query, cursor })),
    placeholderData: keepPreviousData,
  });

export const tlsReportsQuery = (query: ListTlsReportsQuery) =>
  queryOptions({
    queryKey: key("tls-reports", query),
    queryFn: () => every((cursor) => api.listTlsReports({ ...query, cursor })),
    placeholderData: keepPreviousData,
  });

export const ipPoolsQuery = () =>
  queryOptions({
    queryKey: key("ip-pools"),
    queryFn: () => api.listIpPools(),
    refetchInterval: (q) =>
      q.state.data?.data.some((p) => p.ips.some((ip) => ip.state === "provisioning"))
        ? PROVISIONING
        : LIVE,
  });

/** The pages of the suppression list; the page in the URL decides how many are fetched. */
export const suppressionsQuery = (query: Omit<ListSuppressionsQuery, "cursor" | "limit">) =>
  pages(key("suppressions", query), (cursor) =>
    api.listSuppressions({ ...query, limit: PAGE_SIZE, cursor }),
  );

export const webhooksQuery = () =>
  queryOptions({
    queryKey: key("webhooks"),
    queryFn: () => api.listWebhooks(),
    refetchInterval: LIVE,
  });

export const webhookQuery = (id: string) =>
  queryOptions({
    queryKey: key("webhooks", id),
    queryFn: () => api.getWebhook(id),
    refetchInterval: LIVE,
  });

/** The pages of one endpoint's deliveries; the page in the URL decides how many are fetched. */
export const webhookDeliveriesQuery = (
  id: string,
  query: Omit<ListWebhookDeliveriesQuery, "cursor" | "limit">,
) =>
  pages(key("webhooks", id, "deliveries", query), (cursor) =>
    api.listWebhookDeliveries(id, { ...query, limit: PAGE_SIZE, cursor }),
  );

export const webhookDeliveryQuery = (id: string, deliveryId: string) =>
  queryOptions({
    queryKey: key("webhooks", id, "deliveries", deliveryId),
    queryFn: () => api.getWebhookDelivery(id, deliveryId),
  });

export const instanceSettingsQuery = () =>
  queryOptions({ queryKey: key("settings", "instance"), queryFn: () => api.getInstanceSettings() });

export const sendingLimitsQuery = () =>
  queryOptions({
    queryKey: key("settings", "sending-limits"),
    queryFn: () => api.getSendingLimits(),
    refetchInterval: LIVE,
  });

/** The 4xx replies of one mailbox over the last 24 hours, the most frequent first. */
export const QUEUE_REPLIES = { window: "24h", class: "deferred", limit: 10 } as const;

export const queueRepliesQuery = (mailbox: string, live = true) =>
  queryOptions({
    queryKey: key("stats", "replies", "queue", mailbox),
    queryFn: () => api.listReplyStats({ ...QUEUE_REPLIES, mailbox: [mailbox] }),
    refetchInterval: live ? LIVE : false,
  });

export const nodesQuery = () =>
  queryOptions({ queryKey: key("nodes"), queryFn: () => api.listNodes(), refetchInterval: LIVE });

export const discoveredIpsQuery = () =>
  queryOptions({ queryKey: key("ips", "discovered"), queryFn: () => api.listDiscoveredIps() });

export const ipQuery = (address: string) =>
  queryOptions({
    queryKey: key("ips", address),
    queryFn: () => api.getIp(address),
    refetchInterval: (q) => (q.state.data?.state === "provisioning" ? PROVISIONING : LIVE),
  });

export const suppressionQuery = (recipient: string) =>
  queryOptions({
    queryKey: key("suppressions", "one", recipient),
    queryFn: () => api.getSuppression(recipient),
  });

export const authStateQuery = () =>
  queryOptions({ queryKey: key("auth", "state"), queryFn: () => api.getAuthState() });

export const signUpSettingsQuery = () =>
  queryOptions({ queryKey: key("settings", "sign-up"), queryFn: () => api.getSignUpSettings() });

export const meQuery = () =>
  queryOptions({ queryKey: key("auth", "me"), queryFn: () => api.getMe(), retry: false });

/** Whether the signed-in user may change the instance: false only once a member is known. */
export const useAdmin = () => useQuery(meQuery()).data?.role !== "member";

export const apiKeysQuery = () =>
  queryOptions({ queryKey: key("api-keys"), queryFn: () => api.listApiKeys() });

export const requestLogsQuery = (filter: Omit<ListRequestLogsQuery, "cursor" | "limit">) =>
  pages(key("request-logs", filter), (cursor) =>
    api.listRequestLogs({ ...filter, limit: PAGE_SIZE, cursor }),
  );

export const recentFailuresQuery = () =>
  queryOptions({
    queryKey: key("request-logs", "failures"),
    queryFn: () => api.listRequestLogs({ window: "24h", status: ["4xx", "5xx"], limit: 5 }),
    refetchInterval: LIVE,
  });

export const requestLogQuery = (id: string) =>
  queryOptions({ queryKey: key("request-logs", "one", id), queryFn: () => api.getRequestLog(id) });

export const mcpClientsQuery = () =>
  pages(key("mcp-clients"), (cursor) => api.listMcpClients({ limit: PAGE_SIZE, cursor }));

export const providerConnectionsQuery = () =>
  pages(key("providers", "list"), (cursor) =>
    api.listProviderConnections({ limit: PAGE_SIZE, cursor }),
  );

export const providerConnectionQuery = (id: string) =>
  queryOptions({
    queryKey: key("providers", "one", id),
    queryFn: () => api.getProviderConnection(id),
    refetchInterval: LIVE,
  });

export const providerDiscoveryQuery = (id: string) =>
  queryOptions({
    queryKey: key("providers", "discovery", id),
    queryFn: () => api.getProviderDiscovery(id),
  });

const FIRST_EVENT = 2_000;

export const providerEventStreamQuery = (id: string) =>
  queryOptions({
    queryKey: key("providers", "event-stream", id),
    queryFn: () => api.getProviderEventStream(id),
    refetchInterval: (q) => (q.state.data?.first_event_at ? LIVE : FIRST_EVENT),
  });

export const reportCatalogQuery = () =>
  queryOptions({
    queryKey: key("reports", "catalog"),
    queryFn: () => api.getReportCatalog(),
    staleTime: Number.POSITIVE_INFINITY,
  });

export const reportsQuery = () =>
  queryOptions({
    queryKey: key("reports", "saved"),
    queryFn: () => api.listReports(),
  });

export const reportQuery = (id: string) =>
  queryOptions({
    queryKey: key("reports", "saved", id),
    queryFn: () => api.getReport(id),
  });

/** The result of a definition; the previous result stays on screen while a change runs. */
export const reportRunQuery = (definition: ReportQuery) =>
  queryOptions({
    queryKey: key("reports", "run", definition),
    queryFn: () => api.queryReport(definition),
    placeholderData: keepPreviousData,
  });
