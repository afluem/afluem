import { describe, expect, test } from "vitest";
import { STATS_WINDOWS } from "../types.ts";
import { deliveryStats, replyStats, WINDOWS } from "./delivery.ts";
import { sourceStats } from "./messages.ts";
import { apportion } from "./random.ts";

const NOW = new Date("2026-11-30T14:37:12Z");

describe("deliveryStats", () => {
  test.each(STATS_WINDOWS)("%s: buckets cover the window and add up to the totals", (window) => {
    const stats = deliveryStats(window, NOW);
    const { seconds, bucket } = WINDOWS[window];
    expect(stats.bucket_seconds).toBe(bucket);
    expect(stats.buckets).toHaveLength(seconds / bucket);
    expect(Date.parse(stats.to) - Date.parse(stats.from)).toBe(seconds * 1000);
    expect(stats.buckets[0]?.start).toBe(stats.from);
    expect(Date.parse(stats.to)).toBeGreaterThan(NOW.getTime());
    const sum = (k: "delivered" | "deferred" | "returned") =>
      stats.buckets.reduce((n, b) => n + b[k], 0);
    expect(stats.totals.delivered).toBe(sum("delivered"));
    expect(stats.totals.deferred).toBe(sum("deferred"));
    expect(stats.totals.returned).toBe(sum("returned"));
    expect(stats.totals.sent).toBe(
      stats.totals.delivered + stats.totals.deferred + stats.totals.returned,
    );
    expect(stats.previous.sent).toBeGreaterThan(0);
  });

  test("gives the same answer for the same time", () => {
    expect(deliveryStats("24h", NOW)).toEqual(deliveryStats("24h", new Date(NOW)));
  });
});

test("sources add up to the totals of the window, the most messages first", () => {
  const { totals } = deliveryStats("24h", NOW);
  const { data } = sourceStats("24h", NOW);
  for (const k of ["sent", "delivered", "deferred", "returned"] as const) {
    expect(data.reduce((n, s) => n + s[k], 0)).toBe(totals[k]);
  }
  expect(data.map((s) => s.sent)).toEqual([...data.map((s) => s.sent)].sort((a, b) => b - a));
  expect(sourceStats("24h", NOW, 2).data).toHaveLength(2);
});

test("replies count one 250 per delivered message and a category for every failure", () => {
  const { totals } = deliveryStats("7d", NOW);
  const { data } = replyStats("7d", NOW);
  expect(data.find((r) => r.code === 250)?.count).toBe(totals.delivered);
  const returned = data.filter((r) => r.code >= 500).reduce((n, r) => n + r.count, 0);
  expect(returned).toBe(totals.returned);
  for (const reply of data) expect(reply.code < 400 || reply.category !== undefined).toBe(true);
  expect(replyStats("7d", NOW, 3).data).toHaveLength(3);
});

test("apportion splits a total exactly in proportion", () => {
  expect(apportion(10, [1, 1, 1])).toEqual([4, 3, 3]);
  expect(apportion(0, [1, 2])).toEqual([0, 0]);
  expect(apportion(7, [0, 0])).toEqual([0, 0]);
  expect(apportion(101, [62, 11, 9, 8, 7, 3]).reduce((a, b) => a + b, 0)).toBe(101);
});
