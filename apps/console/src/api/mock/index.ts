import { ApiError } from "../errors.ts";
import { currentScenario } from "../scenario.ts";
import type { Api } from "../types.ts";
import { createApiKey, listApiKeys, revokeApiKey, updateApiKey } from "./api-keys.ts";
import {
  authState,
  getSignUpSettings,
  logIn,
  logOut,
  me,
  signUp,
  updateSignUpSettings,
  verifySignUp,
} from "./auth.ts";
import { getDmarcSeries, listDmarcReports, listDmarcSources } from "./dmarc.ts";
import { addDomain, checkDomain, getDomain, listDomains, updateDomain } from "./domains.ts";
import { logAt } from "./engine.ts";
import { findings } from "./findings.ts";
import { instance } from "./instance.ts";
import {
  addIp,
  adoptIp,
  createIpPool,
  deleteIpPool,
  discoveredIps,
  ipDetail,
  ipPools,
  listNodes,
  moveIp,
  pauseIp,
  replaceIp,
  resumeIp,
} from "./ip-pools.ts";
import { disconnectMcpClient, listMcpClients } from "./mcp-clients.ts";
import { messageDetail } from "./message-detail.ts";
import { listMessages } from "./messages.ts";
import { answerOAuthConsent, getOAuthConsent } from "./oauth.ts";
import {
  checkProviderConnection,
  createProviderConnection,
  disconnectProviderConnection,
  getProviderConnection,
  getProviderDiscovery,
  getProviderEventStream,
  listProviderConnections,
  putProviderEventStream,
  verifyProviderAccess,
} from "./providers.ts";
import { pauseQueue, resumeQueue, retryQueue } from "./queue-control.ts";
import {
  CATALOG,
  createReport,
  deleteReport,
  getReport,
  listReports,
  queryReport,
  updateReport,
} from "./reports.ts";
import { getRequestLog, listRequestLogs } from "./request-logs.ts";
import { instanceSettings, sendingLimits, updateMtaStsSettings } from "./settings.ts";
import { deliveryStats, metricsReport, queueSnapshot, replyStats, sourceStats } from "./stats.ts";
import {
  addSuppression,
  getSuppression,
  listSuppressions,
  removeSuppression,
} from "./suppressions.ts";
import { sendTest, testMessage } from "./test-sends.ts";
import { listTlsReports } from "./tlsrpt.ts";
import {
  createWebhook,
  deleteWebhook,
  disableWebhook,
  enableWebhook,
  getWebhook,
  getWebhookDelivery,
  listWebhookDeliveries,
  listWebhooks,
  redeliverWebhook,
} from "./webhooks.ts";

/** The one clock of the mock; tests fix it with vi.setSystemTime. */
function mockNow(): Date {
  return new Date();
}

const seconds = () => mockNow().getTime() / 1000;

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

async function answer<T>(build: () => T): Promise<T> {
  const scenario = currentScenario();
  await wait(scenario === "slow" ? 2000 : 120);
  if (scenario === "error") {
    throw new ApiError(503, "The database did not answer within 5s.");
  }
  return build();
}

const fresh = () => {
  const scenario = currentScenario();
  return scenario === "empty" || scenario === "first-run";
};

const seeded = () => currentScenario() !== "first-run";

const log = () => logAt(mockNow(), fresh());

const WEEK = 7 * 24 * 3600 * 1000;

/** The server's rule for a fixed range: at most 7 days long and within the last 7 days. */
function checkRange(query: { start?: string; end?: string }) {
  if (!query.start || !query.end) return;
  const start = Date.parse(query.start);
  const end = Date.parse(query.end);
  if (!(start < end)) throw new ApiError(400, "start must be before end");
  if (end - start > WEEK || mockNow().getTime() - start > WEEK) {
    throw new ApiError(400, "a range must be at most 7 days long and within the last 7 days");
  }
}

/**
 * Answers every operation from one generated log of the last 14 days, shaped by
 * ?scenario=, so the Overview, the metric pages and Messages count the same messages.
 */
export const mockApi: Api = {
  getInstance: () =>
    answer(() => {
      const queue = queueSnapshot(log());
      return instance({
        queued: queue.total,
        oldest: queue.oldest_seconds,
      });
    }),
  getDeliveryStats: (window) => answer(() => deliveryStats(log(), window)),
  listSourceStats: (window, limit) =>
    answer(() => {
      const l = log();
      const stats = sourceStats(l, window, 100);
      const data = [...stats.data].sort((a, b) => b.sent - a.sent).slice(0, limit ?? 10);
      return { ...stats, data };
    }),
  listReplyStats: (query) =>
    answer(() => {
      checkRange(query);
      return replyStats(log(), query);
    }),
  getStatsMetrics: (query) =>
    answer(() => {
      checkRange(query);
      return metricsReport(log(), query);
    }),
  getStatsQueue: (query) => answer(() => queueSnapshot(log(), query)),
  listMessages: (query) =>
    answer(() => {
      checkRange(query);
      return listMessages(log(), query);
    }),
  getMessage: (id, query) =>
    answer(() => {
      checkRange(query);
      return testMessage(id) ?? messageDetail(log(), id, query);
    }),
  retryQueue: (mailbox) =>
    answer(() => {
      const l = log();
      return retryQueue(mailbox, l.now, queueSnapshot(l, { mailbox: [mailbox] }).total);
    }),
  pauseQueue: (mailbox) => answer(() => pauseQueue(mailbox, log().now)),
  resumeQueue: (mailbox) => answer(() => resumeQueue(mailbox)),
  sendTest: async (request) => {
    await wait(1400);
    return answer(() => sendTest(request, mockNow()));
  },
  getInstanceSettings: () => answer(() => instanceSettings(log(), seconds(), seeded())),
  getSendingLimits: () => answer(() => sendingLimits(log())),
  listWebhooks: () => answer(() => listWebhooks(log())),
  createWebhook: (request) => answer(() => createWebhook(log(), request)),
  deleteWebhook: (id) => answer(() => deleteWebhook(id)),
  getWebhook: (id) => answer(() => getWebhook(log(), id)),
  listWebhookDeliveries: (id, query) => answer(() => listWebhookDeliveries(log(), id, query)),
  disableWebhook: (id) => answer(() => disableWebhook(log(), id, seconds())),
  enableWebhook: (id) => answer(() => enableWebhook(log(), id, seconds())),
  redeliverWebhook: (id, deliveryId) =>
    answer(() => redeliverWebhook(log(), id, deliveryId, seconds())),
  getWebhookDelivery: (id, deliveryId) => answer(() => getWebhookDelivery(log(), id, deliveryId)),
  getIp: (address) => answer(() => ipDetail(log(), address, seconds())),
  listIpPools: () => answer(() => ipPools(log(), seconds(), seeded())),
  addSuppression: (request) => answer(() => addSuppression(log(), request, seconds())),
  removeSuppression: (recipient, topic) => answer(() => removeSuppression(log(), recipient, topic)),
  getSuppression: (recipient) => answer(() => getSuppression(log(), recipient)),
  listSuppressions: (query) => answer(() => listSuppressions(log(), query)),
  addDomain: (name) => answer(() => addDomain(name, mockNow())),
  addIp: (pool) => answer(() => addIp(log(), pool, seconds())),
  replaceIp: (address) => answer(() => replaceIp(log(), address, seconds())),
  listDiscoveredIps: () => answer(() => discoveredIps()),
  createIpPool: (name) => answer(() => createIpPool(name)),
  deleteIpPool: (pool) => answer(() => deleteIpPool(pool)),
  listNodes: () => answer(() => listNodes(seconds())),
  moveIp: (address, pool) => answer(() => moveIp(log(), address, pool, seconds())),
  pauseIp: (address, reason) => answer(() => pauseIp(log(), address, reason, seconds())),
  resumeIp: (address) => answer(() => resumeIp(log(), address, seconds())),
  adoptIp: (pool, allocationId) => answer(() => adoptIp(log(), pool, allocationId, seconds())),
  getAuthState: () => answer(() => authState()),
  signUp: (request) => answer(() => signUp(request)),
  logIn: (request) => answer(() => logIn(request)),
  verifySignUp: (request) => answer(() => verifySignUp(request)),
  getSignUpSettings: () => answer(() => getSignUpSettings()),
  updateSignUpSettings: (request) => answer(() => updateSignUpSettings(request)),
  updateMtaStsSettings: (mode) => answer(() => updateMtaStsSettings(mode)),
  logOut: () => answer(() => logOut()),
  getMe: () => answer(() => me()),
  listApiKeys: () => answer(() => listApiKeys(seeded())),
  createApiKey: (name, messagesPerHour) =>
    answer(() => createApiKey(name, seconds(), messagesPerHour)),
  updateApiKey: (id, update) => answer(() => updateApiKey(id, update)),
  revokeApiKey: (id) => answer(() => revokeApiKey(id, seconds())),
  listMcpClients: (query) => answer(() => listMcpClients(query, !fresh())),
  listRequestLogs: (query) =>
    answer(() => {
      checkRange(query);
      return listRequestLogs(log(), query);
    }),
  getRequestLog: (id) => answer(() => getRequestLog(log(), id)),
  disconnectMcpClient: (id) => answer(() => disconnectMcpClient(id)),
  getOAuthConsent: (query) => answer(() => getOAuthConsent(query)),
  answerOAuthConsent: (request) => answer(() => answerOAuthConsent(request)),
  listDomains: () => answer(() => listDomains(mockNow(), seeded())),
  listDmarcSources: (query) => answer(() => listDmarcSources(query, seconds(), fresh())),
  getDmarcSeries: (query) => answer(() => getDmarcSeries(query, seconds(), fresh())),
  listDmarcReports: (query) => answer(() => listDmarcReports(query, seconds(), fresh())),
  listTlsReports: (query) => answer(() => listTlsReports(query, seconds(), fresh())),
  getReportCatalog: () => answer(() => CATALOG),
  queryReport: (query) => answer(() => queryReport(query, seconds(), fresh(), log())),
  listReports: () => answer(() => listReports()),
  getReport: (id) => answer(() => getReport(id)),
  createReport: (input) => answer(() => createReport(input, seconds())),
  updateReport: (id, update) => answer(() => updateReport(id, update, seconds())),
  deleteReport: (id) => answer(() => deleteReport(id)),
  getDomain: (id) => answer(() => getDomain(id, mockNow())),
  checkDomain: (id) => answer(() => checkDomain(id, mockNow())),
  updateDomain: (id, request) => answer(() => updateDomain(id, request, mockNow())),
  listProviderConnections: (query) =>
    answer(() => listProviderConnections(query, seconds(), seeded())),
  createProviderConnection: (request) => answer(() => createProviderConnection(request, seconds())),
  getProviderConnection: (id) => answer(() => getProviderConnection(id, seconds(), seeded())),
  verifyProviderAccess: async (id, request) => {
    await wait(600);
    return answer(() => verifyProviderAccess(id, request, seconds(), seeded()));
  },
  getProviderDiscovery: (id) => answer(() => getProviderDiscovery(id, seconds(), seeded())),
  getProviderEventStream: (id) => answer(() => getProviderEventStream(id, seconds(), seeded())),
  putProviderEventStream: (id, request) =>
    answer(() => putProviderEventStream(id, request, seconds(), seeded())),
  checkProviderConnection: (id) => answer(() => checkProviderConnection(id, seconds(), seeded())),
  disconnectProviderConnection: (id, request) =>
    answer(() => disconnectProviderConnection(id, request.account_id, seconds(), seeded())),
  listFindings: () =>
    answer(() => ({
      data: fresh() || currentScenario() === "all-clear" ? [] : findings(mockNow(), log()),
    })),
};
