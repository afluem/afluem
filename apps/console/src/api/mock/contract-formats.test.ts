import { beforeAll, expect, test } from "vitest";
import { parse } from "yaml";
import contract from "../../../../../api/openapi.yaml?raw";
import { logIn } from "./auth.ts";
import { mockApi } from "./index.ts";

type Schema = {
  $ref?: string;
  format?: string;
  type?: string | string[];
  properties?: Record<string, Schema>;
  additionalProperties?: Schema | boolean;
  items?: Schema;
  allOf?: Schema[];
};

type Operation = {
  operationId?: string;
  responses?: Record<string, { content?: Record<string, { schema?: Schema }> }>;
};

const spec = parse(contract) as {
  paths: Record<string, Record<string, Operation>>;
  components: { schemas: Record<string, Schema> };
};

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const resolve = (schema: Schema): Schema =>
  schema.$ref
    ? resolve(spec.components.schemas[schema.$ref.split("/").at(-1) ?? ""] ?? {})
    : schema;

/** Schemas whose id is the ApiKey.id, format uuid, when their type is api_key. */
const KEY_REFS = new Set(["#/components/schemas/Source", "#/components/schemas/RequestLogActor"]);

const keyRef = (value: unknown) =>
  typeof value === "object" &&
  value !== null &&
  "type" in value &&
  value.type === "api_key" &&
  "id" in value &&
  !(typeof value.id === "string" && UUID.test(value.id));

/** The paths in value whose schema says format: uuid and whose value is not a UUID. */
function badIds(value: unknown, schema: Schema, path: string): string[] {
  const s = resolve(schema);
  const bad = (s.allOf ?? []).flatMap((part) => badIds(value, part, path));
  if (value === null || value === undefined) return bad;
  if (s.format === "uuid" && typeof value === "string" && !UUID.test(value))
    bad.push(`${path} = ${value}`);
  if (schema.$ref && KEY_REFS.has(schema.$ref) && keyRef(value))
    bad.push(`${path}.id is not an ApiKey.id`);
  if (Array.isArray(value) && s.items)
    value.forEach((item, i) => {
      bad.push(...badIds(item, s.items ?? {}, `${path}[${i}]`));
    });
  if (typeof value === "object" && !Array.isArray(value))
    for (const [k, v] of Object.entries(value)) {
      const property =
        s.properties?.[k] ??
        (typeof s.additionalProperties === "object" ? s.additionalProperties : undefined);
      if (property) bad.push(...badIds(v, property, `${path}.${k}`));
    }
  return bad;
}

const operations = new Map(
  Object.values(spec.paths)
    .flatMap((ops) => Object.values(ops))
    .filter((op): op is Operation & { operationId: string } => Boolean(op.operationId))
    .map((op) => [op.operationId, op]),
);

/** The schema of the operation's first 2xx JSON answer. */
function answerSchema(operationId: string): Schema {
  const op = operations.get(operationId);
  const ok = Object.entries(op?.responses ?? {}).find(([status]) => status.startsWith("2"));
  const schema = ok?.[1].content?.["application/json"]?.schema;
  if (!schema) throw new Error(`${operationId} has no JSON answer in the contract`);
  return schema;
}

beforeAll(() => {
  logIn({ email: "ana@example.com", password: "correct horse battery" });
});

test("every id the mock answers matches the format the contract gives it", async () => {
  const api = mockApi;
  const answers: [string, unknown][] = [];
  const read = async <T>(operationId: string, call: () => Promise<T>) => {
    const value = await call();
    answers.push([operationId, value]);
    return value;
  };
  await Promise.all([
    read("getInstance", () => api.getInstance()),
    read("listNodes", () => api.listNodes()),
    read("getDeliveryStats", () => api.getDeliveryStats("24h")),
    read("listSourceStats", () => api.listSourceStats("7d", 100)),
    read("listReplyStats", () => api.listReplyStats({ window: "7d" })),
    read("listFindings", () => api.listFindings()),
    read("getAuthState", () => api.getAuthState()),
    read("getMe", () => api.getMe()),
    read("getSignUpSettings", () => api.getSignUpSettings()),
    read("getDmarcSeries", () => api.getDmarcSeries({ window: "30d" })),
    read("listDmarcSources", () => api.listDmarcSources({ window: "30d" })),
    read("listDmarcReports", () => api.listDmarcReports({ window: "30d" })),
    read("listTlsReports", () => api.listTlsReports({ window: "30d" })),
    read("listDiscoveredIps", () => api.listDiscoveredIps()),
    read("getInstanceSettings", () => api.getInstanceSettings()),
    read("getSendingLimits", () => api.getSendingLimits()),
    read("getStatsMetrics", () => api.getStatsMetrics({ window: "7d", metrics: ["sent"] })),
    read("getReportCatalog", () => api.getReportCatalog()),
    read("getStatsQueue", () => api.getStatsQueue({})),
  ]);
  const [keys, mcp, logs, domains, pools, hooks, suppressions, messages, reports, providers] =
    await Promise.all([
      read("listApiKeys", () => api.listApiKeys()),
      read("listMcpClients", () => api.listMcpClients({})),
      read("listRequestLogs", () => api.listRequestLogs({ window: "7d" })),
      read("listDomains", () => api.listDomains()),
      read("listIpPools", () => api.listIpPools()),
      read("listWebhooks", () => api.listWebhooks()),
      read("listSuppressions", () => api.listSuppressions({})),
      read("listMessages", () => api.listMessages({ window: "7d" })),
      read("listReports", () => api.listReports()),
      read("listProviderConnections", () => api.listProviderConnections({})),
    ]);
  const hook = hooks.data[0]?.id ?? "";
  const deliveries = await read("listWebhookDeliveries", () => api.listWebhookDeliveries(hook, {}));
  const connection = providers.data.find((r) => r.connection_id)?.connection_id ?? "";
  await Promise.all([
    read("getRequestLog", () => api.getRequestLog(logs.data[0]?.id ?? "")),
    read("getDomain", () => api.getDomain(domains.data[0]?.id ?? "")),
    read("getIp", () => api.getIp(pools.data[0]?.ips[0]?.address ?? "")),
    read("getWebhook", () => api.getWebhook(hook)),
    read("getWebhookDelivery", () => api.getWebhookDelivery(hook, deliveries.data[0]?.id ?? "")),
    read("getSuppression", () => api.getSuppression(suppressions.data[0]?.recipient ?? "")),
    read("getMessage", () => api.getMessage(messages.data[0]?.id ?? "", {})),
    read("getReport", () => api.getReport(reports.data[0]?.id ?? "")),
    read("getProviderConnection", () => api.getProviderConnection(connection)),
  ]);
  expect(keys.data.length + mcp.data.length).toBeGreaterThan(0);
  expect(answers.flatMap(([op, value]) => badIds(value, answerSchema(op), op))).toEqual([]);
});
