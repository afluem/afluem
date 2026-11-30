import { createAfluemClient } from "@afluem/api-client";
import { ApiError } from "./errors.ts";
import type { Api } from "./types.ts";

type Answer<T> = { data?: T; error?: unknown; response: Response };

function unwrap<T>({ data, error, response }: Answer<T>): T {
  if (data !== undefined) return data;
  const problem = typeof error === "object" && error !== null ? error : {};
  const detail =
    ("detail" in problem && typeof problem.detail === "string" && problem.detail) ||
    ("title" in problem && typeof problem.title === "string" && problem.title) ||
    response.statusText ||
    "Request failed";
  throw new ApiError(response.status, detail);
}

/** The API of the instance that serves the console. */
export function createHttpApi(baseUrl = window.location.origin): Api {
  const client = createAfluemClient(baseUrl);
  return {
    getInstance: async () => unwrap(await client.GET("/v1/instance")),
    getDeliveryStats: async (window) =>
      unwrap(await client.GET("/v1/stats/delivery", { params: { query: { window } } })),
    listSourceStats: async (window, limit) =>
      unwrap(await client.GET("/v1/stats/sources", { params: { query: { window, limit } } })),
    listReplyStats: async (query) =>
      unwrap(await client.GET("/v1/stats/replies", { params: { query } })),
    getStatsMetrics: async (query) =>
      unwrap(await client.GET("/v1/stats/metrics", { params: { query } })),
    getStatsQueue: async (query) =>
      unwrap(await client.GET("/v1/stats/queue", { params: { query } })),
    getMessage: async (id, query) =>
      unwrap(await client.GET("/v1/messages/{id}", { params: { path: { id }, query } })),
    listIpPools: async () => unwrap(await client.GET("/v1/ip-pools")),
    listSuppressions: async (query) =>
      unwrap(await client.GET("/v1/suppressions", { params: { query } })),
    listDomains: async () => unwrap(await client.GET("/v1/domains")),
    getDomain: async (id) =>
      unwrap(await client.GET("/v1/domains/{id}", { params: { path: { id } } })),
    checkDomain: async (id) =>
      unwrap(await client.POST("/v1/domains/{id}/check", { params: { path: { id } } })),
    listFindings: async () => unwrap(await client.GET("/v1/findings")),
    listMessages: async (query) => unwrap(await client.GET("/v1/messages", { params: { query } })),
  };
}
