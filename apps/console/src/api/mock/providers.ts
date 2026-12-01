import { ApiError } from "../errors.ts";
import type {
  ListProviderConnectionsQuery,
  ProviderAccessCheck,
  ProviderAccessRequest,
  ProviderCapability,
  ProviderCheckGroup,
  ProviderCheckRun,
  ProviderConfigurationSet,
  ProviderConnection,
  ProviderConnectionDetail,
  ProviderConnectionRequest,
  ProviderCredentials,
  ProviderDiscovery,
  ProviderEvent,
  ProviderEventPublishing,
  ProviderEventRoute,
  ProviderEventStream,
  ProviderEventStreamRequest,
  ProviderEventType,
  ProviderIdentity,
  ProviderRegion,
  ProviderRegionList,
} from "../types.ts";
import { checkLimit, iso, pageOf } from "./wire.ts";

export const PRINCIPAL_ARN = "arn:aws:iam::111122223333:role/afluem";
export const SEEDED_ACCOUNT = "123456789012";

const MINUTE = 60;
const DAY = 86_400;
const SCHEDULE = 15 * MINUTE;

const ACCOUNT = /^[0-9]{12}$/;
const ROLE_ARN = /^arn:aws:iam::([0-9]{12}):role\/[\w+=,.@/-]{1,512}$/;
const REGION = /^[a-z]{2}(-[a-z]+)+-[0-9]$/;
const QUEUE_URL = /^https:\/\/sqs\.[a-z0-9-]+\.amazonaws\.com\/[0-9]{12}\/([\w-]{1,80})$/;

export const EVENT_TYPES: ProviderEventType[] = [
  "SEND",
  "REJECT",
  "BOUNCE",
  "COMPLAINT",
  "DELIVERY",
  "OPEN",
  "CLICK",
  "RENDERING_FAILURE",
  "DELIVERY_DELAY",
  "SUBSCRIPTION",
];

const OBSERVE_ACTIONS = [
  "ses:GetAccount",
  "ses:ListEmailIdentities",
  "ses:GetEmailIdentity",
  "ses:ListConfigurationSets",
  "ses:GetConfigurationSetEventDestinations",
];

const DENIED = "ses:GetConfigurationSetEventDestinations";
const DENIED_EFFECT = "The event destinations of configuration sets will not show.";

interface RegionData {
  production: boolean;
  sent: number;
  quota: number;
  rate: number;
  bounce: number;
  complaint: number;
  lag: number;
  lastAgo?: number;
}

const REGION_DATA: Record<string, RegionData> = {
  "us-east-1": {
    production: true,
    sent: 16_432,
    quota: 100_000,
    rate: 50,
    bounce: 0.012,
    complaint: 0.0004,
    lag: 2,
    lastAgo: 8,
  },
  "eu-west-1": {
    production: false,
    sent: 38,
    quota: 200,
    rate: 1,
    bounce: 0,
    complaint: 0,
    lag: 0,
    lastAgo: 38 * MINUTE + 31,
  },
};

const SANDBOX: RegionData = {
  production: false,
  sent: 0,
  quota: 200,
  rate: 1,
  bounce: 0,
  complaint: 0,
  lag: 0,
};

const IDENTITIES: ProviderIdentity[] = [
  {
    name: "example.net",
    kind: "domain",
    region: "us-east-1",
    status: "verified",
    default_configuration_set: "prod-transactional",
  },
  {
    name: "news.example.net",
    kind: "domain",
    region: "us-east-1",
    status: "verified",
    default_configuration_set: "prod-marketing",
  },
  { name: "billing@example.net", kind: "email_address", region: "us-east-1", status: "verified" },
  {
    name: "example.net",
    kind: "domain",
    region: "eu-west-1",
    status: "verified",
    default_configuration_set: "staging",
  },
  { name: "eu.example.net", kind: "domain", region: "eu-west-1", status: "pending" },
];

const CONFIGURATION_SETS: ProviderConfigurationSet[] = [
  {
    name: "prod-transactional",
    region: "us-east-1",
    default_for: 1,
    event_destinations: ["SNS ses-events-legacy"],
  },
  { name: "prod-marketing", region: "us-east-1", default_for: 1, event_destinations: [] },
  { name: "staging", region: "eu-west-1", default_for: 1, event_destinations: ["CloudWatch"] },
];

const EVENTS: Omit<ProviderEvent, "id" | "at">[] = [
  {
    type: "DELIVERY",
    status: "delivered",
    recipient: "success@simulator.amazonses.com",
    identity: "example.net",
    configuration_set: "prod-transactional",
  },
  {
    type: "DELIVERY",
    status: "delivered",
    recipient: "l***@example.org",
    identity: "example.net",
    configuration_set: "prod-transactional",
  },
  {
    type: "BOUNCE",
    status: "returned",
    recipient: "n***@example.org",
    identity: "news.example.net",
    configuration_set: "prod-marketing",
  },
  {
    type: "DELIVERY_DELAY",
    status: "deferred",
    recipient: "r***@example.org",
    identity: "example.net",
    configuration_set: "prod-transactional",
  },
  {
    type: "SEND",
    recipient: "m***@example.org",
    identity: "news.example.net",
    configuration_set: "prod-marketing",
  },
];

interface Stream {
  route: ProviderEventRoute;
  queueUrl: string;
  queueName: string;
  sets: string[];
  setAt: number;
  reads: number;
}

interface Run {
  id: string;
  at: number;
  trigger: ProviderCheckRun["trigger"];
  denied: boolean;
  total: number;
}

interface Connection {
  id: string;
  createdAt: number;
  externalId: string;
  credentials?: ProviderCredentials;
  roleArn?: string;
  account?: string;
  regions: string[];
  verified: boolean;
  runs: Run[];
  stream?: Stream;
  seeded: boolean;
}

const created = new Map<string, Connection>();
const seededRuns: Run[] = [];
let disconnected = new Set<string>();
let nextId = 2;

export function resetProviders() {
  created.clear();
  seededRuns.length = 0;
  disconnected = new Set();
  nextId = 2;
}

const minute = (now: number) => now - (now % MINUTE);

function seededConnection(now: number): Connection {
  const at = minute(now) - DAY - 21 * MINUTE;
  const fixed = at + 8 * MINUTE;
  const latest = fixed + Math.floor((now - fixed) / SCHEDULE) * SCHEDULE;
  return {
    id: "prv_01",
    createdAt: at,
    externalId: "afl-ext-4c1d9e7a2b6f",
    credentials: "role",
    roleArn: `arn:aws:iam::${SEEDED_ACCOUNT}:role/afluem-observe`,
    account: SEEDED_ACCOUNT,
    regions: ["us-east-1", "eu-west-1"],
    verified: true,
    runs: [
      { id: "run_01", at, trigger: "connect", denied: false, total: 7 },
      { id: "run_02", at: at + 2 * MINUTE, trigger: "schedule", denied: true, total: 7 },
      { id: "run_03", at: fixed, trigger: "schedule", denied: false, total: 7 },
      ...(latest > fixed
        ? [{ id: "run_04", at: latest, trigger: "schedule" as const, denied: false, total: 8 }]
        : []),
      ...seededRuns,
    ],
    stream: {
      route: "sns",
      queueUrl: `https://sqs.us-east-1.amazonaws.com/${SEEDED_ACCOUNT}/afluem-ses-events`,
      queueName: "afluem-ses-events",
      sets: ["prod-transactional", "prod-marketing"],
      setAt: at + 14 * MINUTE,
      reads: 1,
    },
    seeded: true,
  };
}

function connections(now: number, seeded: boolean): Connection[] {
  const own = [...created.values()].filter((c) => !c.seeded);
  return [...(seeded ? [seededConnection(now)] : []), ...own].filter(
    (c) => !disconnected.has(c.id),
  );
}

function find(id: string, now: number, seeded: boolean): Connection {
  const c = connections(now, seeded).find((x) => x.id === id);
  if (!c) throw new ApiError(404, `No provider connection ${id}.`);
  return c;
}

const connected = (c: Connection) => c.verified && c.stream !== undefined;

function region(c: Connection, name: string, now: number): ProviderRegion {
  const d = REGION_DATA[name] ?? SANDBOX;
  const live = connected(c);
  const fresh = !c.seeded && (c.stream?.reads ?? 0) < 2;
  return {
    connection_id: c.id,
    provider: "amazon_ses",
    account_id: c.account ?? "",
    region: name,
    mode: "observe",
    production: d.production,
    sending_enabled: true,
    enforcement_status: "healthy",
    health: c.runs.at(-1)?.denied ? "fail" : "ok",
    sent_last_24h: d.sent,
    max_24h_send: d.quota,
    max_send_rate: d.rate,
    bounce_rate: d.bounce,
    complaint_rate: d.complaint,
    ...(live ? { queue_lag_seconds: fresh ? 0 : d.lag } : {}),
    ...(live && !fresh && d.lastAgo !== undefined ? { last_event_at: iso(now - d.lastAgo) } : {}),
  };
}

function base(c: Connection): ProviderConnection {
  return {
    id: c.id,
    provider: "amazon_ses",
    mode: "observe",
    status: connected(c) ? "connected" : "pending",
    external_id: c.externalId,
    principal_arn: PRINCIPAL_ARN,
    created_at: iso(c.createdAt),
    ...(c.account ? { account_id: c.account } : {}),
    ...(c.credentials ? { credentials: c.credentials } : {}),
    ...(c.roleArn ? { role_arn: c.roleArn } : {}),
    ...(c.seeded ? { created_by: "Ana Souza" } : {}),
  };
}

export function listProviderConnections(
  query: ListProviderConnectionsQuery,
  now: number,
  seeded: boolean,
): ProviderRegionList {
  checkLimit(query.limit);
  const rows = connections(now, seeded)
    .filter(connected)
    .flatMap((c) => c.regions.map((r) => region(c, r, now)));
  return pageOf(rows, query, (r) => r);
}

export function createProviderConnection(
  request: ProviderConnectionRequest,
  now: number,
): ProviderConnection {
  if (request.mode !== "observe") throw new ApiError(400, "a new connection is observe");
  if (request.provider !== "amazon_ses") throw new ApiError(400, "smtp has no observe mode");
  const n = nextId;
  nextId += 1;
  const id = `prv_${String(n).padStart(2, "0")}`;
  const hex = `${(n * 2_654_435_761).toString(16)}${(n * 40_503).toString(16)}`
    .padStart(24, "0")
    .slice(-24);
  const c: Connection = {
    id,
    createdAt: now,
    externalId: `afl-ext-${hex}`,
    regions: [],
    verified: false,
    runs: [],
    seeded: false,
  };
  created.set(id, c);
  return base(c);
}

function accessGroups(c: Connection, denied: boolean): ProviderCheckGroup[] {
  const role = c.roleArn?.split("/").pop() ?? "afluem-instance";
  const regions = c.regions.join(", ");
  return [
    {
      id: "role",
      title: "Role",
      checks:
        c.credentials === "role"
          ? [
              {
                id: "assume",
                status: "ok",
                title: `Assumed ${role} with the external ID`,
                value: "sts:AssumeRole",
              },
              {
                id: "refused",
                status: "ok",
                title: "Refused without the external ID",
                value: "AccessDenied",
              },
            ]
          : [
              {
                id: "instance",
                status: "ok",
                title: `Called as arn:aws:iam::${c.account ?? SEEDED_ACCOUNT}:role/${role}`,
                value: "sts:GetCallerIdentity",
              },
            ],
    },
    {
      id: "account",
      title: "Amazon SES",
      checks: OBSERVE_ACTIONS.map((action) =>
        denied && action === DENIED
          ? {
              id: action,
              status: "fail" as const,
              title: `${action} is denied in ${regions}`,
              detail: `${DENIED_EFFECT} Add ${action} to the policy of ${role}, then verify again.`,
              value: "AccessDenied",
            }
          : { id: action, status: "ok" as const, title: action, value: regions },
      ),
    },
  ];
}

export function verifyProviderAccess(
  id: string,
  request: ProviderAccessRequest,
  now: number,
  seeded: boolean,
): ProviderAccessCheck {
  const c = find(id, now, seeded);
  if (c.seeded || connected(c)) throw new ApiError(409, `${id} is already connected.`);
  if (request.regions.length < 1 || request.regions.length > 30) {
    throw new ApiError(400, "regions must name between 1 and 30 regions");
  }
  const unknown = request.regions.find((r) => !REGION.test(r));
  if (unknown !== undefined) throw new ApiError(400, `regions has an unknown region: ${unknown}`);
  let account = SEEDED_ACCOUNT;
  if (request.credentials === "role") {
    const match = ROLE_ARN.exec(request.role_arn ?? "");
    if (!match?.[1]) {
      throw new ApiError(
        400,
        "role credentials need role_arn, as arn:aws:iam::<account>:role/<name>",
      );
    }
    account = match[1];
  }
  const taken = connections(now, seeded).find(
    (x) => x.id !== id && connected(x) && x.account === account,
  );
  if (taken) throw new ApiError(409, `Account ${account} is already connected as ${taken.id}.`);
  c.credentials = request.credentials;
  c.roleArn =
    request.credentials === "role"
      ? request.role_arn
      : `arn:aws:iam::${account}:role/afluem-instance`;
  c.account = account;
  c.regions = [...new Set(request.regions)];
  const denied = !c.runs.some((r) => r.trigger === "connect");
  c.runs.push({
    id: `run_${String(c.runs.length + 1).padStart(2, "0")}`,
    at: now,
    trigger: "connect",
    denied,
    total: (c.credentials === "role" ? 2 : 1) + OBSERVE_ACTIONS.length,
  });
  c.verified = !denied;
  return {
    passed: !denied,
    checked_at: iso(now),
    account_id: account,
    ...(c.roleArn ? { role_arn: c.roleArn } : {}),
    groups: accessGroups(c, denied),
  };
}

export function getProviderDiscovery(id: string, now: number, seeded: boolean): ProviderDiscovery {
  const c = find(id, now, seeded);
  if (!c.verified) throw new ApiError(409, "Verify the access of this connection first.");
  return {
    regions: c.regions.map((r) => region(c, r, now)),
    identities: IDENTITIES.filter((i) => c.regions.includes(i.region)),
    configuration_sets: CONFIGURATION_SETS.filter((s) => c.regions.includes(s.region)),
  };
}

function publishing(c: Connection, sets: string[]): ProviderEventPublishing[] {
  return CONFIGURATION_SETS.filter(
    (s) => sets.includes(s.name) && c.regions.includes(s.region),
  ).map((s) => ({
    configuration_set: s.name,
    region: s.region,
    routes: s.event_destinations.flatMap((d): ProviderEventRoute[] =>
      d.startsWith("SNS ") ? ["sns"] : d.startsWith("EventBridge") ? ["eventbridge"] : [],
    ),
    event_destinations: s.event_destinations,
  }));
}

function stream(c: Connection, s: Stream, now: number): ProviderEventStream {
  const arrived = c.seeded || s.reads >= 2;
  const first = c.seeded ? s.setAt + 2 * MINUTE : now - 1;
  const at = c.seeded ? now - 8 : first;
  return {
    route: s.route,
    queue_url: s.queueUrl,
    queue_name: s.queueName,
    configuration_sets: s.sets,
    event_types: EVENT_TYPES,
    messages_in_queue: arrived ? 12 : 0,
    lag_seconds: arrived ? 2 : 0,
    events_24h: c.seeded ? 52_318 : arrived ? 1284 : 0,
    polled_at: iso(now),
    ...(arrived ? { first_event_at: iso(first) } : {}),
    since_first_event: c.seeded
      ? { sent: 61_904, delivered: 60_917, deferred: 402, returned: 585 }
      : arrived
        ? { sent: 1284, delivered: 1263, deferred: 9, returned: 12 }
        : { sent: 0, delivered: 0, deferred: 0, returned: 0 },
    publishing: publishing(c, s.sets),
    events: arrived
      ? EVENTS.map((e, k) => ({
          ...e,
          id: `evt_${c.id}_${k + 1}`,
          at: iso(at - Math.floor(k / 2)),
        }))
      : [],
  };
}

export function getProviderEventStream(
  id: string,
  now: number,
  seeded: boolean,
): ProviderEventStream {
  const c = find(id, now, seeded);
  if (!c.stream) throw new ApiError(404, `${id} has no event stream.`);
  if (!c.seeded) c.stream.reads += 1;
  return stream(c, c.stream, now);
}

export function putProviderEventStream(
  id: string,
  request: ProviderEventStreamRequest,
  now: number,
  seeded: boolean,
): ProviderEventStream {
  const c = find(id, now, seeded);
  if (c.seeded) throw new ApiError(409, `${id} already has an event stream.`);
  if (!c.verified) throw new ApiError(409, "Verify the access of this connection first.");
  const queue = QUEUE_URL.exec(request.queue_url.trim());
  if (!queue?.[1]) throw new ApiError(400, "queue_url must be an SQS queue URL");
  if (request.configuration_sets.length === 0) {
    throw new ApiError(400, "configuration_sets must name between 1 and 100 sets");
  }
  const known = new Set(
    CONFIGURATION_SETS.filter((s) => c.regions.includes(s.region)).map((s) => s.name),
  );
  const missing = request.configuration_sets.find((s) => !known.has(s));
  if (missing !== undefined) {
    throw new ApiError(422, `No configuration set ${missing} in ${c.regions.join(", ")}.`);
  }
  c.stream = {
    route: request.route,
    queueUrl: request.queue_url.trim(),
    queueName: queue[1],
    sets: request.configuration_sets,
    setAt: now,
    reads: 0,
  };
  return stream(c, c.stream, now);
}

function checkRun(r: Run): ProviderCheckRun {
  return {
    id: r.id,
    checked_at: iso(r.at),
    trigger: r.trigger,
    passed: r.denied ? r.total - 1 : r.total,
    total: r.total,
    failures: r.denied ? [{ action: DENIED, detail: DENIED_EFFECT }] : [],
  };
}

function detail(c: Connection, now: number): ProviderConnectionDetail {
  const failing = c.runs.at(-1)?.denied === true;
  const regions = c.regions.map((r) => region(c, r, now));
  const sending = IDENTITIES.filter(
    (i) => c.regions.includes(i.region) && i.status === "verified" && i.default_configuration_set,
  );
  const sandbox = regions.some((r) => !r.production && sending.some((i) => i.region === r.region));
  const capabilities: ProviderCapability[] = [
    { id: "events", state: c.stream ? "on" : "not_set_up" },
    { id: "account_health", state: "on" },
    { id: "identities", state: "on" },
    { id: "reputation", state: "not_set_up" },
    { id: "dns_automation", state: "not_set_up" },
    { id: "send", state: "not_set_up" },
    { id: "dedicated_ips", state: "not_set_up" },
  ];
  return {
    ...base(c),
    regions,
    ...(c.stream ? { event_stream: stream(c, c.stream, now) } : {}),
    checks: c.runs.map(checkRun),
    capabilities,
    send: {
      state: "not_set_up",
      ...(failing
        ? { blocked_by: "checks_failing" as const }
        : sandbox
          ? { blocked_by: "sandbox" as const }
          : {}),
      identities: sending.map((i) => ({ name: i.name, region: i.region })),
    },
  };
}

export function getProviderConnection(
  id: string,
  now: number,
  seeded: boolean,
): ProviderConnectionDetail {
  return detail(find(id, now, seeded), now);
}

export function checkProviderConnection(
  id: string,
  now: number,
  seeded: boolean,
): ProviderConnectionDetail {
  const c = find(id, now, seeded);
  if (!connected(c)) throw new ApiError(409, `${id} is not connected yet.`);
  const run: Run = {
    id: `run_${String(c.runs.length + 1).padStart(2, "0")}`,
    at: now,
    trigger: "verify_now",
    denied: false,
    total: (c.credentials === "role" ? 2 : 1) + OBSERVE_ACTIONS.length + 1,
  };
  if (c.seeded) seededRuns.push(run);
  else c.runs.push(run);
  return detail(find(id, now, seeded), now);
}

export function disconnectProviderConnection(
  id: string,
  accountId: string,
  now: number,
  seeded: boolean,
) {
  const c = find(id, now, seeded);
  if (!ACCOUNT.test(accountId)) {
    throw new ApiError(400, "account_id must be the 12-digit account ID of the connection");
  }
  if (accountId !== c.account) {
    throw new ApiError(422, "account_id must be the account ID of the connection");
  }
  disconnected.add(id);
  if (!c.seeded) created.delete(id);
}
