import { expect, test } from "vitest";
import type { IpAddress, IpDetail, IpPool } from "../api/index.ts";
import { deletable, ipLine, ipsSummary, warmupEnds } from "./ips-model.ts";

const ip = (over: Partial<IpAddress>): IpAddress => ({
  address: "203.0.113.24",
  ptr: "mail1.example.com",
  ptr_state: "matches",
  state: "active",
  sent_24h: 4466,
  deferred_rate_24h: 0.079,
  ...over,
});

const pool = (name: string, ips: IpAddress[], sources = 0): IpPool => ({
  id: name,
  name,
  ips,
  sources: Array.from({ length: sources }, (_, k) => ({
    type: "api_key",
    id: `k${k}`,
    name: `key-${k}`,
  })) as IpPool["sources"],
});

test("an active address says its PTR, what it sent and what was deferred", () => {
  expect(ipLine(ip({}))).toBe("mail1.example.com, 4,466 sent, 24h, 7.9% deferred");
});

test("an address that sent nothing gives no deferred rate", () => {
  expect(ipLine(ip({ sent_24h: 0, deferred_rate_24h: 0 }))).toBe("mail1.example.com, 0 sent, 24h");
});

test("a warming address says its day and today's limit", () => {
  expect(ipLine(ip({ state: "warming", warmup: { day: 9, days: 17, daily_limit: 900 } }))).toBe(
    "mail1.example.com, day 9 of 17, 4,466 of 900 today",
  );
});

test("a paused address says since when and why", () => {
  expect(
    ipLine(
      ip({ state: "paused", paused: { at: "2026-12-04T17:04:00Z", reason: "Gmail deferrals" } }),
    ),
  ).toBe("mail1.example.com, paused 12-04 17:04 UTC, Gmail deferrals");
});

test("a provisioning address names the step it waits on", () => {
  expect(
    ipLine(
      ip({
        state: "provisioning",
        ptr: undefined,
        ptr_state: "missing",
        provisioning: [
          { step: "allocate", state: "done" },
          { step: "blocklists", state: "done" },
          { step: "reverse_dns", state: "running" },
          { step: "spf", state: "pending" },
        ],
      }),
    ),
  ).toBe("Provisioning, step 3 of 4: set reverse DNS");
});

test("the summary counts addresses that need a fix, not those still provisioning", () => {
  const pools = [
    pool("transactional", [ip({}), ip({ address: "b", ptr_state: "missing", ptr: undefined })]),
    pool("bulk", [ip({ address: "c", state: "provisioning", ptr_state: "missing" })]),
  ];
  expect(ipsSummary(pools)).toBe("3 IPs in 2 pools, 1 needs a fix");
  expect(ipsSummary([pool("default", [ip({})])])).toBe("1 IP in 1 pool");
});

test("only an empty pool with no source, not the default, can be deleted", () => {
  expect(deletable(pool("spare", []))).toBe(true);
  expect(deletable(pool("default", []))).toBe(false);
  expect(deletable(pool("spare", [], 1))).toBe(false);
  expect(deletable(pool("spare", [ip({})]))).toBe(false);
});

test("the warm-up ends the days left after the newest day on record", () => {
  const d = {
    ...ip({ warmup: { day: 9, days: 17, daily_limit: 900 } }),
    warmup_days: [{ day: 9, date: "2026-12-04", daily_limit: 900, sent: 10 }],
  } as IpDetail;
  expect(warmupEnds(d)).toBe("2026-12-12");
  expect(warmupEnds({ ...d, warmup_days: undefined })).toBeUndefined();
});
