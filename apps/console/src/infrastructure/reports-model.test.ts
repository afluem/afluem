import { expect, test } from "vitest";
import type { ReportQuery, ReportResult, ReportRow, SavedReport } from "../api/index.ts";
import { CATALOG } from "../api/mock/reports.ts";
import {
  addFilter,
  cellText,
  changeDataset,
  granularitiesOf,
  heroValue,
  removeFilter,
  reportChart,
  reportColumns,
  reportLine,
  sameDefinition,
  setDimension,
  toggleMetric,
  totalChange,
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

test("typed filter values split at commas and spaces, without repeats", () => {
  const def: ReportQuery = {
    dataset: "deliveries",
    metrics: ["sent"],
    filters: { provider: ["gmail"] },
  };
  expect(addFilter(def, "provider", "yahoo, gmail  outlook").filters).toEqual({
    provider: ["gmail", "yahoo", "outlook"],
  });
  expect(addFilter(def, "source", " , ")).toBe(def);
});

const row = (time: string, key: string, sent: number, previous?: number): ReportRow => ({
  time,
  dimensions: key
    ? { provider: { key, label: key.toUpperCase() } }
    : ({} as ReportRow["dimensions"]),
  other: key === "",
  values: { sent },
  ...(previous === undefined ? {} : { previous: { sent: previous } }),
});

test("over time, one line per value of the first dimension, largest first, other left out", () => {
  const result: ReportResult = {
    start: "2026-11-28T00:00:00Z",
    end: "2026-11-30T00:00:00Z",
    granularity: "day",
    totals: {},
    rows: [
      row("2026-11-28T00:00:00Z", "gmail", 5),
      row("2026-11-28T00:00:00Z", "yahoo", 9),
      row("2026-11-28T00:00:00Z", "", 50),
      row("2026-11-29T00:00:00Z", "yahoo", 8),
    ],
  };
  const chart = reportChart(
    { dataset: "deliveries", metrics: ["sent"], dimensions: ["provider"] },
    result,
    "sent",
  );
  expect(chart).toEqual({
    kind: "time",
    metric: "sent",
    buckets: ["2026-11-28T00:00:00Z", "2026-11-29T00:00:00Z"],
    series: [
      { id: "yahoo", label: "YAHOO", tone: "airmail", values: [9, 8] },
      { id: "gmail", label: "GMAIL", tone: "ok", values: [5, null] },
    ],
  });
});

test("one line has the period before; without time, bars by value; with neither, no chart", () => {
  const time: ReportResult = {
    start: "2026-11-28T00:00:00Z",
    end: "2026-11-29T00:00:00Z",
    granularity: "day",
    totals: {},
    previous_totals: {},
    rows: [
      {
        time: "2026-11-28T00:00:00Z",
        dimensions: {},
        other: false,
        values: { sent: 4 },
        previous: { sent: 3 },
      },
    ],
  };
  const def: ReportQuery = { dataset: "deliveries", metrics: ["sent"] };
  expect(reportChart(def, time, "sent")?.series.map((s) => [s.id, s.values])).toEqual([
    ["total", [4]],
    ["previous", [3]],
  ]);
  const flat: ReportResult = {
    start: "",
    end: "",
    totals: {},
    rows: [row("", "gmail", 5), row("", "", 2)],
  };
  expect(reportChart({ ...def, dimensions: ["provider"] }, flat, "sent")).toMatchObject({
    kind: "bar",
    bars: [
      { label: "GMAIL", values: [5] },
      { label: "Other", values: [2] },
    ],
  });
  expect(reportChart(def, flat, "sent")).toBeNull();
});

test("the hero splits a rate from its unit and counts a count", () => {
  const ds = dataset("deliveries");
  expect(heroValue(ds, { delivered_rate: 0.9951 }, "delivered_rate")).toEqual({
    value: "99.5",
    unit: "%",
  });
  expect(heroValue(ds, { sent: 97670 }, "sent")).toEqual({ value: "97,670" });
  expect(heroValue(ds, {}, "sent")).toEqual({ value: "-" });
});

test("a rate changes in points and a count in percent", () => {
  const ds = dataset("deliveries");
  expect(
    totalChange(ds, { delivered_rate: 0.995 }, { delivered_rate: 0.994 }, "delivered_rate")?.unit,
  ).toBe("pt");
  expect(totalChange(ds, { sent: 110 }, { sent: 100 }, "sent")).toEqual({ value: 10, unit: "%" });
  expect(totalChange(ds, { sent: 110 }, undefined, "sent")).toBeNull();
});

test("a report line says what it shows and who changed it", () => {
  const r = {
    id: "rep_01",
    name: "Gmail week",
    description: "Gmail by day.",
    definition: { dataset: "deliveries", metrics: ["sent"] },
    shared: true,
    builtin: false,
    editable: true,
    author: "Ana Souza",
    updated_at: "2026-12-01T10:00:00Z",
  } as SavedReport;
  expect(reportLine(r)).toBe("Gmail by day. Ana Souza, changed 2026-12-01");
  expect(reportLine({ ...r, author: undefined, updated_at: undefined })).toBe("Gmail by day");
});

test("bars carry only the current period, so the period before is not stacked on them", () => {
  const flat: ReportResult = {
    start: "",
    end: "",
    totals: {},
    previous_totals: {},
    rows: [{ ...row("", "gmail", 5), previous: { sent: 4 } }],
  };
  const chart = reportChart(
    { dataset: "deliveries", metrics: ["sent"], dimensions: ["provider"] },
    flat,
    "sent",
  );
  expect(chart).toMatchObject({ kind: "bar", bars: [{ values: [5] }] });
  expect(chart?.series.map((s) => [s.id, s.tone])).toEqual([["now", "neutral"]]);
});
