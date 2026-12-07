import { expect, test } from "vitest";
import type { ReportQuery, ReportResult, ReportRow, SavedReport } from "../api/index.ts";
import { CATALOG } from "../api/mock/reports.ts";
import {
  cellChange,
  cellText,
  changeDataset,
  granularitiesOf,
  heroValue,
  rankedRows,
  removeFilter,
  reportChart,
  reportColumns,
  reportLine,
  reportPickable,
  sameDefinition,
  setDimensions,
  setFilter,
  setMetrics,
  setRange,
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
      dimensions: ["mailbox", "sending_domain"],
      filters: { mailbox: ["gmail"], source: ["key_1"] },
      granularity: "5m",
      window: "7d",
      sort: { metric: "delivered_rate", order: "desc" },
    },
    dataset("replies"),
  );
  expect(next).toEqual({
    dataset: "replies",
    metrics: ["attempts"],
    dimensions: ["mailbox", "sending_domain"],
    filters: { mailbox: ["gmail"] },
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

test("metrics keep at least one; dimensions at most two, a third taking the second's place", () => {
  const def: ReportQuery = {
    dataset: "deliveries",
    metrics: ["sent"],
    sort: { metric: "sent", order: "desc" },
  };
  expect(setMetrics(def, [])).toBe(def);
  expect(setMetrics(def, ["sent", "delivered"]).metrics).toEqual(["sent", "delivered"]);
  expect(setMetrics({ ...def, metrics: ["sent", "delivered"] }, ["delivered"])).toEqual({
    dataset: "deliveries",
    metrics: ["delivered"],
  });
  const two = setDimensions(def, ["mailbox", "source"]);
  expect(two.dimensions).toEqual(["mailbox", "source"]);
  expect(setDimensions(two, ["mailbox", "source", "ip_pool"]).dimensions).toEqual([
    "mailbox",
    "ip_pool",
  ]);
  expect(setDimensions(two, ["source"]).dimensions).toEqual(["source"]);
});

test("a range is a window that ends now or fixed days within the counters kept", () => {
  const def: ReportQuery = { dataset: "deliveries", metrics: ["sent"], window: "7d" };
  const fixed = setRange(def, { start: "2026-11-01T00:00:00Z", end: "2026-11-08T00:00:00Z" });
  expect(fixed).toEqual({
    dataset: "deliveries",
    metrics: ["sent"],
    start: "2026-11-01T00:00:00Z",
    end: "2026-11-08T00:00:00Z",
  });
  expect(setRange(fixed, { window: "90d" })).toEqual({ ...def, window: "90d" });
  expect(reportPickable(Date.parse("2026-12-05T10:00:00Z"))).toEqual({
    min: "2025-11-06",
    max: "2026-12-05",
  });
});

test("a filter goes, and defaults spelled or left out are the same definition", () => {
  const def = { dataset: "deliveries", metrics: ["sent"], filters: { mailbox: ["gmail"] } };
  expect(removeFilter(def, "mailbox")).toEqual({ dataset: "deliveries", metrics: ["sent"] });
  expect(sameDefinition(def, { ...def, compare: "none", limit: 100, dimensions: [] })).toBe(true);
  expect(sameDefinition(def, { ...def, filters: { mailbox: ["yahoo"] } })).toBe(false);
});

test("columns and cells follow the definition and each metric's unit", () => {
  const def = {
    dataset: "deliveries",
    metrics: ["sent", "delivered_rate", "latency_p95"],
    dimensions: ["mailbox"],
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
        dimensions: { mailbox: { key: "gmail", label: "Gmail" } },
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
    "Mailbox",
    "Sent",
    "Delivered rate",
    "Time to deliver, p95",
  ]);
  const [gmail, other] = result.rows;
  if (!gmail || !other) throw new Error("rows");
  expect(cols.map((c) => cellText(c, gmail, "day"))).toEqual([
    "2026-11-29",
    "Gmail",
    "1,200",
    "98.1%",
    "4.3 s",
  ]);
  expect(cols.map((c) => cellChange(c, gmail))).toEqual([
    null,
    null,
    { value: 20, unit: "%", better: undefined },
    null,
    null,
  ]);
  const mailbox = cols[1];
  if (!mailbox) throw new Error("columns");
  expect(cellText(mailbox, other)).toBe("Other");
});

test("filter values are picked without repeats, and none removes the filter", () => {
  const def: ReportQuery = {
    dataset: "deliveries",
    metrics: ["sent"],
    filters: { mailbox: ["gmail"] },
  };
  expect(setFilter(def, "mailbox", ["gmail", "yahoo", "gmail"]).filters).toEqual({
    mailbox: ["gmail", "yahoo"],
  });
  expect(setFilter(def, "mailbox", [])).toEqual({ dataset: "deliveries", metrics: ["sent"] });
});

const row = (time: string, key: string, sent: number, previous?: number): ReportRow => ({
  time,
  dimensions: key
    ? { mailbox: { key, label: key.toUpperCase() } }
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
    { dataset: "deliveries", metrics: ["sent"], dimensions: ["mailbox"] },
    result,
    "sent",
  );
  expect(chart).toEqual({
    kind: "time",
    metric: "sent",
    buckets: ["2026-11-28T00:00:00Z", "2026-11-29T00:00:00Z"],
    series: [
      { id: "yahoo", label: "YAHOO", tone: "neutral", values: [9, 8] },
      { id: "gmail", label: "GMAIL", tone: "neutral", values: [5, null], context: true },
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
  expect(reportChart({ ...def, dimensions: ["mailbox"] }, flat, "sent")).toMatchObject({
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
    id: "00000001-0000-7000-b000-000000000001",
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
    { dataset: "deliveries", metrics: ["sent"], dimensions: ["mailbox"] },
    flat,
    "sent",
  );
  expect(chart).toMatchObject({ kind: "bar", bars: [{ values: [5] }] });
  expect(chart?.series.map((s) => [s.id, s.tone])).toEqual([["now", "neutral"]]);
});

test("ranked rows fill against the largest row, a rate against 100%, with both dimensions named", () => {
  const def: ReportQuery = {
    dataset: "deliveries",
    metrics: ["sent"],
    dimensions: ["mailbox", "source"],
  };
  const result: ReportResult = {
    start: "",
    end: "",
    totals: {},
    previous_totals: {},
    rows: [
      {
        dimensions: {
          mailbox: { key: "gmail", label: "Gmail" },
          source: { key: "k1", label: "Billing" },
        },
        other: false,
        values: { sent: 200, delivered_rate: 0.5 },
        previous: { sent: 100 },
      },
      { dimensions: {}, other: true, values: { sent: 50 } },
    ],
  };
  const sent = rankedRows(def, dataset("deliveries"), result, "sent");
  expect(sent.map((r) => [r.label, r.value, r.previous, r.display])).toEqual([
    ["Gmail, Billing", 1, 0.5, "200"],
    ["Other", 0.25, undefined, "50"],
  ]);
  expect(sent[0]?.change).toEqual({ value: 100, unit: "%", better: undefined });
  expect(rankedRows(def, dataset("deliveries"), result, "delivered_rate")[0]?.value).toBe(0.5);
  expect(rankedRows({ ...def, dimensions: [] }, dataset("deliveries"), result, "sent")).toEqual([]);
});
