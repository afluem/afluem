import type {
  ReportCatalog,
  ReportDataset,
  ReportField,
  ReportQuery,
  ReportResult,
  ReportRow,
  ReportValues,
  SavedReport,
} from "../api/index.ts";
import { change, formatCount, formatPercent, formatSeconds } from "./metric-model.ts";

export const REPORTS_PATH = "/infrastructure/reports";
export const NEW_REPORT = "new";

export const reportPath = (id: string) => `${REPORTS_PATH}/${encodeURIComponent(id)}`;

/** The CSV of a saved report, as GET /v1/reports/{id}/export answers it. */
export const exportHref = (id: string) => `/v1/reports/${encodeURIComponent(id)}/export?format=csv`;

export type Granularity = NonNullable<ReportQuery["granularity"]>;
export type ReportWindow = NonNullable<ReportQuery["window"]>;

export const REPORT_WINDOWS: ReportWindow[] = ["24h", "7d", "30d", "90d", "365d"];

export const GRANULARITIES: { value: Granularity; label: string }[] = [
  { value: "5m", label: "5 minutes" },
  { value: "hour", label: "Hour" },
  { value: "day", label: "Day" },
  { value: "week", label: "Week" },
  { value: "month", label: "Month" },
];

/** The finest granularity of a dataset whose counters are kept coarser than 5 minutes, as the server's catalog sets it. */
const FINEST: Record<string, Granularity> = { ips: "hour", dmarc: "day", tls_reports: "day" };

/** The granularities a dataset counts by. */
export function granularitiesOf(dataset: string) {
  const finest = GRANULARITIES.findIndex((g) => g.value === (FINEST[dataset] ?? "5m"));
  return GRANULARITIES.slice(finest);
}

export const MAX_DIMENSIONS = 2;

export const DEFAULT_DEFINITION: ReportQuery = {
  dataset: "deliveries",
  metrics: ["sent", "delivered_rate"],
  dimensions: ["provider"],
  window: "7d",
};

/** Moves a definition to another dataset, keeping the metrics, dimensions and filters it also has. */
export function changeDataset(def: ReportQuery, ds: ReportDataset): ReportQuery {
  const metrics = def.metrics.filter((m) => ds.metrics.some((f) => f.name === m));
  const dimensions = (def.dimensions ?? []).filter((d) => ds.dimensions.some((f) => f.name === d));
  const filters = Object.fromEntries(
    Object.entries(def.filters ?? {}).filter(([d]) => ds.dimensions.some((f) => f.name === d)),
  );
  const allowed = granularitiesOf(ds.name).map((g) => g.value);
  const next: ReportQuery = {
    ...def,
    dataset: ds.name,
    metrics: metrics.length > 0 ? metrics : ds.metrics.slice(0, 1).map((f) => f.name),
    dimensions,
    filters,
  };
  if (def.granularity && !allowed.includes(def.granularity)) next.granularity = allowed[0];
  if (def.sort && !next.metrics.includes(def.sort.metric)) delete next.sort;
  if (Object.keys(filters).length === 0) delete next.filters;
  return next;
}

/** Adds or removes a metric; the last one stays. */
export function toggleMetric(def: ReportQuery, metric: string, on: boolean): ReportQuery {
  const metrics = on
    ? [...def.metrics.filter((m) => m !== metric), metric]
    : def.metrics.filter((m) => m !== metric);
  if (metrics.length === 0) return def;
  const next = { ...def, metrics };
  if (def.sort && !metrics.includes(def.sort.metric)) delete next.sort;
  return next;
}

/** Sets the dimension at index, or clears it with an empty name. */
export function setDimension(def: ReportQuery, index: number, name: string): ReportQuery {
  const dims = [...(def.dimensions ?? [])];
  if (name === "") dims.splice(index, 1);
  else dims[index] = name;
  const unique = dims.filter((d, i) => d !== "" && dims.indexOf(d) === i).slice(0, MAX_DIMENSIONS);
  return { ...def, dimensions: unique };
}

export function removeFilter(def: ReportQuery, dimension: string): ReportQuery {
  const filters = Object.fromEntries(
    Object.entries(def.filters ?? {}).filter(([d]) => d !== dimension),
  );
  const { filters: _, ...rest } = def;
  return Object.keys(filters).length === 0 ? rest : { ...rest, filters };
}

function canonical(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(canonical);
  if (value && typeof value === "object") {
    return Object.fromEntries(
      Object.entries(value)
        .filter(([, v]) => v !== undefined)
        .sort(([a], [b]) => (a < b ? -1 : 1))
        .map(([k, v]) => [k, canonical(v)]),
    );
  }
  return value;
}

/** Whether two definitions ask the same, defaults left out or spelled. */
export function sameDefinition(a: ReportQuery, b: ReportQuery) {
  const norm = (q: ReportQuery) =>
    JSON.stringify(
      canonical({
        ...q,
        dimensions: q.dimensions ?? [],
        filters: q.filters ?? {},
        compare: q.compare ?? "none",
        limit: q.limit ?? 100,
      }),
    );
  return norm(a) === norm(b);
}

export function formatValue(unit: ReportField["unit"], v: number | null | undefined) {
  if (v === null || v === undefined) return "-";
  if (unit === "ratio") return `${formatPercent(v)}%`;
  if (unit === "seconds") return formatSeconds(v);
  return formatCount(v);
}

export interface ReportColumn {
  id: string;
  header: string;
  kind: "time" | "dimension" | "metric" | "previous";
  unit?: ReportField["unit"];
  name: string;
}

const fieldOf = (fields: ReportField[], name: string) => fields.find((f) => f.name === name);

/** A header from a field name: delivered_rate reads Delivered rate. */
export const headerOf = (name: string) => {
  const words = name.replaceAll("_", " ");
  return words.charAt(0).toUpperCase() + words.slice(1);
};

/** The columns of a result: the time with a granularity, each dimension, each metric and, with the previous period, each metric before. */
export function reportColumns(
  def: ReportQuery,
  ds: ReportDataset | undefined,
  result: ReportResult,
) {
  const cols: ReportColumn[] = [];
  if (result.granularity)
    cols.push({ id: "time", header: "Time, UTC", kind: "time", name: "time" });
  for (const d of def.dimensions ?? []) {
    cols.push({ id: `d:${d}`, header: headerOf(d), kind: "dimension", name: d });
  }
  for (const m of def.metrics) {
    cols.push({
      id: `m:${m}`,
      header: headerOf(m),
      kind: "metric",
      name: m,
      unit: fieldOf(ds?.metrics ?? [], m)?.unit,
    });
  }
  if (result.previous_totals) {
    for (const m of def.metrics) {
      cols.push({
        id: `p:${m}`,
        header: `${headerOf(m)}, before`,
        kind: "previous",
        name: m,
        unit: fieldOf(ds?.metrics ?? [], m)?.unit,
      });
    }
  }
  return cols;
}

const timeLabel = (time: string | undefined, granularity: Granularity | undefined) => {
  if (!time) return "";
  if (granularity === "5m" || granularity === "hour") return time.slice(0, 16).replace("T", " ");
  return time.slice(0, 10);
};

/** The text of one cell. */
export function cellText(col: ReportColumn, row: ReportRow, granularity?: Granularity) {
  switch (col.kind) {
    case "time":
      return timeLabel(row.time, granularity);
    case "dimension":
      return row.other ? "Other" : (row.dimensions[col.name]?.label ?? "none");
    case "metric":
      return formatValue(col.unit, row.values[col.name]);
    case "previous":
      return formatValue(col.unit, row.previous?.[col.name]);
  }
}

export const rowKey = (row: ReportRow, index: number) =>
  `${row.time ?? ""}/${
    row.other
      ? "other"
      : Object.values(row.dimensions)
          .map((v) => v.key)
          .join("/")
  }/${index}`;

export function totalText(
  ds: ReportDataset | undefined,
  values: ReportValues | undefined,
  metric: string,
) {
  return formatValue(fieldOf(ds?.metrics ?? [], metric)?.unit, values?.[metric]);
}

export const datasetOf = (catalog: ReportCatalog | undefined, name: string) =>
  catalog?.data.find((d) => d.name === name);

export type ReportKind = "builtin" | "shared" | "private";

export const kindOf = (r: SavedReport): ReportKind =>
  r.builtin ? "builtin" : r.shared ? "shared" : "private";

export const KIND_LABEL: Record<ReportKind, string> = {
  builtin: "Built-in",
  shared: "Shared",
  private: "Private",
};

export const MAX_FILTER_VALUES = 100;

/** Adds the values typed for a dimension, split at commas and spaces, to its filter. */
export function addFilter(def: ReportQuery, dimension: string, text: string): ReportQuery {
  const typed = text
    .split(/[\s,]+/)
    .map((v) => v.trim())
    .filter((v) => v !== "");
  const current = def.filters?.[dimension] ?? [];
  const values = [...new Set([...current, ...typed])].slice(0, MAX_FILTER_VALUES);
  if (values.length === 0) return def;
  return { ...def, filters: { ...(def.filters ?? {}), [dimension]: values } };
}

export type ChartTone = "airmail" | "ok" | "warn" | "fail" | "neutral";

/** The tones of the dimension values a chart draws, largest first; the rest are left out. */
export const SERIES_TONES: ChartTone[] = ["airmail", "ok", "warn", "fail"];

export interface ReportSeries {
  id: string;
  label: string;
  tone: ChartTone;
  values: (number | null)[];
  previous?: boolean;
}

export type ReportChart =
  | { kind: "time"; metric: string; buckets: string[]; series: ReportSeries[] }
  | {
      kind: "bar";
      metric: string;
      bars: { label: string; values: number[] }[];
      series: ReportSeries[];
    }
  | null;

const seriesKey = (row: ReportRow, dim: string | undefined) =>
  row.other ? "other" : dim ? (row.dimensions[dim]?.key ?? "") : "total";

const seriesLabel = (row: ReportRow, dim: string | undefined) =>
  row.other ? "Other" : dim ? (row.dimensions[dim]?.label ?? "none") : "Total";

/**
 * The chart of one metric: over time when the report has a granularity, one
 * line per value of its first dimension (the largest SERIES_TONES of them,
 * other left out); by value of the first dimension otherwise. A report with
 * neither has its totals only.
 */
export function reportChart(def: ReportQuery, result: ReportResult, metric: string): ReportChart {
  const dim = def.dimensions?.[0];
  const compare = result.previous_totals !== undefined;
  if (result.granularity) {
    const buckets = [...new Set(result.rows.map((r) => r.time ?? ""))].sort();
    const totals = new Map<string, { label: string; sum: number }>();
    for (const r of result.rows) {
      if (r.other && dim) continue;
      const k = seriesKey(r, dim);
      const t = totals.get(k) ?? { label: seriesLabel(r, dim), sum: 0 };
      t.sum += r.values[metric] ?? 0;
      totals.set(k, t);
    }
    const top = [...totals.entries()]
      .sort((a, b) => b[1].sum - a[1].sum)
      .slice(0, dim ? SERIES_TONES.length : 1);
    const at = (k: string, previous: boolean) =>
      buckets.map((b) => {
        const rows = result.rows.filter((r) => (r.time ?? "") === b && seriesKey(r, dim) === k);
        if (rows.length === 0) return null;
        const values = rows.map((r) => (previous ? r.previous?.[metric] : r.values[metric]));
        return values.every((v) => v === null || v === undefined)
          ? null
          : values.reduce<number>((n, v) => n + (v ?? 0), 0);
      });
    const series: ReportSeries[] = top.map(([k, t], i) => ({
      id: k,
      label: t.label,
      tone: SERIES_TONES[i] ?? "neutral",
      values: at(k, false),
    }));
    if (compare && top.length === 1 && top[0]) {
      series.push({
        id: "previous",
        label: "Before",
        tone: "neutral",
        values: at(top[0][0], true),
        previous: true,
      });
    }
    return { kind: "time", metric, buckets, series };
  }
  if (!dim) return null;
  const bars = result.rows.map((r) => ({
    label: seriesLabel(r, dim),
    values: [r.values[metric] ?? 0],
  }));
  const series: ReportSeries[] = [
    { id: "now", label: headerOf(metric), tone: "neutral", values: [] },
  ];
  return { kind: "bar", metric, bars, series };
}

/** The x label of a bucket: the day, or the day and time below a day. */
export const bucketText = (time: string, granularity: Granularity | undefined) =>
  granularity === "5m" || granularity === "hour"
    ? time.slice(5, 16).replace("T", " ")
    : time.slice(0, 10);

/** A total split for `MetricHero`: the number as read, and its unit set apart. */
export function heroValue(
  ds: ReportDataset | undefined,
  values: ReportValues | undefined,
  metric: string,
): { value: string; unit?: string } {
  const v = values?.[metric];
  if (v === null || v === undefined) return { value: "-" };
  const unit = fieldOf(ds?.metrics ?? [], metric)?.unit;
  if (unit === "ratio") return { value: formatPercent(v), unit: "%" };
  if (unit === "seconds") return { value: formatSeconds(v) };
  return { value: formatCount(v) };
}

/** The change of a total against the period before: points for a rate, a percentage otherwise. */
export function totalChange(
  ds: ReportDataset | undefined,
  now: ReportValues | undefined,
  before: ReportValues | undefined,
  metric: string,
): { value: number; unit: "pt" | "%" } | null {
  const unit = fieldOf(ds?.metrics ?? [], metric)?.unit === "ratio" ? "pt" : "%";
  const value = change(now?.[metric] ?? null, before?.[metric] ?? null, unit);
  return value === null ? null : { value, unit };
}

/** The line under a report: what it shows, and who changed it last and when. */
export function reportLine(r: SavedReport): string {
  const parts = [r.description.trim().replace(/\.$/, "")].filter(Boolean);
  if (r.author && r.updated_at) parts.push(`${r.author}, changed ${r.updated_at.slice(0, 10)}`);
  else if (r.author) parts.push(r.author);
  return parts.join(". ");
}

export const REPORT_GROUPS: {
  kind: ReportKind;
  title: string;
  description: string;
  empty: string;
}[] = [
  {
    kind: "builtin",
    title: "Built in",
    description: "Ready-made reports of this instance. Save a copy to change one.",
    empty: "No built-in report.",
  },
  {
    kind: "shared",
    title: "Shared with the instance",
    description: "Every user sees these; their authors and the admins change them.",
    empty: "No report is shared yet.",
  },
  {
    kind: "private",
    title: "Yours",
    description: "Reports you save without sharing.",
    empty: "The reports you save for yourself appear here.",
  },
];
