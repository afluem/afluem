import { runtimeConfig } from "../runtime.ts";
import { createHttpApi } from "./http.ts";
import { mockApi } from "./mock/index.ts";
import { currentScenario } from "./scenario.ts";
import type { Api } from "./types.ts";

export { ApiError } from "./errors.ts";
export { createHttpApi } from "./http.ts";
export { currentScenario, SCENARIOS, type Scenario } from "./scenario.ts";
export * from "./types.ts";

export const SERVED = [
  "getInstance",
  "getAuthState",
  "signUp",
  "verifySignUp",
  "getSignUpSettings",
  "updateSignUpSettings",
  "updateMtaStsSettings",
  "logIn",
  "logOut",
  "getMe",
  "getOAuthConsent",
  "answerOAuthConsent",
  "listMcpClients",
  "disconnectMcpClient",
  "listRequestLogs",
  "getRequestLog",
  "listApiKeys",
  "createApiKey",
  "updateApiKey",
  "revokeApiKey",
  "listProviderConnections",
  "createProviderConnection",
  "getProviderConnection",
  "verifyProviderAccess",
  "getProviderDiscovery",
  "getProviderEventStream",
  "putProviderEventStream",
  "checkProviderConnection",
  "disconnectProviderConnection",
  "listSuppressions",
  "addSuppression",
  "getSuppression",
  "removeSuppression",
  "listMessages",
  "getMessage",
  "getStatsMetrics",
  "getReportCatalog",
  "queryReport",
  "listReports",
  "getReport",
  "createReport",
  "updateReport",
  "deleteReport",
  "getDeliveryStats",
  "listSourceStats",
  "listReplyStats",
  "getStatsQueue",
  "listFindings",
  "getInstanceSettings",
  "listDomains",
  "listDmarcSources",
  "getDmarcSeries",
  "listDmarcReports",
  "listTlsReports",
  "addDomain",
  "getDomain",
  "checkDomain",
  "retryQueue",
  "pauseQueue",
  "resumeQueue",
  "listIpPools",
  "createIpPool",
  "deleteIpPool",
  "addIp",
  "adoptIp",
  "listDiscoveredIps",
  "getIp",
  "moveIp",
  "pauseIp",
  "resumeIp",
  "replaceIp",
  "sendTest",
  "getSendingLimits",
  "listWebhooks",
  "getWebhook",
  "createWebhook",
  "deleteWebhook",
  "disableWebhook",
  "enableWebhook",
  "listWebhookDeliveries",
  "getWebhookDelivery",
  "redeliverWebhook",
] as const satisfies readonly (keyof Api)[];

export type ApiSource = "server" | "mock";

export function apiSource(
  search = window.location.search,
  configured = runtimeConfig().api,
  dev = import.meta.env.DEV,
): ApiSource {
  if (currentScenario(search)) return "mock";
  const asked = new URLSearchParams(search).get("api");
  if (asked === "server" || asked === "mock") return asked;
  if (dev) return "mock";
  return configured ?? "mock";
}

export function createApi(source: ApiSource, server: Api = createHttpApi()): Api {
  if (source === "mock") return mockApi;
  const api: Api = { ...mockApi };
  for (const operation of SERVED) Object.assign(api, { [operation]: server[operation] });
  return api;
}

export const api: Api = createApi(apiSource());
