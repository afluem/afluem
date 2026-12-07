import {
  GMAIL,
  INCIDENT_SECONDS,
  IPS,
  OTHER,
  OUTLOOK,
  PROVIDERS,
  QUEUE_LIFETIME,
  R,
  SOURCES,
} from "./catalog.ts";
import { noise } from "./random.ts";

export const DELIVERED = 0;
export const DEFERRED = 1;
export const RETURNED = 2;
export const NONE = 255;

const CELL = 300;
const DAYS = 14;
const HOUR = 3600;

const PER_HOUR = [
  175, 185, 280, 210, 345, 325, 390, 590, 640, 730, 785, 960, 950, 945, 945, 880, 885, 765, 680,
  670, 615, 435, 315, 240,
];

/**
 * Every message of the last 14 days, one column per field, in the order they were
 * accepted cell by cell. Each message is drawn from its cell start and its index in the
 * cell, so the same minute always gives the same messages.
 */
export interface Log {
  now: number;
  size: number;
  created: Uint32Array;
  cellIndex: Uint16Array;
  status: Uint8Array;
  source: Uint8Array;
  provider: Uint8Array;
  attempts: Uint8Array;
  latency: Float32Array;
  tls: Uint8Array;
  last: Uint8Array;
  firstDeferral: Uint8Array;
}

const pick = (weights: number[], r: number) => {
  const total = weights.reduce((a, b) => a + b, 0);
  let at = r * total;
  for (let i = 0; i < weights.length; i += 1) {
    at -= weights[i] ?? 0;
    if (at < 0) return i;
  }
  return weights.length - 1;
};

const SOURCE_WEIGHTS = SOURCES.map((s) => s.weight);
const PROVIDER_WEIGHTS = PROVIDERS.map((p) => p.weight);
const SMTP_RELAY = SOURCES.findIndex((s) => s.id === "00000006-0000-7000-8000-0000000000a1");

function deferralFor(provider: number, source: number, incident: boolean, r: number) {
  if (provider === OUTLOOK && incident) return R.rateLimited;
  if (source === SMTP_RELAY && provider === GMAIL && r < 0.7) return R.auth4;
  if (provider === GMAIL) return r < 0.5 ? R.mailboxFull4 : R.rateLimited;
  if (provider === OTHER) return r < 0.8 ? R.greylisted : R.timeout;
  return r < 0.6 ? R.greylisted : R.rateLimited;
}

function returnFor(source: number, r: number) {
  if (source === SMTP_RELAY && r < 0.3) return R.auth5;
  if (r < 0.7) return R.unknownUser;
  if (r < 0.85) return R.blocked;
  return R.mailboxFull5;
}

function build(nowMs: number, empty: boolean): Log {
  const now = Math.floor(nowMs / 1000);
  const last = Math.floor(now / CELL) * CELL;
  const first = last - DAYS * 24 * HOUR;
  const counts: number[] = [];
  let size = 0;
  for (let c = first; c <= last; c += CELL) {
    const span = Math.min(CELL, now - c);
    if (span <= 0 || empty) {
      counts.push(0);
      continue;
    }
    const hour = new Date(c * 1000).getUTCHours();
    const expected = ((PER_HOUR[hour] ?? 0) * span * (0.85 + 0.3 * noise(c))) / HOUR;
    const n = Math.floor(expected) + (noise(c + 7) < expected % 1 ? 1 : 0);
    counts.push(n);
    size += n;
  }
  const log: Log = {
    now,
    size,
    created: new Uint32Array(size),
    cellIndex: new Uint16Array(size),
    status: new Uint8Array(size),
    source: new Uint8Array(size),
    provider: new Uint8Array(size),
    attempts: new Uint8Array(size),
    latency: new Float32Array(size),
    tls: new Uint8Array(size),
    last: new Uint8Array(size),
    firstDeferral: new Uint8Array(size),
  };
  let at = 0;
  counts.forEach((n, k) => {
    const c = first + k * CELL;
    const span = Math.min(CELL, now - c);
    for (let i = 0; i < n; i += 1) {
      const r = (salt: number) => noise(c * 131 + i * 7919 + salt * 104_729);
      const created = c + Math.floor(r(1) * span);
      const source = pick(SOURCE_WEIGHTS, r(2));
      const provider = pick(PROVIDER_WEIGHTS, r(3));
      const age = now - created;
      const incident = provider === OUTLOOK && age < INCIDENT_SECONDS;
      const p = PROVIDERS[provider];
      const deferP = incident ? 0.17 : (p?.deferBase ?? 0.02);
      const returnP = 0.004 * (SOURCES[source]?.returnFactor ?? 1);
      const roll = r(4);
      let status = DELIVERED;
      let attempts = 1;
      let latency = Number.NaN;
      let lastReply: number = R.ok;
      let firstDeferral: number = NONE;
      if (roll < returnP) {
        status = RETURNED;
        lastReply = returnFor(source, r(5));
      } else if (roll < returnP + deferP) {
        firstDeferral = deferralFor(provider, source, incident, r(6));
        const wait = (incident ? 900 : 300) * 2 ** Math.floor(r(7) * (incident ? 6 : 5));
        if (age < wait) {
          status = DEFERRED;
          attempts = Math.min(1 + Math.floor(age / 900), 12);
          lastReply = firstDeferral;
        } else if (firstDeferral === R.auth4 && r(8) < 0.4) {
          status = RETURNED;
          attempts = 2 + Math.floor(r(9) * 3);
          lastReply = R.auth5;
        } else if (age > QUEUE_LIFETIME && r(8) < 0.06) {
          status = RETURNED;
          attempts = 18;
          lastReply = R.expired;
        } else {
          attempts = 2 + Math.floor(r(9) * 4) + (r(10) < 0.1 ? 3 : 0);
          latency = wait + r(11) * 60;
        }
      } else {
        latency =
          (p?.latency ?? 1) * (incident ? 3 : 1) * (0.3 + 2.2 * -Math.log(1 - r(12) * 0.999));
        if (age < latency) {
          status = DEFERRED;
          attempts = 0;
          lastReply = NONE;
          latency = Number.NaN;
        }
      }
      log.created[at] = created;
      log.cellIndex[at] = i;
      log.status[at] = status;
      log.source[at] = source;
      log.provider[at] = provider;
      log.attempts[at] = attempts;
      log.latency[at] = latency;
      log.tls[at] = r(13) < (provider === OTHER ? 0.97 : 0.998) ? 1 : 0;
      log.last[at] = lastReply;
      log.firstDeferral[at] = firstDeferral;
      at += 1;
    }
  });
  return log;
}

let cache: { key: string; log: Log } | undefined;

/** The log as of now; rebuilt once a minute. */
export function logAt(now: Date, empty = false): Log {
  const minute = Math.floor(now.getTime() / 60_000);
  const key = `${minute}|${empty}`;
  if (cache?.key !== key) cache = { key, log: build((minute + 1) * 60_000 - 1, empty) };
  return cache.log;
}

export interface Filters {
  source?: string[];
  mailbox?: string[];
  sending_domain?: string[];
  ip_pool?: string[];
  ip?: string[];
}

/** The address a message left from: one of its pool's addresses, by each address's share. */
export function ipOf(log: Log, i: number): string {
  const pool = SOURCES[log.source[i] ?? 0]?.pool ?? "";
  let r = noise((log.created[i] ?? 0) * 17 + (log.cellIndex[i] ?? 0) * 29 + 7);
  const own = IPS.filter((ip) => ip.pool === pool);
  for (const ip of own) {
    if (r < ip.share) return ip.address;
    r -= ip.share;
  }
  return own[own.length - 1]?.address ?? "203.0.113.24";
}

/** The positions of the messages accepted in [from, to) that pass the filters. */
export function select(log: Log, from: number, to: number, filters: Filters = {}): number[] {
  const sources = filters.source?.length ? new Set(filters.source) : null;
  const mailboxes = filters.mailbox?.length ? new Set(filters.mailbox) : null;
  const domains = filters.sending_domain?.length ? new Set(filters.sending_domain) : null;
  const pools = filters.ip_pool?.length ? new Set(filters.ip_pool) : null;
  const ips = filters.ip?.length ? new Set(filters.ip) : null;
  const out: number[] = [];
  for (let i = 0; i < log.size; i += 1) {
    const t = log.created[i] ?? 0;
    if (t < from || t >= to) continue;
    const source = SOURCES[log.source[i] ?? 0];
    if (sources && !sources.has(source?.id ?? "")) continue;
    if (domains && !domains.has(source?.domain ?? "")) continue;
    if (pools && !pools.has(source?.pool ?? "")) continue;
    if (mailboxes && !mailboxes.has(PROVIDERS[log.provider[i] ?? 0]?.id ?? "")) continue;
    if (ips && !ips.has(ipOf(log, i))) continue;
    out.push(i);
  }
  return out;
}

/** The 4xx replies a message got: every attempt but the last for a delivered or returned one. */
export function deferralAttempts(log: Log, i: number): number {
  const status = log.status[i];
  const attempts = log.attempts[i] ?? 0;
  if (status === DEFERRED) return attempts;
  if (log.firstDeferral[i] === NONE) return 0;
  return Math.max(0, attempts - 1);
}
