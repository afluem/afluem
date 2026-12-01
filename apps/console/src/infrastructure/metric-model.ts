import type {
  MetricDimension,
  MetricValues,
  StatsMetricsQuery,
  StatsWindow,
} from "../api/index.ts";
import { STATS_WINDOWS } from "../api/index.ts";
import { many, stringifySearch } from "../search.ts";
import { parseWindow } from "../windows.ts";
import { MESSAGES_PATH } from "./messages-model.ts";

export type MetricPageId = "sent" | "delivered" | "deferred" | "returned";

export const METRIC_PAGES: { id: MetricPageId; label: string }[] = [
  { id: "sent", label: "Sent" },
  { id: "delivered", label: "Delivered" },
  { id: "deferred", label: "Deferred" },
  { id: "returned", label: "Returned" },
];

export const METRICS_PATH = "/infrastructure/metrics";

export const metricPath = (id: MetricPageId) => `${METRICS_PATH}/${id}`;

export const FILTERS = [
  { key: "provider", label: "Provider" },
  { key: "sending_domain", label: "Sending domain" },
  { key: "source", label: "Source" },
  { key: "ip_pool", label: "IP pool" },
] as const;

export type FilterKey = (typeof FILTERS)[number]["key"];
export type BreakdownDimension = Exclude<MetricDimension, "time">;

/** What a metric page keeps in its URL; defaults stay out of it. */
export interface MetricSearch {
  window: StatsWindow;
  start?: string;
  end?: string;
  compare?: "off";
  provider?: string[];
  sending_domain?: string[];
  source?: string[];
  ip_pool?: string[];
  by?: BreakdownDimension;
}

const DIMENSIONS: BreakdownDimension[] = ["provider", "sending_domain", "source", "ip_pool"];
const STAMP = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?Z$/;

export function parseMetricSearch(raw: Record<string, unknown>): MetricSearch {
  const search: MetricSearch = { window: parseWindow(raw.window) };
  if (
    typeof raw.start === "string" &&
    typeof raw.end === "string" &&
    STAMP.test(raw.start) &&
    STAMP.test(raw.end)
  ) {
    search.start = raw.start;
    search.end = raw.end;
  }
  if (raw.compare === "off") search.compare = "off";
  for (const { key } of FILTERS) {
    const values = [...new Set(many(raw[key]))];
    if (values.length > 0) search[key] = values;
  }
  const by = DIMENSIONS.find((d) => d === raw.by);
  if (by) search.by = by;
  return search;
}

/** A change to the search: a preset window clears a fixed range, and empty values leave the URL. */
export function changeMetricSearch(
  current: MetricSearch,
  changes: Partial<MetricSearch>,
): MetricSearch {
  const next: MetricSearch = { ...current, ...changes };
  if ("window" in changes) {
    delete next.start;
    delete next.end;
  }
  for (const key of Object.keys(next) as (keyof MetricSearch)[]) {
    const value = next[key];
    if (value === undefined || (Array.isArray(value) && value.length === 0)) delete next[key];
  }
  return next;
}

export function filtersOf(search: MetricSearch) {
  const filters: Partial<Record<FilterKey, string[]>> = {};
  for (const { key } of FILTERS) {
    const values = search[key];
    if (values) filters[key] = values;
  }
  return filters;
}

/** The range and filters of the page as a query of the metrics operation. */
export function rangeQuery(
  search: MetricSearch,
): Pick<StatsMetricsQuery, "window" | "start" | "end"> {
  return search.start && search.end
    ? { start: search.start, end: search.end }
    : { window: search.window };
}

export const isLive = (search: MetricSearch) => !(search.start && search.end);

/** The Messages list with the same range and filters, in one state when the page is about one. */
export function messagesHref(search: MetricSearch, status?: "delivered" | "deferred" | "returned") {
  return `${MESSAGES_PATH}${stringifySearch({ ...rangeQuery(search), status, ...filtersOf(search) })}`;
}

export function pageHref(id: MetricPageId, search: MetricSearch) {
  return `${metricPath(id)}${stringifySearch({ ...search })}`;
}

/** "2026-11-24 06:00" for the range form, from the URL's "2026-11-24T06:00:00Z". */
export const toFormTime = (iso: string) => iso.slice(0, 16).replace("T", " ");
export const fromFormTime = (text: string) => `${text.replace(" ", "T")}:00Z`;

const counts = new Intl.NumberFormat("en-US");
export const formatCount = (n: number | null | undefined) =>
  n === null || n === undefined ? "-" : counts.format(n);
export const formatPercent = (rate: number | null | undefined) =>
  rate === null || rate === undefined ? "-" : (rate * 100).toFixed(1);

export function formatSeconds(value: number | null | undefined) {
  if (value === null || value === undefined) return "-";
  if (value < 60) return `${value.toFixed(1)} s`;
  if (value < 3600) return `${Math.round(value / 60)} m`;
  return `${(value / 3600).toFixed(1)} h`;
}

export const value = (values: MetricValues | undefined, name: string) => {
  const v = values?.[name];
  return v === undefined ? null : v;
};

/** The change of a rate in percentage points, or of a count in percent; null without a base. */
export function change(now: number | null, before: number | null, unit: "pt" | "%") {
  if (now === null || before === null) return null;
  if (unit === "pt") return (now - before) * 100;
  return before === 0 ? null : ((now - before) / before) * 100;
}

const pad = (n: number) => String(n).padStart(2, "0");

/** The axis label of a bucket: the time for buckets under an hour, the day and hour otherwise. */
export function bucketLabel(start: string, resolution: number, span: number) {
  const d = new Date(start);
  const time = `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`;
  if (span <= 36 * 3600) return time;
  return `${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ${resolution < 60 ? "" : time}`.trim();
}

/** Label about six buckets across the axis. */
export const axisEvery = (buckets: number) => Math.max(1, Math.round(buckets / 6));

export const rangeLabel = (search: MetricSearch) => {
  if (search.start && search.end)
    return `${toFormTime(search.start)} to ${toFormTime(search.end)} UTC.`;
  return `${{ "1h": "Last hour", "24h": "Last 24 hours", "7d": "Last 7 days" }[search.window]}, times in UTC.`;
};

export const previousLabel = (search: MetricSearch) =>
  search.start && search.end ? "Previous period" : `Previous ${search.window}`;

const DAY = 86_400_000;
const day = (time: number) => new Date(time).toISOString().slice(0, 10);
const minute = (time: number) => new Date(time).toISOString().slice(0, 16).replace("T", " ");

export const WINDOW_NAME: Record<StatsWindow, string> = {
  "1h": "Last hour",
  "24h": "Last 24 hours",
  "7d": "Last 7 days",
};

const WINDOW_MS: Record<StatsWindow, number> = { "1h": 3_600_000, "24h": DAY, "7d": 7 * DAY };

/** The windows as the range picker lists them, each with the days it covers for its calendar. */
export const rangePresets = (now: number) =>
  STATS_WINDOWS.map((w) => ({
    value: w,
    label: WINDOW_NAME[w],
    range: { from: minute(now - WINDOW_MS[w]), to: minute(now) },
  }));

/**
 * The days a fixed range can cover: the server takes at most 7 days within the last 7, so the
 * first is the first whole day after 7 days ago and the last is today, in UTC.
 */
export function pickable(now: number) {
  const first = Math.ceil((now - 7 * DAY) / DAY) * DAY;
  return { min: day(first), max: day(now) };
}
