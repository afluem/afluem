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
  const type = "type" in problem && typeof problem.type === "string" ? problem.type : undefined;
  const code = "code" in problem && typeof problem.code === "string" ? problem.code : undefined;
  const seconds = response.headers.get("Retry-After")?.trim() ?? "";
  const retryAfter = /^\d+$/.test(seconds) ? Number(seconds) : undefined;
  throw new ApiError(response.status, detail, { code, type, retryAfter });
}

/** The API of the instance that serves the console. */
export function createHttpApi(baseUrl = window.location.origin): Api {
  const client = createAfluemClient(baseUrl);
  return {
    getInstance: async () => unwrap(await client.GET("/v1/instance")),
    getDeliveryStats: async (window) =>
      unwrap(await client.GET("/v1/stats/delivery", { params: { query: { window } } })),
    listDmarcSources: async (query) =>
      unwrap(await client.GET("/v1/dmarc/sources", { params: { query } })),
    getDmarcSeries: async (query) =>
      unwrap(await client.GET("/v1/dmarc/series", { params: { query } })),
    listDmarcReports: async (query) =>
      unwrap(await client.GET("/v1/dmarc/reports", { params: { query } })),
    listTlsReports: async (query) =>
      unwrap(await client.GET("/v1/tlsrpt/reports", { params: { query } })),
    listSourceStats: async (window, limit) =>
      unwrap(await client.GET("/v1/stats/sources", { params: { query: { window, limit } } })),
    listReplyStats: async (query) =>
      unwrap(await client.GET("/v1/stats/replies", { params: { query } })),
    getStatsMetrics: async (query) =>
      unwrap(await client.GET("/v1/stats/metrics", { params: { query } })),
    getReportCatalog: async () => unwrap(await client.GET("/v1/reports/catalog")),
    queryReport: async (body) => unwrap(await client.POST("/v1/reports/query", { body })),
    listReports: async () => unwrap(await client.GET("/v1/reports")),
    getReport: async (id) =>
      unwrap(await client.GET("/v1/reports/{id}", { params: { path: { id } } })),
    createReport: async (body) => unwrap(await client.POST("/v1/reports", { body })),
    updateReport: async (id, body) =>
      unwrap(await client.PATCH("/v1/reports/{id}", { params: { path: { id } }, body })),
    deleteReport: async (id) => {
      const { error, response } = await client.DELETE("/v1/reports/{id}", {
        params: { path: { id } },
      });
      if (error || !response.ok) unwrap({ error, response });
    },
    getStatsQueue: async (query) =>
      unwrap(await client.GET("/v1/stats/queue", { params: { query } })),
    getMessage: async (id, query) =>
      unwrap(await client.GET("/v1/messages/{id}", { params: { path: { id }, query } })),
    retryQueue: async (mailbox) =>
      unwrap(await client.POST("/v1/queues/{mailbox}/retry", { params: { path: { mailbox } } })),
    pauseQueue: async (mailbox) =>
      unwrap(await client.POST("/v1/queues/{mailbox}/pause", { params: { path: { mailbox } } })),
    resumeQueue: async (mailbox) =>
      unwrap(await client.POST("/v1/queues/{mailbox}/resume", { params: { path: { mailbox } } })),
    sendTest: async (body) => unwrap(await client.POST("/v1/test-sends", { body })),
    getInstanceSettings: async () => unwrap(await client.GET("/v1/settings/instance")),
    getSendingLimits: async () => unwrap(await client.GET("/v1/settings/sending-limits")),
    listWebhooks: async () => unwrap(await client.GET("/v1/webhooks")),
    createWebhook: async (body) => unwrap(await client.POST("/v1/webhooks", { body })),
    deleteWebhook: async (id) => {
      const { error, response } = await client.DELETE("/v1/webhooks/{id}", {
        params: { path: { id } },
      });
      if (error || !response.ok) unwrap({ error, response });
    },
    getWebhook: async (id) =>
      unwrap(await client.GET("/v1/webhooks/{id}", { params: { path: { id } } })),
    listWebhookDeliveries: async (id, query) =>
      unwrap(await client.GET("/v1/webhooks/{id}/deliveries", { params: { path: { id }, query } })),
    disableWebhook: async (id) =>
      unwrap(await client.POST("/v1/webhooks/{id}/disable", { params: { path: { id } } })),
    enableWebhook: async (id) =>
      unwrap(await client.POST("/v1/webhooks/{id}/enable", { params: { path: { id } } })),
    redeliverWebhook: async (id, deliveryId) =>
      unwrap(
        await client.POST("/v1/webhooks/{id}/deliveries/{delivery_id}/redeliver", {
          params: { path: { id, delivery_id: deliveryId } },
        }),
      ),
    getWebhookDelivery: async (id, deliveryId) =>
      unwrap(
        await client.GET("/v1/webhooks/{id}/deliveries/{delivery_id}", {
          params: { path: { id, delivery_id: deliveryId } },
        }),
      ),
    getIp: async (address) =>
      unwrap(await client.GET("/v1/ips/{address}", { params: { path: { address } } })),
    listIpPools: async () => unwrap(await client.GET("/v1/ip-pools")),
    listNodes: async () => unwrap(await client.GET("/v1/nodes")),
    addSuppression: async (body) => unwrap(await client.POST("/v1/suppressions", { body })),
    removeSuppression: async (recipient, topic) => {
      const { error, response } = await client.DELETE("/v1/suppressions/{recipient}", {
        params: { path: { recipient }, query: { topic } },
      });
      if (error || !response.ok) unwrap({ error, response });
    },
    getSuppression: async (recipient) =>
      unwrap(await client.GET("/v1/suppressions/{recipient}", { params: { path: { recipient } } })),
    listSuppressions: async (query) =>
      unwrap(await client.GET("/v1/suppressions", { params: { query } })),
    getAuthState: async () => unwrap(await client.GET("/v1/auth/state")),
    signUp: async (body) => unwrap(await client.POST("/v1/auth/signup", { body })),
    verifySignUp: async (body) => unwrap(await client.POST("/v1/auth/signup/verify", { body })),
    getSignUpSettings: async () => unwrap(await client.GET("/v1/settings/sign-up")),
    updateSignUpSettings: async (body) =>
      unwrap(await client.PUT("/v1/settings/sign-up", { body })),
    updateMtaStsSettings: async (mode) =>
      unwrap(await client.PUT("/v1/settings/mta-sts", { body: { mode } })),
    logIn: async (body) => unwrap(await client.POST("/v1/auth/login", { body })),
    logOut: async () => {
      const { error, response } = await client.POST("/v1/auth/logout");
      if (error || !response.ok) unwrap({ error, response });
    },
    getMe: async () => unwrap(await client.GET("/v1/me")),
    listApiKeys: async () => unwrap(await client.GET("/v1/api-keys")),
    createApiKey: async (name, messagesPerHour) =>
      unwrap(
        await client.POST("/v1/api-keys", {
          body: {
            name,
            ...(messagesPerHour ? { messages_per_hour: messagesPerHour } : {}),
          },
        }),
      ),
    updateApiKey: async (id, update) =>
      unwrap(await client.PATCH("/v1/api-keys/{id}", { params: { path: { id } }, body: update })),
    revokeApiKey: async (id) => {
      const { error, response } = await client.DELETE("/v1/api-keys/{id}", {
        params: { path: { id } },
      });
      if (error || !response.ok) unwrap({ error, response });
    },
    getOAuthConsent: async (query) =>
      unwrap(await client.GET("/v1/oauth/consent", { params: { query } })),
    answerOAuthConsent: async (body) => unwrap(await client.POST("/v1/oauth/consent", { body })),
    listRequestLogs: async (query) =>
      unwrap(await client.GET("/v1/request-logs", { params: { query } })),
    getRequestLog: async (id) =>
      unwrap(await client.GET("/v1/request-logs/{id}", { params: { path: { id } } })),
    listMcpClients: async (query) =>
      unwrap(await client.GET("/v1/mcp/clients", { params: { query } })),
    disconnectMcpClient: async (id) => {
      const { error, response } = await client.DELETE("/v1/mcp/clients/{id}", {
        params: { path: { id } },
      });
      if (error || !response.ok) unwrap({ error, response });
    },
    addDomain: async (name) => unwrap(await client.POST("/v1/domains", { body: { name } })),
    addIp: async (pool) =>
      unwrap(
        await client.POST("/v1/ip-pools/{ip_pool}/ips", { params: { path: { ip_pool: pool } } }),
      ),
    listDiscoveredIps: async () => unwrap(await client.GET("/v1/ips/discovered")),
    createIpPool: async (name) => unwrap(await client.POST("/v1/ip-pools", { body: { name } })),
    deleteIpPool: async (pool) => {
      const { error, response } = await client.DELETE("/v1/ip-pools/{ip_pool}", {
        params: { path: { ip_pool: pool } },
      });
      if (error || !response.ok) unwrap({ error, response });
    },
    moveIp: async (address, pool) =>
      unwrap(
        await client.POST("/v1/ips/{address}/move", {
          params: { path: { address } },
          body: { ip_pool: pool },
        }),
      ),
    pauseIp: async (address, reason) =>
      unwrap(
        await client.POST("/v1/ips/{address}/pause", {
          params: { path: { address } },
          body: reason ? { reason } : {},
        }),
      ),
    resumeIp: async (address) =>
      unwrap(await client.POST("/v1/ips/{address}/resume", { params: { path: { address } } })),
    adoptIp: async (pool, allocationId) =>
      unwrap(
        await client.POST("/v1/ip-pools/{ip_pool}/adopt", {
          params: { path: { ip_pool: pool } },
          body: { allocation_id: allocationId },
        }),
      ),
    replaceIp: async (address) =>
      unwrap(await client.POST("/v1/ips/{address}/replace", { params: { path: { address } } })),
    listDomains: async () => unwrap(await client.GET("/v1/domains")),
    getDomain: async (id) =>
      unwrap(await client.GET("/v1/domains/{id}", { params: { path: { id } } })),
    checkDomain: async (id) =>
      unwrap(await client.POST("/v1/domains/{id}/check", { params: { path: { id } } })),
    updateDomain: async (id, body) =>
      unwrap(await client.PATCH("/v1/domains/{id}", { params: { path: { id } }, body })),
    listFindings: async () => unwrap(await client.GET("/v1/findings")),
    listMessages: async (query) => unwrap(await client.GET("/v1/messages", { params: { query } })),
    listProviderConnections: async (query) =>
      unwrap(await client.GET("/v1/providers", { params: { query } })),
    createProviderConnection: async (body) => unwrap(await client.POST("/v1/providers", { body })),
    getProviderConnection: async (id) =>
      unwrap(await client.GET("/v1/providers/{id}", { params: { path: { id } } })),
    verifyProviderAccess: async (id, body) =>
      unwrap(await client.POST("/v1/providers/{id}/verify", { params: { path: { id } }, body })),
    getProviderDiscovery: async (id) =>
      unwrap(await client.GET("/v1/providers/{id}/discovery", { params: { path: { id } } })),
    getProviderEventStream: async (id) =>
      unwrap(await client.GET("/v1/providers/{id}/event-stream", { params: { path: { id } } })),
    putProviderEventStream: async (id, body) =>
      unwrap(
        await client.PUT("/v1/providers/{id}/event-stream", { params: { path: { id } }, body }),
      ),
    checkProviderConnection: async (id) =>
      unwrap(await client.POST("/v1/providers/{id}/check", { params: { path: { id } } })),
    disconnectProviderConnection: async (id, body) => {
      const { error, response } = await client.POST("/v1/providers/{id}/disconnect", {
        params: { path: { id } },
        body,
      });
      if (error || !response.ok) unwrap({ error, response });
    },
  };
}
