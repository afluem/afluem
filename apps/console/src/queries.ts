import {
  infiniteQueryOptions,
  keepPreviousData,
  QueryClient,
  queryOptions,
} from "@tanstack/react-query";
import { useEffect } from "react";
import {
  ApiError,
  api,
  currentScenario,
  type GetDmarcSeriesQuery,
  type GetMessageQuery,
  type ListContactsQuery,
  type ListDmarcReportsQuery,
  type ListDmarcSourcesQuery,
  type ListJourneyEnrollmentsQuery,
  type ListJourneysQuery,
  type ListMessagesQuery,
  type ListNewsletterRecipientsQuery,
  type ListReplyStatsQuery,
  type ListSuppressionsQuery,
  type ListTlsReportsQuery,
  type ListWebhookDeliveriesQuery,
  type NewsletterStatus,
  type ReportQuery,
  type StatsMetricsQuery,
  type StatsQueueQuery,
  type StatsWindow,
} from "./api/index.ts";

/** One client for the app and its tests, so both retry the same way. */
export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: (failures, error) => !(error instanceof ApiError) && failures < 1,
        retryDelay: 500,
      },
    },
  });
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
    queryFn: () => api.listDmarcSources(query),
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
    queryFn: () => api.listDmarcReports(query),
    placeholderData: keepPreviousData,
  });

export const tlsReportsQuery = (query: ListTlsReportsQuery) =>
  queryOptions({
    queryKey: key("tls-reports", query),
    queryFn: () => api.listTlsReports(query),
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

/** The 4xx replies of one provider over the last 24 hours, the most frequent first. */
export const QUEUE_REPLIES = { window: "24h", class: "deferred", limit: 10 } as const;

export const queueRepliesQuery = (provider: string, live = true) =>
  queryOptions({
    queryKey: key("stats", "replies", "queue", provider),
    queryFn: () => api.listReplyStats({ ...QUEUE_REPLIES, provider: [provider] }),
    refetchInterval: live ? LIVE : false,
  });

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

export const newslettersQuery = (status?: NewsletterStatus) =>
  queryOptions({
    queryKey: key("newsletters", "list", status ?? null),
    queryFn: () => api.listNewsletters(status),
    placeholderData: keepPreviousData,
  });

export const newsletterQuery = (id: string) =>
  queryOptions({ queryKey: key("newsletters", "one", id), queryFn: () => api.getNewsletter(id) });

export const newsletterChecksQuery = (id: string) =>
  queryOptions({
    queryKey: key("newsletters", "checks", id),
    queryFn: () => api.getNewsletterChecks(id),
  });

export const newsletterReportQuery = (id: string) =>
  queryOptions({
    queryKey: key("newsletters", "report", id),
    queryFn: () => api.getNewsletterReport(id),
  });

export const newsletterRecipientsQuery = (
  id: string,
  query: Omit<ListNewsletterRecipientsQuery, "cursor" | "limit">,
) =>
  pages(key("newsletters", "recipients", id, query), (cursor) =>
    api.listNewsletterRecipients(id, { ...query, limit: PAGE_SIZE, cursor }),
  );

export const templatesQuery = () =>
  queryOptions({
    queryKey: key("newsletter-templates"),
    queryFn: () => api.listNewsletterTemplates(),
  });

export const topicsQuery = () =>
  queryOptions({ queryKey: key("topics"), queryFn: () => api.listTopics() });

export const authStateQuery = () =>
  queryOptions({ queryKey: key("auth", "state"), queryFn: () => api.getAuthState() });

export const signUpSettingsQuery = () =>
  queryOptions({ queryKey: key("settings", "sign-up"), queryFn: () => api.getSignUpSettings() });

export const meQuery = () =>
  queryOptions({ queryKey: key("auth", "me"), queryFn: () => api.getMe(), retry: false });

export const apiKeysQuery = () =>
  queryOptions({ queryKey: key("api-keys"), queryFn: () => api.listApiKeys() });

export const brandQuery = () =>
  queryOptions({ queryKey: key("settings", "brand"), queryFn: () => api.getBrand() });

export const contactsQuery = (query: Omit<ListContactsQuery, "cursor" | "limit">) =>
  pages(key("contacts", "list", query), (cursor) =>
    api.listContacts({ ...query, limit: PAGE_SIZE, cursor }),
  );

export const contactQuery = (id: string) =>
  queryOptions({ queryKey: key("contacts", "one", id), queryFn: () => api.getContact(id) });

export const contactImportQuery = (id: string) =>
  queryOptions({
    queryKey: key("contact-imports", id),
    queryFn: () => api.getContactImport(id),
  });

export const journeysQuery = (query: ListJourneysQuery = {}) =>
  queryOptions({
    queryKey: key("journeys", "list", query),
    queryFn: () => api.listJourneys(query),
    placeholderData: keepPreviousData,
  });

export const journeyQuery = (id: string) =>
  queryOptions({ queryKey: key("journeys", "one", id), queryFn: () => api.getJourney(id) });

export const journeyChecksQuery = (id: string) =>
  queryOptions({
    queryKey: key("journeys", "checks", id),
    queryFn: () => api.getJourneyChecks(id),
  });

export const journeyReportQuery = (id: string) =>
  queryOptions({
    queryKey: key("journeys", "report", id),
    queryFn: () => api.getJourneyReport(id),
  });

/** The pages of the contacts in a journey; the page in the URL decides how many are fetched. */
export const journeyEnrollmentsQuery = (
  id: string,
  query: Omit<ListJourneyEnrollmentsQuery, "cursor" | "limit">,
) =>
  pages(key("journeys", "enrollments", id, query), (cursor) =>
    api.listJourneyEnrollments(id, { ...query, limit: PAGE_SIZE, cursor }),
  );

export const providerConnectionsQuery = () =>
  pages(key("providers", "list"), (cursor) =>
    api.listProviderConnections({ limit: PAGE_SIZE, cursor }),
  );

export const anyProviderQuery = () =>
  queryOptions({
    queryKey: key("providers", "any"),
    queryFn: () => api.listProviderConnections({ limit: 1 }),
  });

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
