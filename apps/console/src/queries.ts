import {
  infiniteQueryOptions,
  keepPreviousData,
  QueryClient,
  queryOptions,
} from "@tanstack/react-query";
import {
  ApiError,
  api,
  currentScenario,
  type GetMessageQuery,
  type ListContactsQuery,
  type ListJourneyEnrollmentsQuery,
  type ListJourneysQuery,
  type ListMessagesQuery,
  type ListNewsletterRecipientsQuery,
  type ListReplyStatsQuery,
  type ListSuppressionsQuery,
  type ListWebhookDeliveriesQuery,
  type NewsletterStatus,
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

export const instanceQuery = () =>
  queryOptions({
    queryKey: key("instance"),
    queryFn: () => api.getInstance(),
    refetchInterval: 30_000,
  });

export const deliveryStatsQuery = (window: StatsWindow) =>
  queryOptions({
    queryKey: key("stats", "delivery", window),
    queryFn: () => api.getDeliveryStats(window),
    placeholderData: keepPreviousData,
  });

export const sourceStatsQuery = (window: StatsWindow) =>
  queryOptions({
    queryKey: key("stats", "sources", window),
    queryFn: () => api.listSourceStats(window, 10),
    placeholderData: keepPreviousData,
  });

export const replyStatsQuery = (window: StatsWindow) =>
  queryOptions({
    queryKey: key("stats", "replies", window),
    queryFn: () => api.listReplyStats({ window, limit: 5 }),
    placeholderData: keepPreviousData,
  });

export const findingsQuery = () =>
  queryOptions({ queryKey: key("findings"), queryFn: () => api.listFindings() });

/** The pages of one list of messages; the page in the URL decides how many are fetched. */
export const messagesQuery = (filter: Omit<ListMessagesQuery, "cursor" | "limit">, limit = 25) =>
  infiniteQueryOptions({
    queryKey: key("messages", filter, limit),
    queryFn: ({ pageParam }) => api.listMessages({ ...filter, limit, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    placeholderData: keepPreviousData,
  });

const LIVE = 30_000;
const PROVISIONING = 2_000;

export const metricsQuery = (query: StatsMetricsQuery, live: boolean) =>
  queryOptions({
    queryKey: key("stats", "metrics", query),
    queryFn: () => api.getStatsMetrics(query),
    placeholderData: keepPreviousData,
    refetchInterval: live ? LIVE : false,
  });

export const queueQuery = (query: StatsQueueQuery) =>
  queryOptions({
    queryKey: key("stats", "queue", query),
    queryFn: () => api.getStatsQueue(query),
    placeholderData: keepPreviousData,
    refetchInterval: LIVE,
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
  infiniteQueryOptions({
    queryKey: key("suppressions", query),
    queryFn: ({ pageParam }) => api.listSuppressions({ ...query, limit: 25, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    placeholderData: keepPreviousData,
  });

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
  infiniteQueryOptions({
    queryKey: key("webhooks", id, "deliveries", query),
    queryFn: ({ pageParam }) =>
      api.listWebhookDeliveries(id, { ...query, limit: 25, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    placeholderData: keepPreviousData,
  });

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
export const queueRepliesQuery = (provider: string) =>
  queryOptions({
    queryKey: key("stats", "replies", "queue", provider),
    queryFn: () =>
      api.listReplyStats({ window: "24h", class: "deferred", provider: [provider], limit: 10 }),
    refetchInterval: LIVE,
  });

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
  infiniteQueryOptions({
    queryKey: key("newsletters", "recipients", id, query),
    queryFn: ({ pageParam }) =>
      api.listNewsletterRecipients(id, { ...query, limit: 25, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    placeholderData: keepPreviousData,
  });

export const templatesQuery = () =>
  queryOptions({
    queryKey: key("newsletter-templates"),
    queryFn: () => api.listNewsletterTemplates(),
  });

export const topicsQuery = () =>
  queryOptions({ queryKey: key("topics"), queryFn: () => api.listTopics() });

export const brandQuery = () =>
  queryOptions({ queryKey: key("settings", "brand"), queryFn: () => api.getBrand() });

export const contactsQuery = (query: Omit<ListContactsQuery, "cursor" | "limit">) =>
  infiniteQueryOptions({
    queryKey: key("contacts", "list", query),
    queryFn: ({ pageParam }) => api.listContacts({ ...query, limit: 25, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    placeholderData: keepPreviousData,
  });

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
  infiniteQueryOptions({
    queryKey: key("journeys", "enrollments", id, query),
    queryFn: ({ pageParam }) =>
      api.listJourneyEnrollments(id, { ...query, limit: 25, cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => (last.has_more ? last.next_cursor : undefined),
    placeholderData: keepPreviousData,
  });
