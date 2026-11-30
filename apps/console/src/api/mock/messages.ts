import type {
  ListMessagesQuery,
  Message,
  MessageList,
  MessageStatus,
  Reply,
  SourceStats,
  SourceStatsList,
  SourceType,
  StatsWindow,
} from "../types.ts";
import { DEFERRALS, deliveryStats, iso, RETURNS } from "./delivery.ts";
import { noise } from "./random.ts";

interface MockSource {
  type: SourceType;
  id: string;
  name: string;
  from: string;
  subjects: string[];
  weights: Record<MessageStatus, number>;
}

const SOURCES: MockSource[] = [
  {
    type: "api_key",
    id: "key_01",
    name: "prod-billing",
    from: "billing@example.com",
    subjects: ["Invoice 2026-{n}", "Payment received", "Your receipt from Acme"],
    weights: { delivered: 62, deferred: 48, returned: 40 },
  },
  {
    type: "smtp_credential",
    id: "smtp_01",
    name: "smtp-relay-01",
    from: "alerts@example.com",
    subjects: ["Weekly digest", "Backup finished on db-{n}", "Disk usage above 80% on app-{n}"],
    weights: { delivered: 11, deferred: 26, returned: 33 },
  },
  {
    type: "journey",
    id: "jrn_01",
    name: "Welcome series",
    from: "hello@example.com",
    subjects: ["Welcome to Acme, {name}", "Three things to set up first", "Your first week"],
    weights: { delivered: 9, deferred: 12, returned: 15 },
  },
  {
    type: "journey",
    id: "jrn_02",
    name: "Renewal reminders",
    from: "hello@example.com",
    subjects: ["Your renewal is in 7 days", "Your plan renews tomorrow"],
    weights: { delivered: 8, deferred: 6, returned: 5 },
  },
  {
    type: "api_key",
    id: "key_02",
    name: "prod-auth",
    from: "security@example.com",
    subjects: ["Password reset", "Your sign-in code is {n}", "New sign-in from Firefox"],
    weights: { delivered: 7, deferred: 5, returned: 4 },
  },
  {
    type: "api_key",
    id: "key_03",
    name: "staging-app",
    from: "staging@example.net",
    subjects: ["[staging] Test message {n}"],
    weights: { delivered: 3, deferred: 3, returned: 3 },
  },
];

const NAMES = [
  "lena",
  "kim",
  "joao",
  "mia",
  "rafael",
  "ana",
  "tiago",
  "noor",
  "sven",
  "ines",
  "omar",
  "yuki",
  "lucas",
  "priya",
  "hana",
  "marta",
  "ole",
  "zoe",
  "ravi",
  "elif",
  "ops",
  "team",
  "billing",
  "support",
  "hello",
  "admin",
  "it",
  "finance",
];

const DOMAINS = ["example.com", "example.net", "example.org"];

function pick<T>(list: readonly T[], r: number): T {
  return list[Math.floor(r * list.length) % list.length] as T;
}

function weighted<T>(list: readonly T[], weight: (item: T) => number, r: number): T {
  const total = list.reduce((n, item) => n + weight(item), 0);
  let at = r * total;
  for (const item of list) {
    at -= weight(item);
    if (at < 0) return item;
  }
  return list[list.length - 1] as T;
}

function replyFrom([code, enhanced_code, category]: [number, string, Reply["category"], number]) {
  return { code, enhanced_code, category };
}

function message(
  start: number,
  index: number,
  status: MessageStatus,
  span: number,
  now: number,
): Message {
  const r = (salt: number) => noise(Math.floor(start / 60) * 7919 + index * 104_729 + salt);
  const created = start + Math.floor(r(1) * span);
  const source = weighted(SOURCES, (s) => s.weights[status], r(2));
  const name = pick(NAMES, r(3));
  const to = `${name}${r(4) < 0.3 ? Math.floor(r(5) * 90 + 10) : ""}@${pick(DOMAINS, r(6))}`;
  const subject = pick(source.subjects, r(7))
    .replace("{name}", name.charAt(0).toUpperCase() + name.slice(1))
    .replace("{n}", String(1000 + Math.floor(r(8) * 9000)));
  let attempts = 1;
  let last_reply: Reply | undefined;
  if (status === "delivered") {
    attempts = r(9) < 0.02 ? 2 : 1;
    last_reply = { code: 250, enhanced_code: "2.0.0" };
  } else if (status === "deferred") {
    if (now - created < 120 && r(9) < 0.5) {
      attempts = 0;
    } else {
      attempts = 1 + Math.floor(r(10) * 4);
      last_reply = replyFrom(weighted(DEFERRALS, (d) => d[3], r(11)));
    }
  } else {
    attempts = r(9) < 0.1 ? 2 : 1;
    last_reply = replyFrom(weighted(RETURNS, (d) => d[3], r(11)));
  }
  return {
    id: `msg_${created.toString(36).toUpperCase()}${index.toString(36).toUpperCase().padStart(3, "0")}`,
    created_at: iso(created),
    from: source.from,
    to,
    subject,
    source: { type: source.type, id: source.id, name: source.name },
    status,
    ...(last_reply ? { last_reply } : {}),
    attempts,
  };
}

let cache: { key: string; log: Message[] } | undefined;

/** Every message of the window, newest first, built from the same buckets as deliveryStats. */
export function messageLog(window: StatsWindow, now: Date): Message[] {
  const seconds = Math.floor(now.getTime() / 1000);
  const key = `${window}|${seconds}`;
  if (cache?.key === key) return cache.log;
  const stats = deliveryStats(window, now);
  const log: Message[] = [];
  for (const bucket of stats.buckets) {
    const start = Date.parse(bucket.start) / 1000;
    const span = Math.max(1, Math.min(stats.bucket_seconds, seconds - start));
    let index = 0;
    for (const status of ["delivered", "deferred", "returned"] as const) {
      for (let i = 0; i < bucket[status]; i += 1) {
        log.push(message(start, index, status, span, seconds));
        index += 1;
      }
    }
  }
  log.sort((a, b) => b.created_at.localeCompare(a.created_at) || b.id.localeCompare(a.id));
  cache = { key, log };
  return log;
}

export function listMessages(query: ListMessagesQuery, now: Date): MessageList {
  const window = query.window ?? "24h";
  const stats = deliveryStats(window, now);
  const words = (query.q ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  const statuses = query.status ?? [];
  const sources = query.source ?? [];
  const matched = messageLog(window, now).filter(
    (m) =>
      (statuses.length === 0 || statuses.includes(m.status)) &&
      (sources.length === 0 || sources.includes(m.source.id)) &&
      words.every((w) => `${m.to} ${m.subject} ${m.id}`.toLowerCase().includes(w)),
  );
  if (query.sort === "created_at") matched.reverse();
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const limit = query.limit ?? 25;
  const data = matched.slice(offset, offset + limit);
  const has_more = offset + limit < matched.length;
  return {
    window,
    from: stats.from,
    to: stats.to,
    data,
    total: matched.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
  };
}

export function sourceStats(window: StatsWindow, now: Date, limit = 10): SourceStatsList {
  const stats = deliveryStats(window, now);
  const rows = new Map<string, SourceStats>();
  for (const m of messageLog(window, now)) {
    const row = rows.get(m.source.id) ?? {
      source: m.source,
      sent: 0,
      delivered: 0,
      deferred: 0,
      returned: 0,
    };
    row.sent += 1;
    row[m.status] += 1;
    rows.set(m.source.id, row);
  }
  const data = [...rows.values()].sort((a, b) => b.sent - a.sent);
  return { window, from: stats.from, to: stats.to, data: data.slice(0, limit) };
}
