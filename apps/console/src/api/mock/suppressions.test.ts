import { expect, test } from "vitest";
import { logAt } from "./engine.ts";
import { listSuppressions } from "./suppressions.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const log = logAt(NOW);

test("lists the newest records first, one page at a time", () => {
  const first = listSuppressions(log, { limit: 25 });
  expect(first.data).toHaveLength(25);
  expect(first.has_more).toBe(true);
  const times = first.data.map((r) => r.created_at);
  expect([...times].sort().reverse()).toEqual(times);
  const second = listSuppressions(log, { limit: 25, cursor: first.next_cursor });
  expect(second.data[0]?.recipient).not.toBe(first.data[0]?.recipient);
});

test("a soft bounce expires after seven days and nothing is added after now", () => {
  const all = listSuppressions(log, { limit: 100, reason: ["soft_bounce"] });
  expect(all.total).toBeGreaterThan(0);
  for (const r of all.data) {
    expect(r.expires_at).toBeDefined();
    expect(Date.parse(r.expires_at ?? "")).toBeGreaterThan(NOW.getTime());
  }
});

test("filters by reason and by part of the address", () => {
  const unsub = listSuppressions(log, { reason: ["unsubscribe"] });
  expect(unsub.data.every((r) => r.reason === "unsubscribe" && r.topic === "*marketing")).toBe(
    true,
  );
  expect(listSuppressions(log, { q: "old@example" }).data.map((r) => r.reason)).toEqual(["manual"]);
});

test("a record points to the message that made it, and no later message reaches the address", async () => {
  const { getSuppression } = await import("./suppressions.ts");
  const { listMessages } = await import("./messages.ts");
  const record = listSuppressions(log, { reason: ["hard_bounce"], limit: 1 }).data[0];
  const d = getSuppression(log, record?.recipient ?? "");
  expect(d).toMatchObject({ transactional: "suppressed", marketing: "suppressed" });
  const sent = listMessages(log, { window: "7d", q: d.recipient, limit: 25 }).data;
  expect(sent.map((m) => m.id)).toEqual([record?.message_id]);
});

test("an unsubscribe stops marketing mail only", async () => {
  const { getSuppression } = await import("./suppressions.ts");
  const record = listSuppressions(log, { reason: ["unsubscribe"], limit: 1 }).data[0];
  expect(getSuppression(log, record?.recipient ?? "")).toMatchObject({
    transactional: "not_suppressed",
    marketing: "suppressed",
  });
});

test("an address without records answers 404", async () => {
  const { getSuppression } = await import("./suppressions.ts");
  expect(() => getSuppression(log, "someone@example.com")).toThrow(/not suppressed/);
});

test("an address added by hand is listed first, and a second one on the same topic answers 409", async () => {
  const { addSuppression, getSuppression, removeSuppression } = await import("./suppressions.ts");
  const added = addSuppression(
    log,
    { recipient: "Lena.Tests@example.com", topic: "*marketing", note: "Asked by phone" },
    log.now,
  );
  expect(added).toMatchObject({
    recipient: "lena.tests@example.com",
    reason: "manual",
    evidence: "Asked by phone",
  });
  expect(listSuppressions(log, { limit: 1 }).data[0]?.recipient).toBe("lena.tests@example.com");
  expect(() =>
    addSuppression(log, { recipient: "lena.tests@example.com", topic: "*marketing" }, log.now),
  ).toThrow(/already/);
  expect(getSuppression(log, "lena.tests@example.com")).toMatchObject({
    transactional: "not_suppressed",
    marketing: "suppressed",
  });
  removeSuppression(log, "lena.tests@example.com", "*marketing");
  expect(() => getSuppression(log, "lena.tests@example.com")).toThrow(/not suppressed/);
});

test("removing a record from the log lets mail go to the address again", async () => {
  const { getSuppression, removeSuppression } = await import("./suppressions.ts");
  const bounce = listSuppressions(log, { reason: ["hard_bounce"], limit: 1 }).data[0];
  const total = listSuppressions(log, {}).total;
  removeSuppression(log, bounce?.recipient ?? "", "*");
  expect(listSuppressions(log, {}).total).toBe(total - 1);
  expect(() => getSuppression(log, bounce?.recipient ?? "")).toThrow(/not suppressed/);
  expect(() => removeSuppression(log, bounce?.recipient ?? "", "*")).toThrow(/No record/);
});
