import { expect, test } from "vitest";
import { deliveryStats } from "./delivery.ts";
import { listMessages, messageLog } from "./messages.ts";

const NOW = new Date("2026-11-30T14:37:12Z");

test("the log holds every message of the window, newest first, inside the window", () => {
  const stats = deliveryStats("24h", NOW);
  const log = messageLog("24h", NOW);
  expect(log).toHaveLength(stats.totals.sent);
  for (const status of ["delivered", "deferred", "returned"] as const) {
    expect(log.filter((m) => m.status === status)).toHaveLength(stats.totals[status]);
  }
  expect(new Set(log.map((m) => m.id)).size).toBe(log.length);
  const times = log.map((m) => Date.parse(m.created_at));
  expect(times).toEqual([...times].sort((a, b) => b - a));
  expect(Math.min(...times)).toBeGreaterThanOrEqual(Date.parse(stats.from));
  expect(Math.max(...times)).toBeLessThanOrEqual(NOW.getTime());
});

test("every finished attempt has a reply of its kind", () => {
  for (const m of messageLog("1h", NOW)) {
    if (m.attempts === 0) {
      expect(m.status).toBe("deferred");
      expect(m.last_reply).toBeUndefined();
      continue;
    }
    const code = m.last_reply?.code ?? 0;
    expect(
      m.status === "delivered"
        ? code < 300
        : m.status === "deferred"
          ? code >= 400 && code < 500
          : code >= 500,
    ).toBe(true);
  }
});

test("pages follow the cursor without gaps or repeats", () => {
  const query = { window: "1h" as const, status: ["delivered" as const], limit: 40 };
  const first = listMessages(query, NOW);
  expect(first.data).toHaveLength(40);
  expect(first.has_more).toBe(true);
  const second = listMessages({ ...query, cursor: first.next_cursor }, NOW);
  const all = listMessages({ ...query, limit: 80 }, NOW);
  expect([...first.data, ...second.data].map((m) => m.id)).toEqual(all.data.map((m) => m.id));
  expect(first.total).toBe(deliveryStats("1h", NOW).totals.delivered);
});

test("search, source and sort narrow and order the list", () => {
  const { data, total } = listMessages(
    { window: "24h", q: "INVOICE", source: ["key_01"], limit: 100 },
    NOW,
  );
  expect(total).toBeGreaterThan(0);
  expect(
    data.every((m) => m.subject.toLowerCase().includes("invoice") && m.source.id === "key_01"),
  ).toBe(true);
  const oldest = listMessages({ window: "24h", sort: "created_at", limit: 1 }, NOW).data[0];
  expect(oldest?.id).toBe(messageLog("24h", NOW).at(-1)?.id);
  expect(listMessages({ window: "24h", q: "zzzz" }, NOW)).toMatchObject({
    data: [],
    total: 0,
    has_more: false,
  });
});
