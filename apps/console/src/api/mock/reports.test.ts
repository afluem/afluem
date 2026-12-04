import { beforeEach, expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import {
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
    dimensions: ["provider"],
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
        dimensions: ["provider", "source", "ip_pool"],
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
  expect(() => updateReport("builtin-tls-by-provider", { name: "x" }, NOW)).toThrow(
    "a built-in report does not change",
  );
  deleteReport(r.id);
  expect(listReports().data).toHaveLength(6);
});
