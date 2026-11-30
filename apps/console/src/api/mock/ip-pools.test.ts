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
