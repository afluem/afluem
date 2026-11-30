import { ApiError } from "../errors.ts";
import type { IpAddress, IpDetail, IpPoolList } from "../types.ts";
import { IPS, type MockIp, PROVIDERS, SOURCES } from "./catalog.ts";
import { DEFERRED, deferralAttempts, ipOf, type Log, RETURNED } from "./engine.ts";
import { iso, resolveRange } from "./stats.ts";

const DAY = 86_400;

const POOLS = [
  { id: "pool_01", name: "transactional" },
  { id: "pool_02", name: "bulk" },
];

const BLOCKLISTS = ["zen.spamhaus.org", "b.barracudacentral.org", "bl.spamcop.net"];

const added: MockIp[] = [];
const all = () => [...IPS, ...added];

/** The most a warming address may send on a day of its warm-up, rounded to 50. */
const limitOn = (ip: MockIp, day: number) =>
  ip.warmup ? Math.round((ip.warmup.daily_limit * 1.45 ** (day - ip.warmup.day)) / 50) * 50 : 0;

interface Tally {
  sent: number;
  deferrals: number;
  providers: number[][];
}

let cache: { key: string; tally: Map<string, Tally> } | undefined;

/** What each address sent in the 24h window Messages uses, by provider and outcome. */
function tally(log: Log): Map<string, Tally> {
  const key = `${log.now}|${log.size}`;
  if (cache?.key === key) return cache.tally;
  const out = new Map<string, Tally>(
    IPS.map((ip) => [
      ip.address,
      { sent: 0, deferrals: 0, providers: PROVIDERS.map(() => [0, 0, 0]) },
    ]),
  );
  const { from, to } = resolveRange(log, { window: "24h" }, 3600);
  for (let i = 0; i < log.size; i += 1) {
    const created = log.created[i] ?? 0;
    if (created < from || created >= to) continue;
    const t = out.get(ipOf(log, i));
    if (!t) continue;
    t.sent += 1;
    t.deferrals += deferralAttempts(log, i);
    const row = t.providers[log.provider[i] ?? 0];
    const status = log.status[i];
    const col = status === DEFERRED ? 1 : status === RETURNED ? 2 : 0;
    if (row) row[col] = (row[col] ?? 0) + 1;
  }
  cache = { key, tally: out };
  return out;
}

function toAddress(log: Log, ip: MockIp): IpAddress {
  const t = tally(log).get(ip.address);
  const sent = t?.sent ?? 0;
  return {
    address: ip.address,
    ...(ip.ptr ? { ptr: ip.ptr } : {}),
    ptr_state: ip.ptr ? "matches" : "missing",
    state: ip.warmup ? "warming" : "active",
    ...(ip.warmup ? { warmup: ip.warmup } : {}),
    sent_24h: ip.warmup ? Math.min(sent, ip.warmup.daily_limit) : sent,
    deferred_rate_24h: sent === 0 ? 0 : (t?.deferrals ?? 0) / (sent + (t?.deferrals ?? 0)),
  };
}

/** The pools, each address with what it sent over the last 24 hours. */
export function ipPools(log: Log): IpPoolList {
  return {
    data: POOLS.map((pool) => ({
      id: pool.id,
      name: pool.name,
      sources: SOURCES.filter((s) => s.pool === pool.name).map((s) => ({
        type: s.type,
        id: s.id,
        name: s.name,
      })),
      ips: all()
        .filter((ip) => ip.pool === pool.name)
        .map((ip) => toAddress(log, ip)),
    })),
  };
}

/** One address: its DNS, warm-up by day, what each provider did with its mail, and the blocklists. */
export function ipDetail(log: Log, address: string): IpDetail {
  const ip = all().find((x) => x.address === address);
  if (!ip) throw new ApiError(404, `No IP ${address} on this instance.`);
  const pool = POOLS.find((p) => p.name === ip.pool) ?? { id: "", name: ip.pool };
  const t = tally(log).get(ip.address);
  const today = log.now - (log.now % DAY);
  const warmupDays = ip.warmup
    ? Array.from({ length: Math.min(7, ip.warmup.day) }, (_, k) => {
        const back = Math.min(7, ip.warmup?.day ?? 1) - 1 - k;
        const day = (ip.warmup?.day ?? 1) - back;
        const from = today - back * DAY;
        let sent = 0;
        for (let i = 0; i < log.size; i += 1) {
          const c = log.created[i] ?? 0;
          if (c >= from && c < from + DAY && c <= log.now && ipOf(log, i) === ip.address) sent += 1;
        }
        return {
          day,
          date: iso(from).slice(0, 10),
          daily_limit: limitOn(ip, day),
          sent: Math.min(sent, limitOn(ip, day)),
        };
      })
    : undefined;
  return {
    ...toAddress(log, ip),
    pool,
    helo: "mail.example.com",
    ...(warmupDays ? { warmup_days: warmupDays } : {}),
    providers: PROVIDERS.map((p, k) => {
      const [delivered = 0, deferred = 0, returned = 0] = t?.providers[k] ?? [];
      return { provider: { id: p.id, label: p.label }, delivered, deferred, returned };
    }).filter((r) => r.delivered + r.deferred + r.returned > 0),
    blocklists: BLOCKLISTS.map((zone) => ({
      zone,
      listed: false,
      checked_at: iso(log.now - (log.now % 900)),
    })),
  };
}

/** Adds an address to a pool: no PTR yet, day 1 of a 30-day warm-up at 50 a day. */
export function addIp(log: Log, poolId: string, address: string): IpAddress {
  const pool = POOLS.find((p) => p.id === poolId);
  if (!pool) throw new ApiError(404, `No pool ${poolId}.`);
  const value = address.trim();
  const octets = value.split(".");
  if (octets.length !== 4 || octets.some((o) => !/^\d{1,3}$/.test(o) || Number(o) > 255)) {
    throw new ApiError(400, "address must be an IPv4 address, such as 203.0.113.28.");
  }
  if (all().some((ip) => ip.address === value))
    throw new ApiError(409, `${value} is already on this instance.`);
  const ip: MockIp = {
    address: value,
    pool: pool.name,
    share: 0,
    warmup: { day: 1, days: 30, daily_limit: 50 },
  };
  added.push(ip);
  return toAddress(log, ip);
}
