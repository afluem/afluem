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
import { formatCount, formatPercent, formatSeconds } from "./metric-model.ts";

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
