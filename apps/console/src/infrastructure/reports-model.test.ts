import { expect, test } from "vitest";
import type { ReportQuery, ReportResult } from "../api/index.ts";
import { CATALOG } from "../api/mock/reports.ts";
import {
  cellText,
  changeDataset,
  granularitiesOf,
  removeFilter,
  reportColumns,
  sameDefinition,
  setDimension,
  toggleMetric,
} from "./reports-model.ts";

const dataset = (name: string) => {
  const ds = CATALOG.data.find((d) => d.name === name);
  if (!ds) throw new Error(name);
  return ds;
};

test("a dataset keeps what it also has and counts no finer than it can", () => {
  const next = changeDataset(
    {
      dataset: "deliveries",
      metrics: ["sent", "delivered_rate"],
      dimensions: ["provider", "sending_domain"],
      filters: { provider: ["gmail"], source: ["key_1"] },
      granularity: "5m",
      window: "7d",
      sort: { metric: "delivered_rate", order: "desc" },
    },
    dataset("replies"),
  );
  expect(next).toEqual({
    dataset: "replies",
    metrics: ["attempts"],
    dimensions: ["provider", "sending_domain"],
    filters: { provider: ["gmail"] },
    granularity: "5m",
    window: "7d",
  });
  expect(
    changeDataset(
      { dataset: "deliveries", metrics: ["sent"], granularity: "hour" },
      dataset("dmarc"),
    ).granularity,
  ).toBe("day");
  expect(granularitiesOf("ips").map((g) => g.value)).toEqual(["hour", "day", "week", "month"]);
});

test("metrics keep at least one; dimensions at most two, without repeats", () => {
  const def: ReportQuery = {
    dataset: "deliveries",
    metrics: ["sent"],
    sort: { metric: "sent", order: "desc" },
  };
  expect(toggleMetric(def, "sent", false)).toBe(def);
  expect(toggleMetric(def, "delivered", true).metrics).toEqual(["sent", "delivered"]);
  expect(toggleMetric({ ...def, metrics: ["sent", "delivered"] }, "sent", false)).toEqual({
    dataset: "deliveries",
    metrics: ["delivered"],
  });
  const two = setDimension(setDimension(def, 0, "provider"), 1, "source");
  expect(two.dimensions).toEqual(["provider", "source"]);
  expect(setDimension(two, 1, "provider").dimensions).toEqual(["provider"]);
  expect(setDimension(two, 0, "").dimensions).toEqual(["source"]);
});

test("a filter goes, and defaults spelled or left out are the same definition", () => {
  const def = { dataset: "deliveries", metrics: ["sent"], filters: { provider: ["gmail"] } };
  expect(removeFilter(def, "provider")).toEqual({ dataset: "deliveries", metrics: ["sent"] });
  expect(sameDefinition(def, { ...def, compare: "none", limit: 100, dimensions: [] })).toBe(true);
  expect(sameDefinition(def, { ...def, filters: { provider: ["yahoo"] } })).toBe(false);
});

test("columns and cells follow the definition and each metric's unit", () => {
  const def = {
    dataset: "deliveries",
    metrics: ["sent", "delivered_rate", "latency_p95"],
    dimensions: ["provider"],
  };
  const result: ReportResult = {
    start: "2026-11-23T00:00:00Z",
    end: "2026-11-30T00:00:00Z",
    granularity: "day",
    totals: {},
    previous_totals: {},
    rows: [
      {
        time: "2026-11-29T00:00:00Z",
        dimensions: { provider: { key: "gmail", label: "Gmail" } },
        other: false,
        values: { sent: 1200, delivered_rate: 0.9812, latency_p95: 4.25 },
        previous: { sent: 1000 },
      },
      { time: "2026-11-29T00:00:00Z", dimensions: {}, other: true, values: { sent: 7 } },
    ],
  };
  const cols = reportColumns(def, dataset("deliveries"), result);
  expect(cols.map((c) => c.header)).toEqual([
    "Time, UTC",
    "Provider",
    "Sent",
    "Delivered rate",
    "Latency p95",
    "Sent, before",
    "Delivered rate, before",
    "Latency p95, before",
  ]);
  const [gmail, other] = result.rows;
  if (!gmail || !other) throw new Error("rows");
  expect(cols.map((c) => cellText(c, gmail, "day"))).toEqual([
    "2026-11-29",
    "Gmail",
    "1,200",
    "98.1%",
    "4.3 s",
    "1,000",
    "-",
    "-",
  ]);
  const provider = cols[1];
  if (!provider) throw new Error("columns");
  expect(cellText(provider, other)).toBe("Other");
});
