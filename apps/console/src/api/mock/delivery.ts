import type {
  DeliveryBucket,
  DeliveryStats,
  OutcomeCounts,
  ReplyCategory,
  ReplyStats,
  ReplyStatsList,
  SourceStats,
  SourceStatsList,
  SourceType,
  StatsWindow,
} from "../types.ts";
import { apportion, noise } from "./random.ts";

const HOUR = 3600;

export const WINDOWS: Record<StatsWindow, { seconds: number; bucket: number }> = {
  "1h": { seconds: HOUR, bucket: 300 },
  "24h": { seconds: 24 * HOUR, bucket: HOUR },
  "7d": { seconds: 7 * 24 * HOUR, bucket: 6 * HOUR },
};

const PER_HOUR = [
  175, 185, 280, 210, 345, 325, 390, 590, 640, 730, 785, 960, 950, 945, 945, 880, 885, 765, 680,
  670, 615, 435, 315, 240,
];

const iso = (seconds: number) => new Date(seconds * 1000).toISOString().replace(".000Z", "Z");

function bounds(window: StatsWindow, now: Date) {
  const { seconds, bucket } = WINDOWS[window];
  const to = (Math.floor(now.getTime() / 1000 / bucket) + 1) * bucket;
  return { from: to - seconds, to, bucket };
}

function bucketAt(start: number, bucket: number, now: number): DeliveryBucket {
  const hour = new Date(start * 1000).getUTCHours();
  const elapsed = Math.min(bucket, Math.max(0, now - start));
  const sent = Math.round(((PER_HOUR[hour] ?? 0) * elapsed * (0.85 + 0.3 * noise(start))) / HOUR);
  const ageHours = (now - start) / HOUR;
  const deferredRate = 0.004 + 0.03 * Math.exp(-ageHours / 2) + 0.004 * noise(start + 1);
  const returnedRate = 0.004 + 0.004 * noise(start + 2);
  const deferred = Math.round(sent * deferredRate);
  const returned = Math.round(sent * returnedRate);
  return { start: iso(start), delivered: sent - deferred - returned, deferred, returned };
}

function buckets(from: number, to: number, bucket: number, now: number) {
  const list: DeliveryBucket[] = [];
  for (let start = from; start < to; start += bucket) list.push(bucketAt(start, bucket, now));
  return list;
}

function total(list: DeliveryBucket[]): OutcomeCounts {
  const counts = { sent: 0, delivered: 0, deferred: 0, returned: 0 };
  for (const b of list) {
    counts.delivered += b.delivered;
    counts.deferred += b.deferred;
    counts.returned += b.returned;
  }
  counts.sent = counts.delivered + counts.deferred + counts.returned;
  return counts;
}

export function deliveryStats(window: StatsWindow, now: Date): DeliveryStats {
  const { from, to, bucket } = bounds(window, now);
  const seconds = Math.floor(now.getTime() / 1000);
  const current = buckets(from, to, bucket, seconds);
  return {
    window,
    from: iso(from),
    to: iso(to),
    bucket_seconds: bucket,
    totals: total(current),
    previous: total(buckets(from - (to - from), from, bucket, seconds)),
    buckets: current,
  };
}

const SOURCES: {
  type: SourceType;
  id: string;
  name: string;
  weights: [delivered: number, deferred: number, returned: number];
}[] = [
  { type: "api_key", id: "key_01", name: "prod-billing", weights: [62, 48, 40] },
  { type: "smtp_credential", id: "smtp_01", name: "smtp-relay-01", weights: [11, 26, 33] },
  { type: "journey", id: "jrn_01", name: "Welcome series", weights: [9, 12, 15] },
  { type: "journey", id: "jrn_02", name: "Renewal reminders", weights: [8, 6, 5] },
  { type: "api_key", id: "key_02", name: "prod-auth", weights: [7, 5, 4] },
  { type: "api_key", id: "key_03", name: "staging-app", weights: [3, 3, 3] },
];

export function sourceStats(window: StatsWindow, now: Date, limit = 10): SourceStatsList {
  const stats = deliveryStats(window, now);
  const pick = (i: 0 | 1 | 2) => SOURCES.map((s) => s.weights[i]);
  const delivered = apportion(stats.totals.delivered, pick(0));
  const deferred = apportion(stats.totals.deferred, pick(1));
  const returned = apportion(stats.totals.returned, pick(2));
  const data: SourceStats[] = SOURCES.map(({ type, id, name }, i) => {
    const d = delivered[i] ?? 0;
    const q = deferred[i] ?? 0;
    const r = returned[i] ?? 0;
    return { source: { type, id, name }, sent: d + q + r, delivered: d, deferred: q, returned: r };
  })
    .filter((s) => s.sent > 0)
    .sort((a, b) => b.sent - a.sent);
  return { window, from: stats.from, to: stats.to, data: data.slice(0, limit) };
}

const DEFERRALS: [number, string, ReplyCategory, number][] = [
  [451, "4.7.1", "policy", 55],
  [421, "4.7.28", "rate_limited", 30],
  [452, "4.2.2", "mailbox_full", 15],
];

const RETURNS: [number, string, ReplyCategory, number][] = [
  [550, "5.1.1", "recipient_unknown", 60],
  [550, "5.7.26", "sender_authentication", 15],
  [554, "5.7.1", "policy", 15],
  [552, "5.2.2", "mailbox_full", 10],
];

export function replyStats(window: StatsWindow, now: Date, limit = 10): ReplyStatsList {
  const stats = deliveryStats(window, now);
  const { delivered, deferred, returned } = stats.totals;
  const temporary = Math.round(deferred * 1.4 + delivered * 0.01);
  const rows: ReplyStats[] = [{ code: 250, enhanced_code: "2.0.0", count: delivered }];
  for (const [list, count] of [
    [DEFERRALS, temporary],
    [RETURNS, returned],
  ] as const) {
    const parts = apportion(
      count,
      list.map((r) => r[3]),
    );
    list.forEach(([code, enhanced_code, category], i) => {
      rows.push({ code, enhanced_code, category, count: parts[i] ?? 0 });
    });
  }
  const data = rows.filter((r) => r.count > 0).sort((a, b) => b.count - a.count);
  return { window, from: stats.from, to: stats.to, data: data.slice(0, limit) };
}
