import { expect, test } from "vitest";
import { logAt } from "./engine.ts";
import { ipPools } from "./ip-pools.ts";

const log = logAt(new Date("2026-11-30T14:37:12Z"));

test("each pool lists its addresses and the sources that send through it", () => {
  const { data } = ipPools(log);
  expect(data.map((p) => p.name)).toEqual(["transactional", "bulk"]);
  expect(data[0]?.sources.map((s) => s.name)).toContain("prod-billing");
  const missing = data.flatMap((p) => p.ips).filter((ip) => ip.ptr_state === "missing");
  expect(missing.map((ip) => ip.address)).toEqual(["203.0.113.25"]);
});

test("a warming address never sends more than its daily limit", () => {
  const warming = ipPools(log)
    .data.flatMap((p) => p.ips)
    .find((ip) => ip.state === "warming");
  expect(warming?.warmup).toEqual({ day: 9, days: 30, daily_limit: 2000 });
  expect(warming?.sent_24h).toBeLessThanOrEqual(2000);
});

test("an address counts the same messages Messages lists for it", async () => {
  const { ipDetail } = await import("./ip-pools.ts");
  const { listMessages } = await import("./messages.ts");
  const d = ipDetail(log, "203.0.113.25");
  const listed = listMessages(log, { window: "24h", ip: ["203.0.113.25"], limit: 1 }).total;
  expect(d.sent_24h).toBe(listed);
  expect(d.providers.reduce((n, p) => n + p.delivered + p.deferred + p.returned, 0)).toBe(listed);
  expect(d.ptr_state).toBe("missing");
});

test("a warming address shows its last days with each day's limit", async () => {
  const { ipDetail } = await import("./ip-pools.ts");
  const d = ipDetail(log, "203.0.113.27");
  expect(d.warmup_days?.map((x) => x.day)).toEqual([3, 4, 5, 6, 7, 8, 9]);
  expect(d.warmup_days?.at(-1)?.daily_limit).toBe(2000);
  for (const day of d.warmup_days ?? []) expect(day.sent).toBeLessThanOrEqual(day.daily_limit);
});

test("an address that is not on the instance answers 404", async () => {
  const { ipDetail } = await import("./ip-pools.ts");
  expect(() => ipDetail(log, "198.51.100.9")).toThrow(/No IP/);
});

test("an address added to a pool starts its warm-up with no PTR", async () => {
  const { addIp, ipDetail, ipPools } = await import("./ip-pools.ts");
  expect(addIp(log, "pool_02", "203.0.113.28")).toMatchObject({
    state: "warming",
    ptr_state: "missing",
    sent_24h: 0,
  });
  expect(ipPools(log).data[1]?.ips.map((ip) => ip.address)).toContain("203.0.113.28");
  expect(ipDetail(log, "203.0.113.28").warmup_days).toEqual([
    expect.objectContaining({ day: 1, daily_limit: 50, sent: 0 }),
  ]);
  expect(() => addIp(log, "pool_02", "203.0.113.28")).toThrow(/already/);
  expect(() => addIp(log, "pool_02", "203.0.113.300")).toThrow(/IPv4/);
});
