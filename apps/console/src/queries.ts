import { keepPreviousData, QueryClient, queryOptions } from "@tanstack/react-query";
import { ApiError, api, currentScenario, type StatsWindow } from "./api/index.ts";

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
    queryFn: () => api.listReplyStats(window, 5),
    placeholderData: keepPreviousData,
  });

export const findingsQuery = () =>
  queryOptions({ queryKey: key("findings"), queryFn: () => api.listFindings() });
