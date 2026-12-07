import { ApiError } from "../errors.ts";
import type {
  ListWebhookDeliveriesQuery,
  Webhook,
  WebhookAttempt,
  WebhookCreate,
  WebhookCreated,
  WebhookDelivery,
  WebhookDeliveryDetail,
  WebhookDeliveryList,
  WebhookEventType,
  WebhookFormat,
  WebhookList,
} from "../types.ts";
import { QUEUE_LIFETIME, R, REPLIES, SOURCES } from "./catalog.ts";
import { DELIVERED, type Log, NONE, RETURNED } from "./engine.ts";
import { findMessage, words } from "./messages.ts";
import { noise } from "./random.ts";
import { iso, isoMs, numbersOf, pageOf, uuidOf } from "./wire.ts";

const DAY = 86_400;

/** The id of the n-th endpoint. */
export const hookId = (n: number) => uuidOf(n, 0xa11, "a");

const hookNumber = (id: string) => numbersOf(id, "a")?.[0] ?? 0;
const TRIES = [0, 120, 1800, 21_600, DAY];

interface MockWebhook {
  id: string;
  url: string;
  events: string[];
  format?: WebhookFormat;
  secret: string;
  createdDaysAgo: number;
  disabledHoursAgo?: number;
}

const SEEDED: MockWebhook[] = [
  {
    id: hookId(1),
    url: "https://hooks.example.com/afluem",
    events: ["message.*"],
    secret: "whsec_...3kQe",
    createdDaysAgo: 41,
  },
  {
    id: hookId(2),
    url: "https://crm.example.net/hooks/afluem",
    events: ["message.returned", "message.complained"],
    secret: "whsec_...v8Ta",
    createdDaysAgo: 9,
    disabledHoursAgo: 3,
  },
];

let HOOKS: MockWebhook[] = [...SEEDED];

/** Whether an endpoint receives an event type: message.* takes every one, as on the server. */
const receives = (hook: MockWebhook, type: WebhookEventType) =>
  hook.events.includes("message.*") || hook.events.includes(type);

/** Adds an endpoint; the mock shows its secret once, as the server does. */
export function createWebhook(log: Log, request: WebhookCreate): WebhookCreated {
  const url = request.url.trim();
  if (!/^https:\/\/[^/\s:@]+/.test(url))
    throw new ApiError(400, "url must be an https URL, such as https://hooks.example.com/afluem");
  if (request.events.length === 0)
    throw new ApiError(400, "events must name at least one event type");
  const format = request.format ?? "afluem";
  if (!["afluem", "resend", "postmark", "sendgrid", "mailgun"].includes(format))
    throw new ApiError(400, "format must be afluem, resend, postmark, sendgrid or mailgun");
  if (format === "resend" && request.events.includes("message.unsubscribed"))
    throw new ApiError(400, "the resend format does not carry message.unsubscribed");
  if (format === "postmark" && request.events.includes("message.deferred"))
    throw new ApiError(400, "the postmark format does not carry message.deferred");
  const events = request.events.includes("message.*")
    ? ["message.*"]
    : [...new Set(request.events)].sort();
  const n = HOOKS.reduce((max, h) => Math.max(max, hookNumber(h.id)), 0) + 1;
  const secret =
    format === "sendgrid"
      ? `MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE${"k3V8sQ2mXo9TzR4pLw7NbY1cHd6EfGjA5uIqZr0Ue8M".repeat(2).slice(0, 84)}${String(n).padStart(4, "0")}`
      : format === "mailgun"
        ? `${"3f9a1c7e5b2d8f40".repeat(4).slice(0, 60)}${String(n).padStart(4, "0")}`
        : `whsec_${"k3V8sQ2mXo9TzR4pLw7NbY1cHd6EfGjA5uIqZr0Ue8M".slice(0, 40)}${String(n).padStart(4, "0")}`;
  const hook: MockWebhook = {
    id: hookId(n),
    url,
    events,
    format,
    secret: `${format === "sendgrid" || format === "mailgun" ? "" : "whsec_"}...${secret.slice(-4)}`,
    createdDaysAgo: 0,
  };
  HOOKS = [...HOOKS, hook];
  return { ...toWebhook(log, hook), secret };
}

export function deleteWebhook(id: string) {
  find(id);
  HOOKS = HOOKS.filter((h) => h.id !== id);
}

export function resetWebhooks() {
  HOOKS = [...SEEDED];
  toggles.clear();
}

const KIND: Record<string, WebhookEventType> = {
  "0": "message.delivered",
  "1": "message.deferred",
  "2": "message.returned",
};
const DIGIT: Partial<Record<WebhookEventType, string>> = {
  "message.delivered": "0",
  "message.deferred": "1",
  "message.returned": "2",
};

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

interface Off {
  from: number;
  to?: number;
  reason: "failing" | "operator";
}

const toggles = new Map<string, { disabled: boolean; at: number }[]>();
const redelivered = new Map<string, number[]>();

/** When the endpoint was off: since it failed, and each Disable until the next Enable. */
function offIntervals(log: Log, hook: MockWebhook): Off[] {
  const out: Off[] = [];
  if (hook.disabledHoursAgo !== undefined) {
    out.push({ from: log.now - hook.disabledHoursAgo * 3600, reason: "failing" });
  }
  for (const t of toggles.get(hook.id) ?? []) {
    const open = out.find((o) => o.to === undefined);
    if (t.disabled && !open) out.push({ from: t.at, reason: "operator" });
    if (!t.disabled && open) open.to = t.at;
  }
  return out;
}

const offAt = (offs: Off[], t: number) =>
  offs.some((o) => t >= o.from && (o.to === undefined || t < o.to));

interface Plan {
  attempts: WebhookAttempt[];
  status: WebhookDelivery["status"];
  next?: number;
}

/**
 * What each try got: most succeed at once, a few time out once, a few keep getting 503, and a
 * failing endpoint answers 404. Tries stop while the endpoint is off; Redeliver now adds one.
 */
function plan(log: Log, hook: MockWebhook, e: Event, id: string): Plan {
  const r = (salt: number) => noise(e.at * 7 + (log.cellIndex[e.i] ?? 0) * 131 + salt * 65_537);
  const offs = offIntervals(log, hook);
  const roll = r(1);
  const attempts: WebhookAttempt[] = [];
  let result: Plan | undefined;
  for (let k = 0; k < TRIES.length && !result; k += 1) {
    const start = e.at + (TRIES[k] ?? 0);
    if (offAt(offs, start)) {
      result = { attempts, status: "failed" };
      break;
    }
    if (start > log.now) {
      result =
        attempts.length === 0
          ? { attempts, status: "retrying" }
          : { attempts, status: "retrying", next: start };
      break;
    }
    const n = k + 1;
    if (hook.disabledHoursAgo !== undefined) {
      attempts.push({
        number: n,
        started_at: isoMs(start),
        response_code: 404,
        duration_ms: Math.round(90 + r(n) * 60),
      });
    } else if (roll < 0.0015) {
      attempts.push({
        number: n,
        started_at: isoMs(start),
        response_code: 503,
        duration_ms: Math.round(900 + r(n) * 600),
        ...(k === 0 ? { retry_after_seconds: TRIES[1] } : {}),
      });
    } else if (roll < 0.005 && k === 0) {
      attempts.push({ number: n, started_at: isoMs(start), duration_ms: 30_000, error: "timeout" });
    } else {
      attempts.push({
        number: n,
        started_at: isoMs(start),
        response_code: 200,
        duration_ms: Math.round(40 + r(n) * 140),
      });
      result = { attempts, status: "delivered" };
    }
  }
  let plan: Plan = result ?? { attempts, status: "failed" };
  for (const at of redelivered.get(id) ?? []) {
    const ok = hook.disabledHoursAgo === undefined;
    attempts.push({
      number: attempts.length + 1,
      started_at: isoMs(at),
      response_code: ok ? 200 : 404,
      duration_ms: Math.round(40 + noise(at) * 140),
      redelivered: true,
    });
    if (ok) plan = { attempts, status: "delivered" };
  }
  return plan;
}

function find(id: string): MockWebhook {
  const hook = HOOKS.find((h) => h.id === id);
  if (!hook) throw new ApiError(404, `No webhook ${id}.`);
  return hook;
}

const deliveryId = (log: Log, hook: MockWebhook, e: Event, variant = "a") => {
  const [cell, , , , index] = words(log, e.i).id.split("-");
  const n = hookNumber(hook.id).toString(16).padStart(4, "0");
  return `${cell}-${n}-7000-${variant}00${DIGIT[e.type] ?? "0"}-${index}`;
};

function toDelivery(log: Log, hook: MockWebhook, e: Event, p: Plan): WebhookDelivery {
  const last = p.attempts[p.attempts.length - 1];
  const id = deliveryId(log, hook, e);
  return {
    id,
    event_id: deliveryId(log, hook, e, "b"),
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
  const offs = offIntervals(log, hook);
  const since = log.now - hook.createdDaysAgo * DAY;
  return events(log).filter((e) => e.at >= since && receives(hook, e.type) && !offAt(offs, e.at));
}

function toWebhook(log: Log, hook: MockWebhook): Webhook {
  const list = hookEvents(log, hook);
  let delivered = 0;
  for (const e of list)
    if (plan(log, hook, e, deliveryId(log, hook, e)).status === "delivered") delivered += 1;
  const off = offIntervals(log, hook).find((o) => o.to === undefined);
  const first = list[0];
  return {
    id: hook.id,
    url: hook.url,
    status: off ? "disabled" : "enabled",
    ...(off ? { disabled_at: isoMs(off.from), disabled_reason: off.reason } : {}),
    events: hook.events,
    format: hook.format ?? "afluem",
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
    .map((e) => ({ e, p: plan(log, hook, e, deliveryId(log, hook, e)) }))
    .filter(({ p }) => wanted.length === 0 || wanted.includes(p.status));
  return pageOf(rows, query, ({ e, p }) => toDelivery(log, hook, e, p));
}

const REASON: Record<number, string> = { 200: "OK", 404: "Not Found", 503: "Service Unavailable" };

export function getWebhookDelivery(log: Log, id: string, wanted: string): WebhookDeliveryDetail {
  const hook = find(id);
  const match = /^([0-9a-f]{8})-([0-9a-f]{4})-7000-a00([0-2])-([0-9a-f]{12})$/.exec(wanted);
  const type = match ? KIND[match[3] ?? ""] : undefined;
  const i =
    match && Number.parseInt(match[2] ?? "", 16) === hookNumber(hook.id)
      ? findMessage(log, `${match[1]}-0000-7000-8000-${match[4]}`)
      : -1;
  const e =
    i < 0 || !type ? undefined : hookEvents(log, hook).find((x) => x.i === i && x.type === type);
  if (!e) throw new ApiError(404, `No delivery ${wanted} in the last 24 hours.`);
  const p = plan(log, hook, e, wanted);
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
  const sig = btoa(
    String.fromCharCode(
      ...Array.from({ length: 32 }, (_, k) => Math.floor(noise(t + k * 7919) * 256)),
    ),
  );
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
        { name: "content-type", value: "application/json" },
        { name: "user-agent", value: "afluem-webhooks/1" },
        { name: "webhook-id", value: d.id },
        { name: "webhook-timestamp", value: String(t) },
        { name: "webhook-signature", value: `v1,${sig}` },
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

function toggle(log: Log, id: string, disabled: boolean, now: number): Webhook {
  const hook = find(id);
  const list = toggles.get(id) ?? [];
  list.push({ disabled, at: now });
  toggles.set(id, list);
  return toWebhook(log, hook);
}

export const disableWebhook = (log: Log, id: string, now: number) => toggle(log, id, true, now);

export const enableWebhook = (log: Log, id: string, now: number) => toggle(log, id, false, now);

/** Sends a delivery's event again now, outside the retry schedule. */
export function redeliverWebhook(
  log: Log,
  id: string,
  delivery: string,
  now: number,
): WebhookDeliveryDetail {
  const hook = find(id);
  getWebhookDelivery(log, id, delivery);
  if (offIntervals(log, hook).some((o) => o.to === undefined)) {
    throw new ApiError(409, `${new URL(hook.url).host} is disabled.`);
  }
  redelivered.set(delivery, [...(redelivered.get(delivery) ?? []), now]);
  return getWebhookDelivery(log, id, delivery);
}
