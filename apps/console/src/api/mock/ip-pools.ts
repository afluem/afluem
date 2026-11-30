import type { IpAddress, IpPoolList } from "../types.ts";
import { SOURCES } from "./catalog.ts";
import type { Log } from "./engine.ts";
import { metricsReport } from "./stats.ts";

interface MockIp {
  address: string;
  ptr?: string;
  share: number;
  deferFactor: number;
  warmup?: { day: number; days: number; daily_limit: number };
}

const POOLS: { id: string; name: string; ips: MockIp[] }[] = [
  {
    id: "pool_01",
    name: "transactional",
    ips: [
      { address: "203.0.113.24", ptr: "mail1.example.com", share: 0.45, deferFactor: 0.8 },
      { address: "203.0.113.25", share: 0.55, deferFactor: 1.6 },
    ],
  },
  {
    id: "pool_02",
    name: "bulk",
    ips: [
      { address: "203.0.113.26", ptr: "mail2.example.com", share: 0.85, deferFactor: 1 },
      {
        address: "203.0.113.27",
        ptr: "mail3.example.com",
        share: 0.15,
        deferFactor: 1.2,
        warmup: { day: 9, days: 30, daily_limit: 2000 },
      },
    ],
  },
];

/** The pools, with each address's share of its pool's mail over the last 24 hours. */
export function ipPools(log: Log): IpPoolList {
  return {
    data: POOLS.map((pool) => {
      const report = metricsReport(log, {
        window: "24h",
        metrics: ["sent", "deferral_attempts"],
        ip_pool: [pool.name],
      });
      const sent = report.totals.sent ?? 0;
      const rate =
        sent === 0
          ? 0
          : (report.totals.deferral_attempts ?? 0) /
            (sent + (report.totals.deferral_attempts ?? 0));
      return {
        id: pool.id,
        name: pool.name,
        sources: SOURCES.filter((s) => s.pool === pool.name).map((s) => ({
          type: s.type,
          id: s.id,
          name: s.name,
        })),
        ips: pool.ips.map((ip): IpAddress => {
          const n = Math.round(sent * ip.share);
          return {
            address: ip.address,
            ...(ip.ptr ? { ptr: ip.ptr } : {}),
            ptr_state: ip.ptr ? "matches" : "missing",
            state: ip.warmup ? "warming" : "active",
            ...(ip.warmup ? { warmup: ip.warmup } : {}),
            sent_24h: ip.warmup ? Math.min(n, ip.warmup.daily_limit) : n,
            deferred_rate_24h: Math.min(1, rate * ip.deferFactor),
          };
        }),
      };
    }),
  };
}
