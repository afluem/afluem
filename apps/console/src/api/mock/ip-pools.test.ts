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
  expect(warming?.warmup).toEqual({ day: 9, days: 17, daily_limit: 70_000 });
  expect(warming?.sent_24h).toBeLessThanOrEqual(70_000);
});

test("an address counts the same messages Messages lists for it", async () => {
  const { ipDetail } = await import("./ip-pools.ts");
  const { listMessages } = await import("./messages.ts");
  const d = ipDetail(log, "203.0.113.25");
  const listed = listMessages(log, { window: "24h", ip: ["203.0.113.25"], limit: 1 }).total;
  expect(d.sent_24h).toBe(listed);
  expect(d.mailboxes.reduce((n, p) => n + p.delivered + p.deferred + p.returned, 0)).toBe(listed);
  expect(d.ptr_state).toBe("missing");
});

test("a warming address shows its last days with each day's limit", async () => {
  const { ipDetail } = await import("./ip-pools.ts");
  const d = ipDetail(log, "203.0.113.27");
  expect(d.warmup_days?.map((x) => x.day)).toEqual([3, 4, 5, 6, 7, 8, 9]);
  expect(d.warmup_days?.at(-1)?.daily_limit).toBe(70_000);
  for (const day of d.warmup_days ?? []) expect(day.sent).toBeLessThanOrEqual(day.daily_limit);
});

test("an address that is not on the instance answers 404", async () => {
  const { ipDetail } = await import("./ip-pools.ts");
  expect(() => ipDetail(log, "198.51.100.9")).toThrow(/No IP/);
});

test("an address added to a pool provisions, then starts its warm-up with its PTR set", async () => {
  const { addIp, ipDetail, ipPools } = await import("./ip-pools.ts");
  const at = log.now;
  const ip = addIp(log, "bulk", at);
  expect(ip).toMatchObject({
    address: "203.0.113.28",
    state: "provisioning",
    ptr_state: "missing",
  });
  expect(ip.provisioning?.map((s) => s.step)).toEqual([
    "allocate",
    "blocklists",
    "reverse_dns",
    "spf",
    "warmup",
  ]);
  expect(ip.provisioning?.map((s) => s.state)).toEqual([
    "done",
    "running",
    "pending",
    "pending",
    "pending",
  ]);
  const { spfAddresses } = await import("./ip-pools.ts");
  expect(spfAddresses(at)).not.toContain(ip.address);
  expect(spfAddresses(at + 13)).toContain(ip.address);
  expect(ipDetail(log, ip.address, at).blocklists).toEqual([]);
  const waiting = ipDetail(log, ip.address, at + 4);
  expect(waiting.blocklists).toHaveLength(3);
  expect(waiting.ptr).toBeUndefined();
  expect(waiting.provisioning?.[2]?.detail).toBe(
    `publish an A record ${waiting.helo} -> ${ip.address}; reverse DNS waits for it`,
  );
  expect(waiting.helo).toMatch(/^o\d+\.mail\.example\.com$/);
  expect(ipDetail(log, ip.address, at + 10)).toMatchObject({
    ptr: waiting.helo,
    state: "provisioning",
  });
  const ready = ipDetail(log, ip.address, at + 20);
  expect(ready).toMatchObject({
    state: "warming",
    ptr_state: "matches",
    warmup: { day: 1, daily_limit: 50 },
  });
  expect(ready.provisioning).toBeUndefined();
  expect(ready.blocklists).toHaveLength(3);
  expect(ipPools(log, at + 20).data[1]?.ips.map((x) => x.address)).toContain("203.0.113.28");
  expect(addIp(log, "transactional", at).address).toBe("203.0.113.29");
  expect(() => addIp(log, "nope", at)).toThrow(/no IP pool/);
});

test("Replace swaps an address before its reverse DNS and refuses after", async () => {
  const { addIp, ipDetail, replaceIp } = await import("./ip-pools.ts");
  const at = log.now;
  const ip = addIp(log, "transactional", at);
  const next = replaceIp(log, ip.address, at + 1);
  expect(next.address).not.toBe(ip.address);
  expect(() => ipDetail(log, ip.address, at + 1)).toThrow(/No IP/);
  expect(ipDetail(log, next.address, at + 1).ip_pool).toBe("transactional");
  expect(() => replaceIp(log, next.address, at + 20)).toThrow(/reverse DNS/);
  expect(() => replaceIp(log, "203.0.113.24", at)).toThrow(/reverse DNS/);
  expect(() => replaceIp(log, "198.51.100.9", at)).toThrow(/No sending address/);
});

test("Adopt takes a discovered address that can be adopted and refuses the rest", async () => {
  const { adoptIp, discoveredIps, ipDetail, replaceIp } = await import("./ip-pools.ts");
  const at = log.now;
  const before = discoveredIps().data;
  const ok = before.find((d) => d.adoptable);
  const blocked = before.find((d) => !d.adoptable);
  if (!ok || !blocked) throw new Error("the mock needs an adoptable and a blocked address");
  expect(() => adoptIp(log, "transactional", blocked.allocation_id, at)).toThrow(
    /Tag it|associated/,
  );
  expect(() => adoptIp(log, "nope", ok.allocation_id, at)).toThrow(/no IP pool/);
  const ip = adoptIp(log, "transactional", ok.allocation_id, at);
  expect(ip).toMatchObject({ address: ok.address, managed_by: "external", state: "provisioning" });
  expect(ipDetail(log, ok.address, at).helo).toBe("mta7.example.org");
  expect(discoveredIps().data.map((d) => d.address)).not.toContain(ok.address);
  expect(() => adoptIp(log, "transactional", ok.allocation_id, at)).toThrow(/already records/);
  expect(() => replaceIp(log, ok.address, at)).toThrow(/adopted/);
});

test("pools are created and deleted when empty; addresses move, pause and resume", async () => {
  const { createIpPool, deleteIpPool, ipDetail, ipPools, moveIp, pauseIp, resumeIp } = await import(
    "./ip-pools.ts"
  );
  const at = log.now;
  expect(() => createIpPool("Bulk Mail")).toThrow(/lowercase/);
  expect(() => createIpPool("bulk")).toThrow(/already named/);
  const spare = createIpPool("spare");
  expect(() => deleteIpPool("transactional")).toThrow(/move its addresses/);
  moveIp(log, "203.0.113.25", spare.name, at);
  expect(ipDetail(log, "203.0.113.25", at).ip_pool).toBe("spare");
  expect(() => deleteIpPool(spare.name)).toThrow(/move its addresses/);
  expect(() => moveIp(log, "203.0.113.25", "nope", at)).toThrow(/no IP pool/);
  const first = pauseIp(log, "203.0.113.25", "Listed on zen.spamhaus.org", at);
  expect(first).toMatchObject({
    state: "paused",
    pause_reason: "Listed on zen.spamhaus.org",
  });
  expect(pauseIp(log, "203.0.113.25", undefined, at + 60).paused_at).toBe(first.paused_at);
  expect(resumeIp(log, "203.0.113.25", at).state).toBe("active");
  moveIp(log, "203.0.113.25", "transactional", at);
  deleteIpPool(spare.name);
  expect(ipPools(log, at).data.map((p) => p.name)).toEqual(["transactional", "bulk"]);
  expect(() => pauseIp(log, "198.51.100.9", undefined, at)).toThrow(/no sending address/);
});
