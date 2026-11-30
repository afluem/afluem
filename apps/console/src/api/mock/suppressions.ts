import type { ListSuppressionsQuery, Suppression, SuppressionList } from "../types.ts";
import { R, REPLIES, SOURCES } from "./catalog.ts";
import { DELIVERED, type Log, RETURNED } from "./engine.ts";
import { words } from "./messages.ts";
import { noise } from "./random.ts";
import { iso } from "./stats.ts";

const SOFT_DAYS = 7;

let cache: { key: string; records: Suppression[] } | undefined;

/**
 * The records the log would have written: a hard bounce for each address that does
 * not exist, a soft bounce for a full mailbox (for 7 days), and the unsubscribes and
 * complaints of journey mail. The newest record of an address wins.
 */
function records(log: Log): Suppression[] {
  const key = `${log.now}|${log.size}`;
  if (cache?.key === key) return cache.records;
  const byAddress = new Map<string, Suppression>();
  const put = (r: Suppression) => {
    const old = byAddress.get(`${r.recipient}|${r.topic}`);
    if (!old || old.occurred_at < r.occurred_at) byAddress.set(`${r.recipient}|${r.topic}`, r);
  };
  for (let i = 0; i < log.size; i += 1) {
    const created = log.created[i] ?? 0;
    const source = SOURCES[log.source[i] ?? 0];
    const origin = source ? { type: source.type, id: source.id, name: source.name } : undefined;
    const at = iso(created);
    if (log.status[i] === RETURNED) {
      const last = log.last[i];
      if (last !== R.unknownUser && last !== R.mailboxFull5) continue;
      const soft = last === R.mailboxFull5;
      if (soft && created + SOFT_DAYS * 86_400 < log.now) continue;
      put({
        recipient: words(log, i).to,
        topic: "*",
        reason: soft ? "soft_bounce" : "hard_bounce",
        evidence: `dsn:${REPLIES[last]?.enhanced ?? ""}`,
        ...(origin ? { origin } : {}),
        occurred_at: at,
        created_at: at,
        ...(soft ? { expires_at: iso(created + SOFT_DAYS * 86_400) } : {}),
      });
    } else if (log.status[i] === DELIVERED && source?.type === "journey") {
      const roll = noise(created * 3 + (log.cellIndex[i] ?? 0));
      if (roll > 0.004) continue;
      const later = iso(created + 3600 + (Math.floor(roll * 1e6) % 86_400));
      put({
        recipient: words(log, i).to,
        topic: roll < 0.0005 ? "*" : "*marketing",
        reason: roll < 0.0005 ? "complaint" : "unsubscribe",
        evidence: roll < 0.0005 ? "fbl:yahoo" : "List-Unsubscribe-Post",
        ...(origin ? { origin } : {}),
        occurred_at: later,
        created_at: later,
      });
    }
  }
  const manual = iso(log.now - 12 * 86_400);
  put({
    recipient: "old@example.net",
    topic: "*",
    reason: "manual",
    evidence: "Tiago Ferraz",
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

export function listSuppressions(log: Log, query: ListSuppressionsQuery): SuppressionList {
  const q = (query.q ?? "").trim().toLowerCase();
  const reasons = query.reason ?? [];
  const matched = records(log).filter(
    (r) => (!q || r.recipient.includes(q)) && (reasons.length === 0 || reasons.includes(r.reason)),
  );
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const limit = query.limit ?? 25;
  const has_more = offset + limit < matched.length;
  return {
    data: matched.slice(offset, offset + limit),
    total: matched.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
  };
}
