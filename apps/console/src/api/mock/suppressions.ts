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
import { iso, pageOf } from "./wire.ts";

let cache: { key: string; records: Suppression[] } | undefined;

/**
 * The records the log would have written: a hard bounce for each address that does not
 * exist and the complaints of marketing mail. The newest record of an address wins.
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
    const source = SOURCES[log.source[i] ?? 0];
    const at = iso(event.at);
    put({
      recipient: words(log, i).to,
      topic: "*",
      reason: event.reason,
      evidence:
        event.reason === "hard_bounce"
          ? `dsn:${REPLIES[log.last[i] ?? 0]?.enhanced ?? ""}`
          : "fbl:abuse",
      message_id: words(log, i).id,
      ...(source ? { origin: { type: source.type, id: source.id, name: source.name } } : {}),
      occurred_at: at,
      created_at: at,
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
  if (active)
    throw new ApiError(409, `${recipient} already has a record on this topic.`, {
      code: "already_suppressed",
    });
  const record: Suppression = {
    recipient,
    topic,
    reason: "manual",
    evidence: request.note?.trim() || "console",
    occurred_at: at,
    created_at: at,
  };
  added.set(keyOf(record), record);
  return record;
}

/** Removes one record of an address. */
export function removeSuppression(log: Log, recipient: string, topic: string): void {
  const key = keyOf({ recipient: recipient.trim().toLowerCase(), topic });
  if (!records(log).some((r) => keyOf(r) === key))
    throw new ApiError(404, `No record for ${recipient} on ${topic}.`);
  if (added.has(key)) added.delete(key);
  else removed.add(key);
}

export function listSuppressions(log: Log, query: ListSuppressionsQuery): SuppressionList {
  const q = (query.q ?? "").trim().toLowerCase();
  const reasons = query.reason ?? [];
  const searched = records(log).filter((r) => !q || r.recipient.includes(q));
  const matched = searched.filter((r) => reasons.length === 0 || reasons.includes(r.reason));
  const counts: SuppressionCounts = {
    all: searched.length,
    hard_bounce: 0,
    complaint: 0,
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
