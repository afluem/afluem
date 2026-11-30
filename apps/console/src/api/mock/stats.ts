import type {
  DeliveryStats,
  MetricDimension,
  MetricName,
  MetricRow,
  MetricsReport,
  MetricValues,
  OutcomeCounts,
  QueueSnapshot,
  ReplyStats,
  ReplyStatsList,
  SourceStats,
  SourceStatsList,
  StatsWindow,
} from "../types.ts";
import { AGE_BUCKETS, PROVIDERS, QUEUE_LIFETIME, REPLIES, SOURCES } from "./catalog.ts";
import {
  DEFERRED,
  DELIVERED,
  deferralAttempts,
  type Filters,
  type Log,
  NONE,
  RETURNED,
  select,
} from "./engine.ts";
import { pausedAt } from "./queue-control.ts";

const HOUR = 3600;
const SPANS: Record<StatsWindow, number> = { "1h": HOUR, "24h": 24 * HOUR, "7d": 7 * 24 * HOUR };
const OVERVIEW_BUCKETS: Record<StatsWindow, number> = { "1h": 300, "24h": HOUR, "7d": 6 * HOUR };

export const iso = (seconds: number) =>
  new Date(seconds * 1000).toISOString().replace(".000Z", "Z");
const seconds = (text: string) => Math.floor(Date.parse(text) / 1000);

export interface Range {
  from: number;
  to: number;
  window?: StatsWindow;
}

/** The range of a request: a window that ends at the end of the bucket holding now, or start and end. */
export function resolveRange(
  log: Log,
  query: { window?: StatsWindow; start?: string; end?: string },
  bucket: number,
): Range {
  if (query.start && query.end) {
    return {
      from: Math.floor(seconds(query.start) / bucket) * bucket,
      to: Math.ceil(seconds(query.end) / bucket) * bucket,
    };
  }
  const window = query.window ?? "24h";
  const to = (Math.floor(log.now / bucket) + 1) * bucket;
  return { from: to - SPANS[window], to, window };
}

export function resolutionFor(span: number) {
  if (span <= 2 * HOUR) return 300;
  if (span <= 36 * HOUR) return HOUR;
  return 6 * HOUR;
}

function outcomes(log: Log, indexes: number[]): OutcomeCounts {
  const counts = { sent: indexes.length, delivered: 0, deferred: 0, returned: 0 };
  for (const i of indexes) {
    const s = log.status[i];
    if (s === DELIVERED) counts.delivered += 1;
    else if (s === DEFERRED) counts.deferred += 1;
    else counts.returned += 1;
  }
  return counts;
}

export function deliveryStats(log: Log, window: StatsWindow): DeliveryStats {
  const bucket = OVERVIEW_BUCKETS[window];
  const { from, to } = resolveRange(log, { window }, bucket);
  const all = select(log, from - SPANS[window], to);
  const now = all.filter((i) => (log.created[i] ?? 0) >= from);
  const before = all.filter((i) => (log.created[i] ?? 0) < from);
  const buckets = [];
  for (let start = from; start < to; start += bucket) {
    const inside = now.filter((i) => {
      const t = log.created[i] ?? 0;
      return t >= start && t < start + bucket;
    });
    const o = outcomes(log, inside);
    buckets.push({
      start: iso(start),
      delivered: o.delivered,
      deferred: o.deferred,
      returned: o.returned,
    });
  }
  return {
    window,
    from: iso(from),
    to: iso(to),
    bucket_seconds: bucket,
    totals: outcomes(log, now),
    previous: outcomes(log, before),
    buckets,
  };
}

export function sourceStats(log: Log, window: StatsWindow, limit = 10): SourceStatsList {
  const { from, to } = resolveRange(log, { window }, OVERVIEW_BUCKETS[window]);
  const indexes = select(log, from, to);
  const data: SourceStats[] = SOURCES.map((source, k) => {
    const mine = indexes.filter((i) => log.source[i] === k);
    return {
      source: { type: source.type, id: source.id, name: source.name },
      ...outcomes(log, mine),
    };
  })
    .filter((s) => s.sent > 0)
    .sort((a, b) => b.sent - a.sent);
  return { window, from: iso(from), to: iso(to), data: data.slice(0, limit) };
}

export interface ReplyQuery extends Filters {
  window?: StatsWindow;
  start?: string;
  end?: string;
  limit?: number;
  class?: "deferred" | "returned";
  samples?: number;
}

export function replyStats(log: Log, query: ReplyQuery): ReplyStatsList {
  const window = query.window ?? "24h";
  const range = resolveRange(log, query, query.start ? 60 : OVERVIEW_BUCKETS[window]);
  const indexes = select(log, range.from, range.to, query);
  const rows = new Map<
    number,
    { count: number; last: number; providers: number[]; deferredFirst: number }
  >();
  const add = (reply: number, i: number, n: number, deferredFirst = 0) => {
    if (n <= 0) return;
    const row = rows.get(reply) ?? {
      count: 0,
      last: 0,
      providers: PROVIDERS.map(() => 0),
      deferredFirst: 0,
    };
    row.count += n;
    row.last = Math.max(row.last, log.created[i] ?? 0);
    const p = log.provider[i] ?? 0;
    row.providers[p] = (row.providers[p] ?? 0) + n;
    row.deferredFirst += deferredFirst;
    rows.set(reply, row);
  };
  for (const i of indexes) {
    const first = log.firstDeferral[i] ?? NONE;
    const last = log.last[i] ?? NONE;
    const status = log.status[i];
    if (first !== NONE) add(first, i, deferralAttempts(log, i));
    if (status === DELIVERED) add(last, i, 1);
    if (status === RETURNED) {
      const same = first !== NONE && REPLIES[first]?.category === REPLIES[last]?.category;
      add(last, i, 1, same || last === 10 ? 1 : 0);
    }
  }
  const data: ReplyStats[] = [...rows.entries()]
    .filter(([reply]) => {
      const code = REPLIES[reply]?.code ?? 0;
      if (query.class === "deferred") return code >= 400 && code < 500;
      if (query.class === "returned") return code >= 500;
      return true;
    })
    .map(([reply, row]) => {
      const r = REPLIES[reply];
      const top = row.providers.indexOf(Math.max(...row.providers));
      const out: ReplyStats = {
        code: r?.code ?? 0,
        enhanced_code: r?.enhanced,
        count: row.count,
        last_seen_at: iso(row.last),
        top_provider: {
          id: PROVIDERS[top]?.id ?? "other",
          label: PROVIDERS[top]?.label ?? "Other",
        },
      };
      if (r?.category) out.category = r.category;
      if (query.class === "returned") out.deferred_first = row.deferredFirst;
      if (query.samples && r)
        out.samples = [{ text: r.text, count: row.count, last_seen_at: iso(row.last) }];
      return out;
    })
    .sort((a, b) => b.count - a.count);
  return {
    window,
    from: iso(range.from),
    to: iso(range.to),
    data: data.slice(0, query.limit ?? 10),
  };
}

const RECIPIENT_CAUSES = new Set([
  "recipient_unknown",
  "domain_unknown",
  "mailbox_disabled",
  "mailbox_full",
]);
const POLICY_CAUSES = new Set([
  "policy",
  "sender_authentication",
  "transport_security",
  "rate_limited",
  "content",
]);

const bump = (list: number[], at: number) => {
  list[at] = (list[at] ?? 0) + 1;
};

function percentile(values: number[], p: number) {
  if (values.length === 0) return null;
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.min(sorted.length - 1, Math.floor(p * sorted.length))] ?? null;
}

/** Every metric of the contract for a set of messages. */
export function measure(log: Log, indexes: number[], names: MetricName[]): MetricValues {
  const c = {
    sent: indexes.length,
    delivered: 0,
    deferred: 0,
    returned: 0,
    firstAttempt: 0,
    tls: 0,
    deferrals: 0,
    recipient: 0,
    policy: 0,
    expired: 0,
    attempts: [0, 0, 0, 0],
    latencyBuckets: [0, 0, 0, 0, 0],
  };
  const latencies: number[] = [];
  const sources = new Set<number>();
  const domains = new Set<string>();
  const perMinute = new Map<number, number>();
  for (const i of indexes) {
    const status = log.status[i];
    const attempts = log.attempts[i] ?? 0;
    sources.add(log.source[i] ?? 0);
    domains.add(SOURCES[log.source[i] ?? 0]?.domain ?? "");
    const minute = Math.floor((log.created[i] ?? 0) / 60);
    perMinute.set(minute, (perMinute.get(minute) ?? 0) + 1);
    c.deferrals += deferralAttempts(log, i);
    if (status === DELIVERED) {
      c.delivered += 1;
      if (attempts === 1) c.firstAttempt += 1;
      if (log.tls[i]) c.tls += 1;
      bump(c.attempts, attempts <= 1 ? 0 : attempts === 2 ? 1 : attempts <= 5 ? 2 : 3);
      const l = log.latency[i] ?? 0;
      latencies.push(l);
      bump(c.latencyBuckets, l < 1 ? 0 : l < 5 ? 1 : l < 30 ? 2 : l < 300 ? 3 : 4);
    } else if (status === DEFERRED) c.deferred += 1;
    else {
      c.returned += 1;
      const category = REPLIES[log.last[i] ?? 0]?.category ?? "";
      if (category === "expired") c.expired += 1;
      else if (RECIPIENT_CAUSES.has(category)) c.recipient += 1;
      else if (POLICY_CAUSES.has(category)) c.policy += 1;
    }
  }
  const rate = (n: number, d: number) => (d === 0 ? null : n / d);
  const all: Record<MetricName, number | null> = {
    sent: c.sent,
    delivered: c.delivered,
    deferred: c.deferred,
    returned: c.returned,
    delivered_rate: rate(c.delivered, c.sent),
    deferred_rate: rate(c.deferred, c.sent),
    returned_rate: rate(c.returned, c.sent),
    delivered_first_attempt: c.firstAttempt,
    first_attempt_rate: rate(c.firstAttempt, c.sent),
    delivered_tls: c.tls,
    tls_rate: rate(c.tls, c.delivered),
    latency_p50: names.includes("latency_p50") ? percentile(latencies, 0.5) : null,
    latency_p95: names.includes("latency_p95") ? percentile(latencies, 0.95) : null,
    deferral_attempts: c.deferrals,
    returned_recipient: c.recipient,
    returned_policy: c.policy,
    returned_expired: c.expired,
    suppressions_added: c.recipient,
    attempts_1: c.attempts[0] ?? 0,
    attempts_2: c.attempts[1] ?? 0,
    attempts_3_5: c.attempts[2] ?? 0,
    attempts_6_plus: c.attempts[3] ?? 0,
    latency_under_1s: c.latencyBuckets[0] ?? 0,
    latency_1s_5s: c.latencyBuckets[1] ?? 0,
    latency_5s_30s: c.latencyBuckets[2] ?? 0,
    latency_30s_5m: c.latencyBuckets[3] ?? 0,
    latency_over_5m: c.latencyBuckets[4] ?? 0,
    sources: sources.size,
    sending_domains: domains.size,
    peak_per_minute: Math.max(0, ...perMinute.values()),
  };
  return Object.fromEntries(names.map((name) => [name, all[name]]));
}

function keyOf(log: Log, i: number, dimension: MetricDimension) {
  const source = SOURCES[log.source[i] ?? 0];
  if (dimension === "provider") {
    const p = PROVIDERS[log.provider[i] ?? 0];
    return { id: p?.id ?? "other", label: p?.label ?? "Other" };
  }
  if (dimension === "source") return { id: source?.id ?? "", label: source?.name ?? "" };
  if (dimension === "sending_domain")
    return { id: source?.domain ?? "", label: source?.domain ?? "" };
  return { id: source?.pool ?? "", label: source?.pool ?? "" };
}

export interface MetricsQuery extends Filters {
  window?: StatsWindow;
  start?: string;
  end?: string;
  metrics: MetricName[];
  group_by?: MetricDimension;
  compare?: "none" | "previous_period";
  trend_points?: number;
  limit?: number;
}

export function metricsReport(log: Log, query: MetricsQuery): MetricsReport {
  const span =
    query.start && query.end
      ? seconds(query.end) - seconds(query.start)
      : SPANS[query.window ?? "24h"];
  const resolution = resolutionFor(span);
  const { from, to } = resolveRange(log, query, resolution);
  const length = to - from;
  const compare = query.compare === "previous_period";
  const all = select(log, compare ? from - length : from, to, query);
  const inRange = all.filter((i) => (log.created[i] ?? 0) >= from);
  const before = compare ? all.filter((i) => (log.created[i] ?? 0) < from) : [];
  const groupBy = query.group_by ?? "time";
  const completeUntil = Math.floor(log.now / resolution) * resolution;
  const rows: MetricRow[] = [];
  let other: MetricValues | undefined;

  if (groupBy === "time") {
    const slots = new Map<number, number[]>();
    const previous = new Map<number, number[]>();
    for (const i of inRange) {
      const slot = Math.floor(((log.created[i] ?? 0) - from) / resolution);
      const list = slots.get(slot) ?? [];
      list.push(i);
      slots.set(slot, list);
    }
    for (const i of before) {
      const slot = Math.floor(((log.created[i] ?? 0) - from + length) / resolution);
      const list = previous.get(slot) ?? [];
      list.push(i);
      previous.set(slot, list);
    }
    for (let slot = 0; slot * resolution < length; slot += 1) {
      const start = from + slot * resolution;
      const row: MetricRow = {
        start: iso(start),
        complete: start + resolution <= log.now,
        values: measure(log, slots.get(slot) ?? [], query.metrics),
      };
      if (compare) row.previous = measure(log, previous.get(slot) ?? [], query.metrics);
      rows.push(row);
    }
  } else {
    const groups = new Map<
      string,
      { key: { id: string; label: string }; now: number[]; before: number[] }
    >();
    const into = (i: number, side: "now" | "before") => {
      const key = keyOf(log, i, groupBy);
      const group = groups.get(key.id) ?? { key, now: [], before: [] };
      group[side].push(i);
      groups.set(key.id, group);
    };
    for (const i of inRange) into(i, "now");
    for (const i of before) into(i, "before");
    const sorted = [...groups.values()]
      .filter((g) => g.now.length > 0)
      .sort((a, b) => b.now.length - a.now.length);
    const limit = query.limit ?? 10;
    const points = query.trend_points ?? 0;
    const first = query.metrics[0];
    for (const group of sorted.slice(0, limit)) {
      const row: MetricRow = { key: group.key, values: measure(log, group.now, query.metrics) };
      if (compare) row.previous = measure(log, group.before, query.metrics);
      if (points > 0 && first) {
        const step = length / points;
        row.trend = Array.from({ length: points }, (_, k) => {
          const lo = from + k * step;
          const inside = group.now.filter((i) => {
            const t = log.created[i] ?? 0;
            return t >= lo && t < lo + step;
          });
          return measure(log, inside, [first])[first] ?? null;
        });
      }
      rows.push(row);
    }
    const rest = sorted.slice(limit).flatMap((g) => g.now);
    if (rest.length > 0) other = measure(log, rest, query.metrics);
  }

  const report: MetricsReport = {
    start: iso(from),
    end: iso(to),
    resolution_seconds: resolution,
    complete_until: iso(completeUntil),
    totals: measure(log, inRange, query.metrics),
    rows,
  };
  if (compare) report.previous = measure(log, before, query.metrics);
  if (other) report.other = other;
  return report;
}

export function queueSnapshot(log: Log, filters: Filters = {}): QueueSnapshot {
  const indexes = select(log, 0, log.now + 1, filters);
  const queued = indexes.filter((i) => log.status[i] === DEFERRED);
  const providers = PROVIDERS.map((p) => ({
    provider: { id: p.id, label: p.label },
    total: 0,
    counts: AGE_BUCKETS.map(() => 0),
    rate_per_minute: 0,
    ...(p.limitPerMinute ? { limit_per_minute: p.limitPerMinute } : {}),
    ...(pausedAt(p.id) !== undefined ? { paused_at: iso(pausedAt(p.id) ?? 0) } : {}),
  }));
  let oldest = 0;
  let neverAttempted = 0;
  let expiring = 0;
  for (const i of queued) {
    const age = log.now - (log.created[i] ?? 0);
    oldest = Math.max(oldest, age);
    if ((log.attempts[i] ?? 0) === 0) neverAttempted += 1;
    if (QUEUE_LIFETIME - age < 24 * 3600) expiring += 1;
    const row = providers[log.provider[i] ?? 0];
    if (!row) continue;
    row.total += 1;
    const bucket = AGE_BUCKETS.findIndex(
      (b) => age >= b.min_seconds && (b.max_seconds === undefined || age < b.max_seconds),
    );
    row.counts[bucket] = (row.counts[bucket] ?? 0) + 1;
  }
  for (const i of indexes) {
    if ((log.created[i] ?? 0) < log.now - 600) continue;
    const row = providers[log.provider[i] ?? 0];
    if (row) row.rate_per_minute += 0.1;
  }
  return {
    as_of: iso(log.now),
    total: queued.length,
    never_attempted: neverAttempted,
    retrying: queued.length - neverAttempted,
    oldest_seconds: oldest,
    expiring_24h: expiring,
    age_buckets: AGE_BUCKETS,
    providers: providers
      .map((p) => ({ ...p, rate_per_minute: Math.round(p.rate_per_minute * 10) / 10 }))
      .filter(
        (p) =>
          p.total > 0 ||
          p.limit_per_minute !== undefined ||
          p.paused_at !== undefined ||
          filters.provider?.includes(p.provider.id),
      )
      .sort((a, b) => b.total - a.total),
  };
}
