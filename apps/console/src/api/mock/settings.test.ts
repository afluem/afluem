import { expect, test } from "vitest";
import { logAt } from "./engine.ts";
import { instanceSettings, resetMtaSts, sendingLimits, updateMtaStsSettings } from "./settings.ts";

const log = logAt(new Date("2026-11-30T14:37:12Z"));

test("the instance lists its listeners, certificate and queue", () => {
  const s = instanceSettings(log, false);
  expect(s.listeners.map((l) => [l.port, l.tls, l.auth])).toEqual([
    [25, "starttls_optional", "none"],
    [587, "starttls_required", "required"],
  ]);
  expect(s.queue.lifetime_seconds).toBe(5 * 86_400);
  expect(s.latest_version).toBeUndefined();
  expect(instanceSettings(log, true).latest_version).toBe("v0.2.0");
});

test("Microsoft 365 is backing off with the reply that asked for it", () => {
  const { providers } = sendingLimits(log);
  const m365 = providers.find((p) => p.provider.id === "microsoft_365");
  expect(m365?.backoff).toMatchObject({ messages_per_minute: 2, reply: { code: 421 } });
  expect(providers.filter((p) => p.backoff)).toHaveLength(1);
});

test("what is in use never passes its limit", () => {
  const l = sendingLimits(log);
  for (const p of l.providers) expect(p.connections_in_use).toBeLessThanOrEqual(p.connections);
  expect(l.instance.connections_in_use).toBe(
    l.providers.reduce((n, p) => n + p.connections_in_use, 0),
  );
  expect(l.sources.find((s) => s.source.id === "key_01")?.messages_per_hour).toBe(3000);
});

test("the instance keeps one SPF record with every sending address, and each domain includes it", async () => {
  const { getDomain } = await import("./domains.ts");
  const s = instanceSettings(log, false);
  expect(s.spf).toMatchObject({ host: "_spf.mail.example.com", status: "ok" });
  expect(s.spf.value).toMatch(
    /^v=spf1 ip4:203\.0\.113\.24 ip4:203\.0\.113\.25 ip4:203\.0\.113\.26 ip4:203\.0\.113\.27( ip4:\S+)* -all$/,
  );
  const spf = getDomain("dom_03", new Date(log.now * 1000)).dns_records.find(
    (r) => r.kind === "spf",
  );
  expect(spf?.expected).toBe("v=spf1 include:_spf.mail.example.com -all");
});

test("the MTA-STS mode changes the policy id and the _mta-sts record", () => {
  const before = instanceSettings(log, false).mta_sts;
  const after = updateMtaStsSettings("enforce");
  expect(after.mode).toBe("enforce");
  expect(after.id).not.toBe(before?.id);
  expect(after.records[2]?.value).toBe(`v=STSv1; id=${after.id}`);
  expect(instanceSettings(log, false).mta_sts?.mode).toBe("enforce");
  resetMtaSts();
  expect(() => updateMtaStsSettings("none" as "testing")).toThrow(/mode/);
});
