import { ApiError } from "../errors.ts";
import type {
  ListSuppressionsQuery,
  Suppression,
  SuppressionCounts,
  SuppressionDetail,
  SuppressionList,
  SuppressionRequest,
} from "../types.ts";
import { REPLIES, SOURCES } from "./catalog.ts";
import type { Log } from "./engine.ts";
import { suppressionOf, words } from "./messages.ts";
import { peopleSuppressions } from "./people.ts";
import { iso, pageOf } from "./wire.ts";

const SOFT_DAYS = 7;

let cache: { key: string; records: Suppression[] } | undefined;

/**
 * The records the log would have written: a hard bounce for each address that does
 * not exist, a soft bounce for a full mailbox (for 7 days), and the unsubscribes and
 * complaints of marketing mail. The newest record of an address wins.
 */
function logRecords(log: Log): Suppression[] {
  const key = `${log.now}|${log.size}`;
  if (cache?.key === key) return cache.records;
  const byAddress = new Map<string, Suppression>();
  const put = (r: Suppression) => {
    const old = byAddress.get(`${r.recipient}|${r.topic}`);
    if (!old || old.occurred_at < r.occurred_at) byAddress.set(`${r.recipient}|${r.topic}`, r);
  };
  for (let i = 0; i < log.size; i += 1) {
    const event = suppressionOf(log, i);
    if (!event) continue;
    const created = log.created[i] ?? 0;
    const source = SOURCES[log.source[i] ?? 0];
    const soft = event.reason === "soft_bounce";
    if (soft && created + SOFT_DAYS * 86_400 < log.now) continue;
    const bounce = event.reason === "hard_bounce" || soft;
    const at = iso(event.at);
    put({
      recipient: words(log, i).to,
      topic: event.reason === "unsubscribe" ? "*marketing" : "*",
      reason: event.reason,
      evidence: bounce
        ? `dsn:${REPLIES[log.last[i] ?? 0]?.enhanced ?? ""}`
        : event.reason === "complaint"
          ? "fbl:abuse"
          : "List-Unsubscribe-Post",
      message_id: words(log, i).id,
      ...(source ? { origin: { type: source.type, id: source.id, name: source.name } } : {}),
      occurred_at: at,
      created_at: at,
      ...(soft ? { expires_at: iso(created + SOFT_DAYS * 86_400) } : {}),
    });
  }
  const manual = iso(log.now - 12 * 86_400);
  put({
    recipient: "old@example.net",
    topic: "*",
    reason: "manual",
    evidence: "Asked by email to stop all mail",
    occurred_at: manual,
    created_at: manual,
  });
  for (const r of peopleSuppressions()) put(r);
  const list = [...byAddress.values()]
    .filter((r) => r.created_at <= iso(log.now))
    .sort(
      (a, b) => b.created_at.localeCompare(a.created_at) || a.recipient.localeCompare(b.recipient),
    );
  cache = { key, records: list };
  return list;
}

const added = new Map<string, Suppression>();
const removed = new Set<string>();

/** Counts the records added and removed in this session. */
let changes = 0;
export const suppressionsVersion = () => changes;
const keyOf = (r: { recipient: string; topic: string }) => `${r.recipient}|${r.topic}`;

/** The records of the log, less those removed in this session, plus those added in it. */
/** A log with no mail, as the empty and first-run scenarios have, holds only what was added by hand. */
function records(log: Log): Suppression[] {
  if (log.size === 0) return [...added.values()];
  return [
    ...logRecords(log).filter((r) => !removed.has(keyOf(r)) && !added.has(keyOf(r))),
    ...added.values(),
  ].sort(
    (a, b) => b.created_at.localeCompare(a.created_at) || a.recipient.localeCompare(b.recipient),
  );
}

/** Adds a manual record; an active one for the same address and topic answers 409. */
export function addSuppression(log: Log, request: SuppressionRequest, now: number): Suppression {
  const recipient = request.recipient.trim().toLowerCase();
  if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(recipient))
    throw new ApiError(400, "recipient must be an email address.");
  const topic = request.topic.trim() || "*";
  const at = iso(Math.floor(now));
  const active = records(log).find(
    (r) => r.recipient === recipient && r.topic === topic && (!r.expires_at || r.expires_at > at),
  );
  if (active) throw new ApiError(409, `${recipient} already has a record on this topic.`);
  const record: Suppression = {
    recipient,
    topic,
    reason: "manual",
    evidence: request.note?.trim() || "console",
    occurred_at: at,
    created_at: at,
  };
  added.set(keyOf(record), record);
  changes += 1;
  return record;
}

/** Removes one record of an address. */
export function removeSuppression(log: Log, recipient: string, topic: string): void {
  const key = keyOf({ recipient: recipient.trim().toLowerCase(), topic });
  if (!records(log).some((r) => keyOf(r) === key))
    throw new ApiError(404, `No record for ${recipient} on ${topic}.`);
  if (added.has(key)) added.delete(key);
  else removed.add(key);
  changes += 1;
}

export function activeRecords(log: Log): Suppression[] {
  const now = iso(log.now);
  return records(log).filter((r) => !r.expires_at || r.expires_at > now);
}

export function listSuppressions(log: Log, query: ListSuppressionsQuery): SuppressionList {
  const q = (query.q ?? "").trim().toLowerCase();
  const reasons = query.reason ?? [];
  const searched = records(log).filter((r) => !q || r.recipient.includes(q));
  const matched = searched.filter((r) => reasons.length === 0 || reasons.includes(r.reason));
  const counts: SuppressionCounts = {
    all: searched.length,
    hard_bounce: 0,
    soft_bounce: 0,
    complaint: 0,
    unsubscribe: 0,
    manual: 0,
  };
  for (const r of searched) counts[r.reason] += 1;
  return { ...pageOf(matched, query, (r) => r), counts };
}

/** Every record of one address, and whether each kind of message to it would go out now. */
export function getSuppression(log: Log, recipient: string): SuppressionDetail {
  const address = recipient.trim().toLowerCase();
  const own = records(log).filter((r) => r.recipient === address);
  if (own.length === 0) throw new ApiError(404, `${address} is not suppressed.`);
  const now = iso(log.now);
  const active = own.filter((r) => !r.expires_at || r.expires_at > now);
  const all = active.some((r) => r.topic === "*");
  return {
    recipient: address,
    records: own,
    transactional: all ? "suppressed" : "not_suppressed",
    marketing:
      all || active.some((r) => r.topic === "*marketing") ? "suppressed" : "not_suppressed",
  };
}
