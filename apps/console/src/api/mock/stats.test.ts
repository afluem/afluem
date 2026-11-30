import { describe, expect, test } from "vitest";
import { DEFERRED, logAt } from "./engine.ts";
import { listMessages } from "./messages.ts";
import { deliveryStats, metricsReport, queueSnapshot, replyStats, sourceStats } from "./stats.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const log = logAt(NOW);

describe("the log", () => {
  test("is the same for the same minute and holds nothing after now", () => {
    expect(logAt(new Date(NOW.getTime() + 20_000))).toBe(log);
    const latest = log.created.reduce((a, b) => Math.max(a, b), 0);
    expect(latest).toBeLessThanOrEqual(log.now);
    expect(log.size).toBeGreaterThan(100_000);
  });

  test("is empty for the empty scenario", () => {
    expect(logAt(NOW, true).size).toBe(0);
  });
});

describe("every view counts the same messages", () => {
  test("the Overview, the metrics and the message list agree on 24 hours", () => {
    const overview = deliveryStats(log, "24h");
    const metrics = metricsReport(log, {
      window: "24h",
      metrics: ["sent", "delivered", "deferred", "returned"],
    });
    expect(metrics.totals).toEqual({
      sent: overview.totals.sent,
      delivered: overview.totals.delivered,
      deferred: overview.totals.deferred,
      returned: overview.totals.returned,
    });
    expect(listMessages(log, { window: "24h", status: ["returned"] }).total).toBe(
      overview.totals.returned,
    );
    const sources = sourceStats(log, "24h").data.reduce((n, s) => n + s.sent, 0);
    expect(sources).toBe(overview.totals.sent);
  });

  test("the buckets of a time series add up to the totals, the partial one last", () => {
    const report = metricsReport(log, {
      window: "24h",
      metrics: ["sent"],
      compare: "previous_period",
    });
    expect(report.resolution_seconds).toBe(3600);
    expect(report.rows).toHaveLength(24);
    expect(report.rows.reduce((n, r) => n + (r.values.sent ?? 0), 0)).toBe(report.totals.sent);
    expect(report.rows.at(-1)?.complete).toBe(false);
    expect(report.rows.at(-2)?.complete).toBe(true);
    expect(report.previous?.sent).toBeGreaterThan(0);
  });

  test("a breakdown sums to the totals with the rest in other", () => {
    const report = metricsReport(log, {
      window: "7d",
      metrics: ["sent", "returned"],
      group_by: "provider",
      limit: 3,
      trend_points: 6,
    });
    const rows = report.rows.reduce((n, r) => n + (r.values.sent ?? 0), 0);
    expect(rows + (report.other?.sent ?? 0)).toBe(report.totals.sent);
    expect(report.rows).toHaveLength(3);
    expect(report.rows[0]?.trend).toHaveLength(6);
    expect(report.rows.map((r) => r.values.sent)).toEqual(
      [...report.rows.map((r) => r.values.sent)].sort((a, b) => (b ?? 0) - (a ?? 0)),
    );
  });

  test("filters narrow every view the same way", () => {
    const filters = { provider: ["microsoft_365"], ip_pool: ["bulk"] };
    const metrics = metricsReport(log, { window: "24h", metrics: ["sent"], ...filters });
    expect(listMessages(log, { window: "24h", ...filters }).total).toBe(metrics.totals.sent);
    const page = listMessages(log, { window: "24h", ...filters, limit: 5 });
    expect(page.data.every((m) => m.provider.id === "microsoft_365" && m.ip_pool === "bulk")).toBe(
      true,
    );
  });
});

test("rates are shares of sent and null without mail", () => {
  const report = metricsReport(log, {
    window: "24h",
    metrics: ["sent", "delivered", "delivered_rate", "tls_rate"],
  });
  expect(report.totals.delivered_rate).toBeCloseTo(
    (report.totals.delivered ?? 0) / (report.totals.sent ?? 1),
  );
  const empty = metricsReport(logAt(NOW, true), { window: "24h", metrics: ["delivered_rate"] });
  expect(empty.totals.delivered_rate).toBeNull();
});

test("the queue is the deferred messages now, by provider and age", () => {
  const queue = queueSnapshot(log);
  let deferred = 0;
  for (let i = 0; i < log.size; i += 1) if (log.status[i] === DEFERRED) deferred += 1;
  expect(queue.total).toBe(deferred);
  expect(queue.providers.reduce((n, p) => n + p.total, 0)).toBe(deferred);
  expect(queue.providers[0]?.provider.id).toBe("microsoft_365");
  for (const row of queue.providers) expect(row.counts.reduce((a, b) => a + b, 0)).toBe(row.total);
  expect(queue.never_attempted + queue.retrying).toBe(queue.total);
});

test("replies split into deferred and returned, with samples and the deferrals first", () => {
  const deferred = replyStats(log, { window: "24h", class: "deferred", samples: 1 });
  expect(deferred.data.every((r) => r.code >= 400 && r.code < 500)).toBe(true);
  expect(deferred.data[0]?.top_provider?.id).toBe("microsoft_365");
  expect(deferred.data[0]?.samples?.[0]?.text).toContain("4.7.28");
  const returned = replyStats(log, { window: "7d", class: "returned" });
  expect(returned.data.every((r) => r.code >= 500)).toBe(true);
  const auth = returned.data.find((r) => r.enhanced_code === "5.7.26");
  expect(auth?.deferred_first).toBeGreaterThan(0);
  expect(auth?.deferred_first).toBeLessThan(auth?.count ?? 0);
  const expired = returned.data.find((r) => r.enhanced_code === "5.4.7");
  expect(expired?.deferred_first).toBe(expired?.count);
  expect(returned.data.find((r) => r.enhanced_code === "5.1.1")?.deferred_first).toBe(0);
  const total = metricsReport(log, { window: "7d", metrics: ["returned"] }).totals.returned;
  expect(returned.data.reduce((n, r) => n + r.count, 0)).toBe(total);
});

test("a deferred message says when it is tried again, after now", () => {
  const { data } = listMessages(log, { window: "24h", status: ["deferred"], limit: 50 });
  expect(data.length).toBeGreaterThan(0);
  for (const m of data)
    expect(Date.parse(m.next_attempt_at ?? "")).toBeGreaterThan(Date.parse("2026-11-30T14:37:12Z"));
  const delivered = listMessages(log, { window: "24h", status: ["delivered"], limit: 5 }).data;
  expect(delivered.every((m) => m.next_attempt_at === undefined)).toBe(true);
});
