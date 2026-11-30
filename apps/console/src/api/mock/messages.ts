import type { ListMessagesQuery, Message, MessageList, MessageStatus } from "../types.ts";
import { NAMES, PROVIDERS, R, RECIPIENT_DOMAINS, REPLIES, SOURCES } from "./catalog.ts";
import { DEFERRED, DELIVERED, type Log, NONE, RETURNED, select } from "./engine.ts";
import { pausedAt, retriedAt } from "./queue-control.ts";
import { noise } from "./random.ts";
import { iso, resolveRange } from "./stats.ts";

const STATUS: MessageStatus[] = ["delivered", "deferred", "returned"];

const pick = <T>(list: readonly T[], r: number) =>
  list[Math.floor(r * list.length) % list.length] as T;

function cellOf(log: Log, i: number) {
  return Math.floor((log.created[i] ?? 0) / 300) * 300;
}

function seed(log: Log, i: number) {
  return (salt: number) =>
    noise(cellOf(log, i) * 977 + (log.cellIndex[i] ?? 0) * 6151 + salt * 31_337);
}

export interface SuppressingEvent {
  reason: "hard_bounce" | "soft_bounce" | "complaint" | "unsubscribe";
  at: number;
}

/**
 * The suppression a message causes, if any: a returned message to a mailbox that does not
 * exist or is full, or a journey message whose recipient unsubscribed or complained.
 */
export function suppressionOf(log: Log, i: number): SuppressingEvent | undefined {
  const created = log.created[i] ?? 0;
  if (log.status[i] === RETURNED) {
    if (log.last[i] === R.unknownUser) return { reason: "hard_bounce", at: created };
    if (log.last[i] === R.mailboxFull5) return { reason: "soft_bounce", at: created };
    return undefined;
  }
  if (log.status[i] !== DELIVERED || SOURCES[log.source[i] ?? 0]?.type !== "journey")
    return undefined;
  const roll = noise(created * 3 + (log.cellIndex[i] ?? 0));
  if (roll > 0.004) return undefined;
  return {
    reason: roll < 0.0005 ? "complaint" : "unsubscribe",
    at: created + 3600 + (Math.floor(roll * 1e6) % 86_400),
  };
}

/**
 * The recipient and subject of a message, drawn from where it sits in the log. A message that
 * causes a suppression goes to an address of its own, so no later message reaches that address.
 */
export function words(log: Log, i: number) {
  const r = seed(log, i);
  const source = SOURCES[log.source[i] ?? 0];
  const name = pick(NAMES, r(1));
  const local = suppressionOf(log, i)
    ? `${name}.${Math.floor(r(7) * 36 ** 4)
        .toString(36)
        .padStart(4, "0")}`
    : `${name}${r(2) < 0.3 ? Math.floor(r(3) * 90 + 10) : ""}`;
  const to = `${local}@${pick(RECIPIENT_DOMAINS, r(4))}`;
  const subject = pick(source?.subjects ?? [""], r(5))
    .replace("{name}", name.charAt(0).toUpperCase() + name.slice(1))
    .replace("{n}", String(1000 + Math.floor(r(6) * 9000)));
  const id = `msg_${cellOf(log, i).toString(36).toUpperCase()}${(log.cellIndex[i] ?? 0).toString(36).toUpperCase().padStart(3, "0")}`;
  return { to, subject, id };
}

/**
 * When a deferred message is tried again: never while its provider is paused, 2s after a
 * Retry now, 2s after now before its first try, then on its next 15-minute step.
 */
export function nextAttempt(log: Log, i: number): number | undefined {
  const provider = PROVIDERS[log.provider[i] ?? 0]?.id ?? "";
  if (pausedAt(provider) !== undefined) return undefined;
  const retry = retriedAt(provider);
  if (retry !== undefined && retry + 2 > log.now) return retry + 2;
  if ((log.attempts[i] ?? 0) === 0) return log.now + 2;
  const created = log.created[i] ?? 0;
  return created + 0.3 + (Math.floor((log.now - created) / 900) + 1) * 900;
}

export function toMessage(log: Log, i: number): Message {
  const source = SOURCES[log.source[i] ?? 0];
  const provider = PROVIDERS[log.provider[i] ?? 0];
  const last = log.last[i] ?? NONE;
  const reply = last === NONE ? undefined : REPLIES[last];
  const { to, subject, id } = words(log, i);
  const status = log.status[i] ?? DELIVERED;
  const next = nextAttempt(log, i);
  return {
    id,
    created_at: iso(log.created[i] ?? 0),
    from: source?.from ?? "",
    to,
    subject,
    source: { type: source?.type ?? "api_key", id: source?.id ?? "", name: source?.name ?? "" },
    provider: { id: provider?.id ?? "other", label: provider?.label ?? "Other" },
    ip_pool: source?.pool ?? "",
    status: STATUS[status] ?? "delivered",
    ...(reply
      ? {
          last_reply: {
            code: reply.code,
            enhanced_code: reply.enhanced,
            ...(reply.category ? { category: reply.category } : {}),
          },
        }
      : {}),
    attempts: status === DEFERRED || reply ? (log.attempts[i] ?? 0) : 0,
    ...(status === DEFERRED && next !== undefined ? { next_attempt_at: iso(Math.ceil(next)) } : {}),
  };
}

/** The positions of a list, in its order: the same rules for the list and for a message opened from it. */
export function matchList(log: Log, query: ListMessagesQuery) {
  const range = resolveRange(
    log,
    query,
    query.start ? 60 : query.window === "7d" ? 6 * 3600 : query.window === "1h" ? 300 : 3600,
  );
  const statuses = query.status ?? [];
  const terms = (query.q ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  const matched = select(log, range.from, range.to, query).filter((i) => {
    if (statuses.length && !statuses.includes(STATUS[log.status[i] ?? 0] ?? "delivered"))
      return false;
    if (terms.length === 0) return true;
    const w = words(log, i);
    const text = `${w.to} ${w.subject} ${w.id}`.toLowerCase();
    return terms.every((t) => text.includes(t));
  });
  matched.sort((a, b) => (log.created[b] ?? 0) - (log.created[a] ?? 0) || b - a);
  if (query.sort === "created_at") matched.reverse();
  return { range, matched };
}

export function listMessages(log: Log, query: ListMessagesQuery): MessageList {
  const { range, matched } = matchList(log, query);
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const limit = query.limit ?? 25;
  const has_more = offset + limit < matched.length;
  return {
    window: range.window ?? "24h",
    from: iso(range.from),
    to: iso(range.to),
    data: matched.slice(offset, offset + limit).map((i) => toMessage(log, i)),
    total: matched.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
  };
}

/** The position in the log of a message id, or -1. */
export function findMessage(log: Log, id: string): number {
  const match = /^msg_([0-9A-Z]+)([0-9A-Z]{3})$/.exec(id);
  if (!match) return -1;
  const cell = Number.parseInt(match[1] ?? "", 36);
  const index = Number.parseInt(match[2] ?? "", 36);
  for (let i = 0; i < log.size; i += 1) {
    const created = log.created[i] ?? 0;
    if (created >= cell && created < cell + 300 && log.cellIndex[i] === index) return i;
  }
  return -1;
}
