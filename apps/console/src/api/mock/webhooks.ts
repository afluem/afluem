import { ApiError } from "../errors.ts";
import type {
  ListWebhookDeliveriesQuery,
  Webhook,
  WebhookAttempt,
  WebhookDelivery,
  WebhookDeliveryDetail,
  WebhookDeliveryList,
  WebhookEventType,
  WebhookList,
} from "../types.ts";
import { QUEUE_LIFETIME, R, REPLIES, SOURCES } from "./catalog.ts";
import { DELIVERED, type Log, NONE, RETURNED } from "./engine.ts";
import { findMessage, words } from "./messages.ts";
import { noise } from "./random.ts";
import { iso } from "./stats.ts";

const DAY = 86_400;
const TRIES = [0, 120, 1800, 21_600, DAY];

interface MockWebhook {
  id: string;
  url: string;
  events: string[];
  types: WebhookEventType[];
  secret: string;
  createdDaysAgo: number;
  disabledHoursAgo?: number;
}

const HOOKS: MockWebhook[] = [
  {
    id: "wh_01",
    url: "https://hooks.example.com/afluem",
    events: ["message.*"],
    types: ["message.delivered", "message.deferred", "message.returned"],
    secret: "whsec_...3kQe",
    createdDaysAgo: 41,
  },
  {
    id: "wh_02",
    url: "https://crm.example.net/hooks/afluem",
    events: ["message.returned", "message.complained"],
    types: ["message.returned"],
    secret: "whsec_...v8Ta",
    createdDaysAgo: 9,
    disabledHoursAgo: 3,
  },
];

const KIND: Record<string, WebhookEventType> = {
  D: "message.delivered",
  F: "message.deferred",
  R: "message.returned",
};
const LETTER: Partial<Record<WebhookEventType, string>> = {
  "message.delivered": "D",
  "message.deferred": "F",
  "message.returned": "R",
};

const isoMs = (seconds: number) => new Date(Math.round(seconds * 1000)).toISOString();

interface Event {
  i: number;
  type: WebhookEventType;
  at: number;
}

let cache: { key: string; events: Event[] } | undefined;

/** When a message finished, the same moment its own page shows. */
function finishedAt(log: Log, i: number) {
  const created = log.created[i] ?? 0;
  if (log.status[i] === DELIVERED) return created + Math.max(1, log.latency[i] ?? 1);
  if (log.last[i] === R.expired) return created + QUEUE_LIFETIME;
  return created + 0.3 + Math.max(0, (log.attempts[i] ?? 1) - 1) * 900 + 1;
}

/** The message events of the last 24 hours, newest first. */
function events(log: Log): Event[] {
  const key = `${log.now}|${log.size}`;
  if (cache?.key === key) return cache.events;
  const out: Event[] = [];
  const from = log.now - DAY;
  for (let i = 0; i < log.size; i += 1) {
    const created = log.created[i] ?? 0;
    if (created < from - QUEUE_LIFETIME) continue;
    const status = log.status[i];
    if (log.firstDeferral[i] !== NONE) {
      const at = created + 1;
      if (at >= from && at <= log.now) out.push({ i, type: "message.deferred", at });
    }
    if (status === DELIVERED || status === RETURNED) {
      const at = finishedAt(log, i);
      if (at >= from && at <= log.now) {
        out.push({ i, type: status === DELIVERED ? "message.delivered" : "message.returned", at });
      }
    }
  }
  out.sort((a, b) => b.at - a.at || b.i - a.i);
  cache = { key, events: out };
  return out;
}

interface Plan {
  attempts: WebhookAttempt[];
  status: WebhookDelivery["status"];
  next?: number;
}

/** What each try got: most succeed at once, a few time out once, a few keep getting 503. */
function plan(log: Log, hook: MockWebhook, e: Event): Plan {
  const r = (salt: number) => noise(e.at * 7 + (log.cellIndex[e.i] ?? 0) * 131 + salt * 65_537);
  const disabledAt =
    hook.disabledHoursAgo === undefined ? undefined : log.now - hook.disabledHoursAgo * 3600;
  const roll = r(1);
  const attempts: WebhookAttempt[] = [];
  for (let k = 0; k < TRIES.length; k += 1) {
    const start = e.at + (TRIES[k] ?? 0);
    if (start > log.now || (disabledAt !== undefined && start > disabledAt)) {
      const stopped = disabledAt !== undefined && start > disabledAt;
      return stopped || attempts.length === 0
        ? { attempts, status: stopped ? "failed" : "retrying" }
        : { attempts, status: "retrying", next: start };
    }
    const n = k + 1;
    if (hook.disabledHoursAgo !== undefined) {
      attempts.push({
        number: n,
        started_at: isoMs(start),
        response_code: 404,
        duration_ms: Math.round(90 + r(n) * 60),
      });
      continue;
    }
    if (roll < 0.0015) {
      attempts.push({
        number: n,
        started_at: isoMs(start),
        response_code: 503,
        duration_ms: Math.round(900 + r(n) * 600),
        ...(k === 0 ? { retry_after_seconds: TRIES[1] } : {}),
      });
      continue;
    }
    if (roll < 0.005 && k === 0) {
      attempts.push({ number: n, started_at: isoMs(start), duration_ms: 30_000, error: "timeout" });
      continue;
    }
    attempts.push({
      number: n,
      started_at: isoMs(start),
      response_code: 200,
      duration_ms: Math.round(40 + r(n) * 140),
    });
    return { attempts, status: "delivered" };
  }
  return { attempts, status: "failed" };
}

function find(id: string): MockWebhook {
  const hook = HOOKS.find((h) => h.id === id);
  if (!hook) throw new ApiError(404, `No webhook ${id}.`);
  return hook;
}

const deliveryId = (log: Log, hook: MockWebhook, e: Event) =>
  `whd_${hook.id.slice(3)}${words(log, e.i).id.slice(4)}${LETTER[e.type] ?? "D"}`;

function toDelivery(log: Log, hook: MockWebhook, e: Event, p: Plan): WebhookDelivery {
  const last = p.attempts[p.attempts.length - 1];
  const id = deliveryId(log, hook, e);
  return {
    id,
    event_id: `evt_${id.slice(4)}`,
    event_type: e.type,
    message_id: words(log, e.i).id,
    status: p.status,
    attempts: p.attempts.length,
    ...(last?.response_code !== undefined ? { response_code: last.response_code } : {}),
    ...(last ? { duration_ms: last.duration_ms } : {}),
    created_at: isoMs(e.at),
  };
}

function hookEvents(log: Log, hook: MockWebhook) {
  const disabledAt =
    hook.disabledHoursAgo === undefined ? undefined : log.now - hook.disabledHoursAgo * 3600;
  return events(log).filter(
    (e) => hook.types.includes(e.type) && (disabledAt === undefined || e.at <= disabledAt),
  );
}

function toWebhook(log: Log, hook: MockWebhook): Webhook {
  const list = hookEvents(log, hook);
  let delivered = 0;
  for (const e of list) if (plan(log, hook, e).status === "delivered") delivered += 1;
  const first = list[0];
  return {
    id: hook.id,
    url: hook.url,
    status: hook.disabledHoursAgo === undefined ? "enabled" : "disabled",
    ...(hook.disabledHoursAgo !== undefined
      ? {
          disabled_at: iso(log.now - hook.disabledHoursAgo * 3600),
          disabled_reason: "failing" as const,
        }
      : {}),
    events: hook.events,
    secret_hint: hook.secret,
    retry: { tries: TRIES.length, window_seconds: DAY },
    deliveries_24h: list.length,
    ...(list.length > 0 ? { success_rate_24h: delivered / list.length } : {}),
    ...(first ? { last_delivery_at: isoMs(first.at) } : {}),
    created_at: iso(log.now - hook.createdDaysAgo * DAY),
  };
}

export const listWebhooks = (log: Log): WebhookList => ({
  data: HOOKS.map((h) => toWebhook(log, h)),
});

export const getWebhook = (log: Log, id: string): Webhook => toWebhook(log, find(id));

export function listWebhookDeliveries(
  log: Log,
  id: string,
  query: ListWebhookDeliveriesQuery,
): WebhookDeliveryList {
  const hook = find(id);
  const wanted = query.status ?? [];
  const rows = hookEvents(log, hook)
    .map((e) => ({ e, p: plan(log, hook, e) }))
    .filter(({ p }) => wanted.length === 0 || wanted.includes(p.status));
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const limit = query.limit ?? 25;
  const has_more = offset + limit < rows.length;
  return {
    data: rows.slice(offset, offset + limit).map(({ e, p }) => toDelivery(log, hook, e, p)),
    total: rows.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
  };
}

const REASON: Record<number, string> = { 200: "OK", 404: "Not Found", 503: "Service Unavailable" };

export function getWebhookDelivery(
  log: Log,
  id: string,
  deliveryId: string,
): WebhookDeliveryDetail {
  const hook = find(id);
  const match = /^whd_(\d{2})([0-9A-Z]+)([DFR])$/.exec(deliveryId);
  const type = match ? KIND[match[3] ?? ""] : undefined;
  const i = match && `wh_${match[1]}` === hook.id ? findMessage(log, `msg_${match[2]}`) : -1;
  const e =
    i < 0 || !type ? undefined : hookEvents(log, hook).find((x) => x.i === i && x.type === type);
  if (!e) throw new ApiError(404, `No delivery ${deliveryId} in the last 24 hours.`);
  const p = plan(log, hook, e);
  const d = toDelivery(log, hook, e, p);
  const last = p.attempts[p.attempts.length - 1];
  const url = new URL(hook.url);
  const source = SOURCES[log.source[e.i] ?? 0];
  const reply = REPLIES[log.last[e.i] ?? NONE];
  const { to } = words(log, e.i);
  const body = JSON.stringify(
    {
      id: d.event_id,
      type: e.type,
      created: iso(Math.floor(e.at)),
      data: {
        message: d.message_id,
        to,
        ...(reply && e.type !== "message.delivered" ? { reply: reply.text } : {}),
        source: source?.name ?? "",
      },
    },
    null,
    2,
  );
  const t = Math.floor(Date.parse(last?.started_at ?? isoMs(e.at)) / 1000);
  const sig = Array.from({ length: 32 }, (_, k) =>
    Math.floor(noise(t + k * 7919) * 16).toString(16),
  ).join("");
  const code = last?.response_code;
  return {
    ...d,
    webhook_id: hook.id,
    endpoint: hook.url,
    attempt_log: p.attempts,
    max_attempts: TRIES.length,
    ...(p.next !== undefined ? { next_attempt_at: isoMs(p.next) } : {}),
    expires_at: isoMs(e.at + DAY),
    request: {
      start_line: `POST ${url.pathname} HTTP/1.1`,
      headers: [
        { name: "Host", value: url.host },
        { name: "Content-Type", value: "application/json" },
        { name: "User-Agent", value: "Afluem-Webhooks/0.4.0" },
        { name: "Afluem-Event", value: e.type },
        { name: "Afluem-Delivery", value: d.id },
        { name: "Afluem-Signature", value: `t=${t},v1=${sig}` },
      ],
      body,
    },
    ...(code !== undefined
      ? {
          response: {
            start_line: `HTTP/1.1 ${code} ${REASON[code] ?? ""}`.trim(),
            headers: [
              {
                name: "Content-Type",
                value:
                  code === 200 ? "application/json" : code === 503 ? "text/html" : "text/plain",
              },
              ...(code === 503 && p.attempts.length === 1
                ? [{ name: "Retry-After", value: "120" }]
                : []),
            ],
            body:
              code === 200
                ? '{"ok":true}'
                : code === 503
                  ? "<html><body>upstream unavailable</body></html>"
                  : "404 page not found",
          },
        }
      : {}),
  };
}
