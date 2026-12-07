import { ApiError } from "../errors.ts";
import type {
  DiscoveredIp,
  DiscoveredIpList,
  IpAddress,
  IpDetail,
  IpPool,
  IpPoolList,
  NodeList,
} from "../types.ts";
import { IPS, type MockIp, PROVIDERS, SOURCES, WARMUP } from "./catalog.ts";
import { DEFERRED, deferralAttempts, ipOf, type Log, RETURNED } from "./engine.ts";
import { resolveRange } from "./stats.ts";
import { iso } from "./wire.ts";

const DAY = 86_400;

const POOLS = [{ name: "transactional" }, { name: "bulk" }];

/** The delivery node that owns each address, as AFLUEM_NODE_ID names it. */
export const NODE_OF: Record<string, string> = {
  "203.0.113.24": "mta-1",
  "203.0.113.25": "mta-1",
  "203.0.113.26": "mta-2",
  "203.0.113.27": "mta-2",
};

const unknownPool = (name: string, status: 404 | 422) =>
  new ApiError(status, `no IP pool named ${name}`, { code: "pool_not_found" });

/** Pools moved to and pauses set from the console, kept apart from the catalog the log is built from. */
const moved = new Map<string, string>();
const paused = new Map<string, { at: number; reason?: string }>();
const poolOf = (ip: MockIp) => moved.get(ip.address) ?? ip.pool;

const BLOCKLISTS = ["zen.spamhaus.org", "b.barracudacentral.org", "bl.spamcop.net"];

const added: MockIp[] = [];
const all = () => [...IPS, ...added];

/** The most a warming address may send on a day of its warm-up. */
const limitOn = (ip: MockIp, day: number) => (ip.warmup ? (WARMUP[day - 1] ?? 0) : 0);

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

const STEPS = [
  { step: "allocate", after: 0 },
  { step: "blocklists", after: 3 },
  { step: "reverse_dns", after: 9 },
  { step: "spf", after: 12 },
  { step: "warmup", after: 15 },
] as const;

/** Seconds after Add IP when the reverse DNS is requested: the address can be replaced until then. */
const PTR_AFTER = 9;

/** The addresses in the instance's SPF record at a moment: all but those still before their SPF step. */
export function spfAddresses(now: number, seeded = true): string[] {
  return (seeded ? all() : added)
    .filter((ip) => ip.addedAt === undefined || now >= ip.addedAt + 12)
    .map((ip) => ip.address);
}

/** The provisioning steps of an added address at a moment, or none once its warm-up started. */
function provisioning(ip: MockIp, now: number): IpAddress["provisioning"] {
  if (ip.addedAt === undefined || now >= ip.addedAt + 15) return undefined;
  const start = ip.addedAt;
  return STEPS.map(({ step, after }, k) => {
    const done = now >= start + after;
    const previous = STEPS[k - 1];
    const running = !done && (previous === undefined || now >= start + previous.after);
    const waiting =
      running && step === "reverse_dns"
        ? ip.adopted
          ? `the reverse DNS of ${ip.address} does not return ${ip.ptr} yet`
          : `publish an A record ${ip.ptr} -> ${ip.address}; reverse DNS waits for it`
        : undefined;
    return {
      step,
      state: done ? "done" : running ? "running" : "pending",
      ...(done ? { finished_at: iso(Math.round(start + after)) } : {}),
      ...(waiting ? { detail: waiting } : {}),
    };
  });
}

function toAddress(log: Log, ip: MockIp, now = log.now): IpAddress {
  const t = tally(log).get(ip.address);
  const sent = t?.sent ?? 0;
  const steps = provisioning(ip, now);
  const ptr = ip.addedAt !== undefined && now < ip.addedAt + PTR_AFTER ? undefined : ip.ptr;
  const pause = paused.get(ip.address);
  return {
    address: ip.address,
    managed_by: ip.adopted ? "external" : "afluem",
    ...(ptr ? { ptr } : {}),
    ptr_state: ptr ? "matches" : "missing",
    state: pause ? "paused" : steps ? "provisioning" : ip.warmup ? "warming" : "active",
    ...(NODE_OF[ip.address] ? { node: NODE_OF[ip.address] } : {}),
    ...(pause
      ? { paused_at: iso(pause.at), ...(pause.reason ? { pause_reason: pause.reason } : {}) }
      : {}),
    ...(steps ? { provisioning: steps } : {}),
    ...(ip.warmup && !steps ? { warmup: ip.warmup } : {}),
    sent_24h: ip.warmup ? Math.min(sent, ip.warmup.daily_limit) : sent,
    deferred_rate_24h: sent === 0 ? 0 : (t?.deferrals ?? 0) / (sent + (t?.deferrals ?? 0)),
  };
}

/** The pools, each address with what it sent over the last 24 hours. */
export function ipPools(log: Log, now = log.now, seeded = true): IpPoolList {
  return {
    data: POOLS.map((pool) => ({
      name: pool.name,
      sources: SOURCES.filter((s) => s.pool === pool.name).map((s) => ({
        type: s.type,
        id: s.id,
        name: s.name,
      })),
      ips: (seeded ? all() : added)
        .filter((ip) => poolOf(ip) === pool.name)
        .map((ip) => toAddress(log, ip, now)),
    })),
  };
}

/** One address: its DNS, warm-up by day, what each mailbox did with its mail, and the blocklists. */
export function ipDetail(log: Log, address: string, now = log.now): IpDetail {
  const ip = all().find((x) => x.address === address);
  if (!ip) throw new ApiError(404, `No IP ${address} on this instance.`);
  const t = tally(log).get(ip.address);
  const today = log.now - (log.now % DAY);
  const warmupDays =
    ip.warmup && provisioning(ip, now) === undefined
      ? Array.from({ length: Math.min(7, ip.warmup.day) }, (_, k) => {
          const back = Math.min(7, ip.warmup?.day ?? 1) - 1 - k;
          const day = (ip.warmup?.day ?? 1) - back;
          const from = today - back * DAY;
          let sent = 0;
          for (let i = 0; i < log.size; i += 1) {
            const c = log.created[i] ?? 0;
            if (c >= from && c < from + DAY && c <= log.now && ipOf(log, i) === ip.address)
              sent += 1;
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
    ...toAddress(log, ip, now),
    ip_pool: poolOf(ip),
    helo: ip.addedAt === undefined ? "mail.example.com" : (ip.ptr ?? "mail.example.com"),
    ...(warmupDays ? { warmup_days: warmupDays } : {}),
    mailboxes: PROVIDERS.map((p, k) => {
      const [delivered = 0, deferred = 0, returned = 0] = t?.providers[k] ?? [];
      return { mailbox: { id: p.id, label: p.label }, delivered, deferred, returned };
    }).filter((r) => r.delivered + r.deferred + r.returned > 0),
    blocklists:
      (provisioning(ip, now)?.find((x) => x.step === "blocklists")?.state ?? "done") !== "done"
        ? []
        : BLOCKLISTS.map((zone) => ({
            zone,
            listed: false,
            checked_at: iso(log.now - (log.now % 900)),
          })),
  };
}

/**
 * Adds an address to a pool: the instance takes the next free address, checks the blocklists,
 * names it o<n>.mail.example.com in reverse DNS, and starts its warm-up at 50 a day.
 */
export function addIp(log: Log, name: string, now: number): IpAddress {
  const pool = POOLS.find((p) => p.name === name);
  if (!pool) throw unknownPool(name, 404);
  const taken = new Set(all().map((ip) => ip.address));
  let last = 28;
  while (taken.has(`203.0.113.${last}`)) last += 1;
  if (last > 254) throw new ApiError(409, "No free address is left in 203.0.113.0/24.");
  const ip: MockIp = {
    address: `203.0.113.${last}`,
    pool: pool.name,
    ptr: `o${IPS.length + added.length + 1}.mail.example.com`,
    share: 0,
    warmup: { day: 1, days: WARMUP.length, daily_limit: WARMUP[0] ?? 50 },
    addedAt: now,
  };
  added.push(ip);
  return toAddress(log, ip, now);
}

/** Releases an added address whose reverse DNS was not requested and adds another to its pool. */
export function replaceIp(log: Log, address: string, now: number): IpAddress {
  const k = added.findIndex((ip) => ip.address === address);
  const ip = added[k];
  if (ip?.adopted)
    throw new ApiError(409, "ips: the address was adopted; only its owner releases it");
  if (!ip) {
    if (IPS.some((x) => x.address === address))
      throw new ApiError(
        409,
        "ips: the address has reverse DNS; release it outside Afluem once its record is removed",
      );
    throw new ApiError(404, `No sending address ${address}`);
  }
  if (ip.addedAt !== undefined && now >= ip.addedAt + PTR_AFTER)
    throw new ApiError(
      409,
      "ips: the address has reverse DNS; release it outside Afluem once its record is removed",
    );
  const next = addIp(log, poolOf(ip), now);
  added.splice(k, 1);
  return next;
}

/** Elastic IPs of the Region that no pool records, as an instance with a warmed address would see them. */
const DISCOVERED: (DiscoveredIp & { ptr?: string })[] = [
  {
    address: "198.51.100.20",
    allocation_id: "eipalloc-0a1b2c3d4e5f60718",
    tagged: true,
    adoptable: true,
    ptr: "mta7.example.org",
  },
  {
    address: "198.51.100.21",
    allocation_id: "eipalloc-0b2c3d4e5f6071829",
    tagged: false,
    adoptable: false,
    reason:
      "Tag it afluem=sending to adopt it: aws ec2 create-tags --resources eipalloc-0b2c3d4e5f6071829 --tags Key=afluem,Value=sending",
  },
  {
    address: "198.51.100.23",
    allocation_id: "eipalloc-0c3d4e5f607182930",
    tagged: true,
    adoptable: false,
    network_interface_id: "eni-0f1e2d3c4b5a69788",
    reason: "It is associated with eni-0f1e2d3c4b5a69788; disassociate it to adopt it here.",
  },
];

/** The discovered addresses not adopted yet. */
export function discoveredIps(): DiscoveredIpList {
  const taken = new Set(all().map((ip) => ip.address));
  return {
    data: DISCOVERED.filter((d) => !taken.has(d.address)).map(({ ptr: _, ...d }) => d),
  };
}

/** Adopts a discovered address into a pool; it keeps its reverse DNS name. */
export function adoptIp(log: Log, name: string, allocationId: string, now: number): IpAddress {
  const pool = POOLS.find((p) => p.name === name);
  if (!pool) throw unknownPool(name, 404);
  const d = DISCOVERED.find((x) => x.allocation_id === allocationId);
  if (!d) throw new ApiError(404, "ips: no Elastic IP with that allocation ID in the Region");
  if (all().some((ip) => ip.address === d.address))
    throw new ApiError(409, "ips: a sending address already records that Elastic IP");
  if (!d.adoptable) throw new ApiError(409, d.reason ?? "ips: the Elastic IP cannot be adopted");
  const ip: MockIp = {
    address: d.address,
    pool: pool.name,
    ptr: d.ptr ?? `o${IPS.length + added.length + 1}.mail.example.com`,
    share: 0,
    warmup: { day: 1, days: WARMUP.length, daily_limit: WARMUP[0] ?? 50 },
    addedAt: now,
    adopted: true,
  };
  added.push(ip);
  return toAddress(log, ip, now);
}

const findIp = (address: string) => {
  const ip = all().find((x) => x.address === address);
  if (!ip) throw new ApiError(404, `no sending address ${address}`);
  return ip;
};

/** Creates an empty pool. */
export function createIpPool(name: string): IpPool {
  if (!/^[a-z0-9][a-z0-9-]{0,62}$/.test(name))
    throw new ApiError(
      400,
      "a pool name is lowercase letters, digits and hyphens, at most 63, starting with a letter or digit",
    );
  if (POOLS.some((p) => p.name === name))
    throw new ApiError(409, `a pool is already named ${name}`, { code: "pool_name_taken" });
  POOLS.push({ name });
  return { name, sources: [], ips: [] };
}

/** Deletes a pool with no addresses and no sources. */
export function deleteIpPool(name: string): void {
  const k = POOLS.findIndex((p) => p.name === name);
  const pool = POOLS[k];
  if (!pool) throw unknownPool(name, 404);
  if (all().some((ip) => poolOf(ip) === pool.name) || SOURCES.some((s) => s.pool === pool.name))
    throw new ApiError(
      409,
      "the pool has addresses or mail waiting in its queue, or is the default pool; move its addresses first",
      { code: "pool_not_empty" },
    );
  POOLS.splice(k, 1);
}

/** Moves an address to another pool. */
export function moveIp(log: Log, address: string, name: string, now: number): IpAddress {
  const pool = POOLS.find((p) => p.name === name);
  if (!pool) throw unknownPool(name, 422);
  const ip = findIp(address);
  moved.set(address, pool.name);
  return toAddress(log, ip, now);
}

/** Stops sending from an address; pausing again keeps when it was paused. */
export function pauseIp(
  log: Log,
  address: string,
  reason: string | undefined,
  now: number,
): IpAddress {
  const ip = findIp(address);
  paused.set(address, { at: paused.get(address)?.at ?? now, ...(reason ? { reason } : {}) });
  return toAddress(log, ip, now);
}

/** Sends from a paused address again. */
export function resumeIp(log: Log, address: string, now: number): IpAddress {
  const ip = findIp(address);
  paused.delete(address);
  return toAddress(log, ip, now);
}

/** The delivery nodes: mta-1 and mta-2 beat every 30 seconds; mta-3 stopped an hour ago. */
export function listNodes(now: number): NodeList {
  const settings = {
    batch: 50,
    messages_per_second: 50,
    sessions_per_mailbox: 0,
    sessions_per_domain: 5,
  };
  const owned = (id: string) => all().filter((ip) => NODE_OF[ip.address] === id).length;
  return {
    data: [
      { id: "mta-1", interface: "eni-0a1b2c3d4e5f60718", seen: now - (now % 30) },
      { id: "mta-2", interface: "eni-0b2c3d4e5f6071829", seen: now - (now % 30) - 12 },
      { id: "mta-3", interface: "eni-0c3d4e5f607182930", seen: now - 3600 },
    ].map((n) => ({
      id: n.id,
      live: now - n.seen < 90,
      started_at: iso(now - 6 * DAY - 3 * 3600),
      last_seen_at: iso(n.seen),
      interface: n.interface,
      settings,
      addresses: owned(n.id),
    })),
  };
}
