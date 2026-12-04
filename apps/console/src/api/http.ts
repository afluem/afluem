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
    retryQueue: async (provider) =>
      unwrap(await client.POST("/v1/queues/{provider}/retry", { params: { path: { provider } } })),
    pauseQueue: async (provider) =>
      unwrap(await client.POST("/v1/queues/{provider}/pause", { params: { path: { provider } } })),
    resumeQueue: async (provider) =>
      unwrap(await client.POST("/v1/queues/{provider}/resume", { params: { path: { provider } } })),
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
    createApiKey: async (name, permission, messagesPerHour) =>
      unwrap(
        await client.POST("/v1/api-keys", {
          body: {
            name,
            permission,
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
    addDomain: async (name) => unwrap(await client.POST("/v1/domains", { body: { name } })),
    addIp: async (pool) =>
      unwrap(await client.POST("/v1/ip-pools/{id}/ips", { params: { path: { id: pool } } })),
    listDiscoveredIps: async () => unwrap(await client.GET("/v1/ips/discovered")),
    createIpPool: async (name) => unwrap(await client.POST("/v1/ip-pools", { body: { name } })),
    deleteIpPool: async (id) => {
      const { error, response } = await client.DELETE("/v1/ip-pools/{id}", {
        params: { path: { id } },
      });
      if (error || !response.ok) unwrap({ error, response });
    },
    moveIp: async (address, pool) =>
      unwrap(
        await client.POST("/v1/ips/{address}/move", {
          params: { path: { address } },
          body: { pool_id: pool },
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
        await client.POST("/v1/ip-pools/{id}/adopt", {
          params: { path: { id: pool } },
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
    listFindings: async () => unwrap(await client.GET("/v1/findings")),
    listMessages: async (query) => unwrap(await client.GET("/v1/messages", { params: { query } })),
    listNewsletters: async (status) =>
      unwrap(await client.GET("/v1/newsletters", { params: { query: { status } } })),
    createNewsletter: async (body) => unwrap(await client.POST("/v1/newsletters", { body })),
    getNewsletter: async (id) =>
      unwrap(await client.GET("/v1/newsletters/{id}", { params: { path: { id } } })),
    updateNewsletter: async (id, body) =>
      unwrap(await client.PATCH("/v1/newsletters/{id}", { params: { path: { id } }, body })),
    getNewsletterChecks: async (id) =>
      unwrap(await client.GET("/v1/newsletters/{id}/checks", { params: { path: { id } } })),
    approveNewsletter: async (id, body) =>
      unwrap(await client.POST("/v1/newsletters/{id}/approve", { params: { path: { id } }, body })),
    sendNewsletterTest: async (id, body) =>
      unwrap(
        await client.POST("/v1/newsletters/{id}/test-sends", { params: { path: { id } }, body }),
      ),
    getNewsletterReport: async (id) =>
      unwrap(await client.GET("/v1/newsletters/{id}/report", { params: { path: { id } } })),
    listNewsletterRecipients: async (id, query) =>
      unwrap(
        await client.GET("/v1/newsletters/{id}/recipients", { params: { path: { id }, query } }),
      ),
    listNewsletterTemplates: async () => unwrap(await client.GET("/v1/newsletter-templates")),
    listTopics: async () => unwrap(await client.GET("/v1/topics")),
    listContacts: async (query) => unwrap(await client.GET("/v1/contacts", { params: { query } })),
    createContact: async (body) => unwrap(await client.POST("/v1/contacts", { body })),
    getContact: async (id) =>
      unwrap(await client.GET("/v1/contacts/{id}", { params: { path: { id } } })),
    updateContact: async (id, body) =>
      unwrap(await client.PATCH("/v1/contacts/{id}", { params: { path: { id } }, body })),
    createContactImport: async (body) => unwrap(await client.POST("/v1/contact-imports", { body })),
    getContactImport: async (id) =>
      unwrap(await client.GET("/v1/contact-imports/{id}", { params: { path: { id } } })),
    confirmContactImport: async (id, body) =>
      unwrap(
        await client.POST("/v1/contact-imports/{id}/confirm", { params: { path: { id } }, body }),
      ),
    listJourneys: async (query) => unwrap(await client.GET("/v1/journeys", { params: { query } })),
    createJourney: async (body) => unwrap(await client.POST("/v1/journeys", { body })),
    getJourney: async (id) =>
      unwrap(await client.GET("/v1/journeys/{id}", { params: { path: { id } } })),
    updateJourney: async (id, body) =>
      unwrap(await client.PATCH("/v1/journeys/{id}", { params: { path: { id } }, body })),
    getJourneyChecks: async (id) =>
      unwrap(await client.GET("/v1/journeys/{id}/checks", { params: { path: { id } } })),
    activateJourney: async (id, body) =>
      unwrap(await client.POST("/v1/journeys/{id}/activate", { params: { path: { id } }, body })),
    pauseJourney: async (id) =>
      unwrap(await client.POST("/v1/journeys/{id}/pause", { params: { path: { id } } })),
    resumeJourney: async (id) =>
      unwrap(await client.POST("/v1/journeys/{id}/resume", { params: { path: { id } } })),
    getJourneyReport: async (id) =>
      unwrap(await client.GET("/v1/journeys/{id}/report", { params: { path: { id } } })),
    listJourneyEnrollments: async (id, query) =>
      unwrap(
        await client.GET("/v1/journeys/{id}/enrollments", { params: { path: { id }, query } }),
      ),
    getBrand: async () => unwrap(await client.GET("/v1/settings/brand")),
    putBrand: async (body) => unwrap(await client.PUT("/v1/settings/brand", { body })),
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
