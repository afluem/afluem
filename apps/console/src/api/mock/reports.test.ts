import { beforeEach, expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { logAt, select } from "./engine.ts";
import {
  checkDefinition,
  createReport,
  deleteReport,
  listReports,
  queryReport,
  resetSavedReports,
  updateReport,
} from "./reports.ts";

const NOW = Date.parse("2026-11-30T14:37:12Z") / 1000;

beforeEach(() => resetSavedReports());

test("a definition answers the same rows every time, the past limit summed into other", () => {
  const q = {
    dataset: "deliveries",
    metrics: ["sent"],
    dimensions: ["mailbox"],
    window: "7d" as const,
    limit: 2,
  };
  const a = queryReport(q, NOW, false);
  expect(a).toEqual(queryReport(q, NOW, false));
  expect(a.rows.map((r) => r.other)).toEqual([false, false, true]);
  expect(a.totals.sent).toBe(a.rows.reduce((n, r) => n + (r.values.sent ?? 0), 0));
  expect(queryReport(q, NOW, true).rows).toEqual([]);
});

test("the server's checks: metrics, dimensions, granularity", () => {
  expect(() =>
    queryReport({ dataset: "deliveries", metrics: ["opens"], window: "7d" }, NOW, false),
  ).toThrow(ApiError);
  expect(() =>
    queryReport(
      { dataset: "dmarc", metrics: ["messages"], granularity: "hour", window: "7d" },
      NOW,
      false,
    ),
  ).toThrow("dataset dmarc counts by day");
  expect(() =>
    queryReport(
      {
        dataset: "deliveries",
        metrics: ["sent"],
        dimensions: ["mailbox", "source", "ip_pool"],
        window: "7d",
      },
      NOW,
      false,
    ),
  ).toThrow(ApiError);
});

test("saved reports: built-ins first and read-only, the rest by name", () => {
  const r = createReport(
    { name: "Bounces", definition: { dataset: "deliveries", metrics: ["returned"], window: "7d" } },
    NOW,
  );
  expect(
    listReports()
      .data.map((x) => x.name)
      .slice(5),
  ).toEqual(["Bounces", "Gmail week"]);
  expect(updateReport(r.id, { shared: true }, NOW).shared).toBe(true);
  expect(() => updateReport("00000000-0000-7000-8000-000000000004", { name: "x" }, NOW)).toThrow(
    "a built-in report does not change",
  );
  deleteReport(r.id);
  expect(listReports().data).toHaveLength(6);
});

test("deliveries count the messages of the log, as the metric pages do", () => {
  const log = logAt(new Date(NOW * 1000));
  const q = {
    dataset: "deliveries",
    metrics: ["sent", "delivered"],
    dimensions: ["mailbox"],
    window: "24h" as const,
  };
  const r = queryReport(q, NOW, false, log);
  const start = Date.parse(r.start) / 1000;
  const end = Date.parse(r.end) / 1000;
  expect(r.totals.sent).toBe(select(log, start, end).length);
  expect(r.rows.reduce((n, row) => n + (row.values.sent ?? 0), 0)).toBe(r.totals.sent);
  const gmail = r.rows.find((row) => row.dimensions.mailbox?.key === "gmail");
  expect(gmail?.values.sent).toBe(select(log, start, end, { mailbox: ["gmail"] }).length);
  const filtered = queryReport({ ...q, filters: { mailbox: ["gmail"] } }, NOW, false, log);
  expect(filtered.rows.map((row) => row.dimensions.mailbox?.key)).toEqual(["gmail"]);
  const daily = queryReport(
    { ...q, dimensions: [], granularity: "day", window: "7d" },
    NOW,
    false,
    log,
  );
  expect(daily.rows.reduce((n, row) => n + (row.values.sent ?? 0), 0)).toBe(daily.totals.sent);
});

test("the requests dataset splits by source and counts by 5 minutes", () => {
  const res = queryReport(
    {
      dataset: "requests",
      metrics: ["requests", "success_rate"],
      dimensions: ["request_source"],
      window: "24h",
    },
    Date.parse("2026-11-30T14:37:12Z"),
    false,
  );
  expect(res.rows.map((r) => r.dimensions.request_source?.key)).toEqual(
    expect.arrayContaining(["api_key", "smtp", "console", "mcp"]),
  );
  expect(
    checkDefinition({ dataset: "requests", metrics: ["requests"], granularity: "5m", window: "1h" })
      .name,
  ).toBe("requests");
});
