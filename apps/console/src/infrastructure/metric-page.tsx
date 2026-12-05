import {
  type ApiRequest,
  Button,
  Card,
  type ChartReference,
  type Column,
  DataTable,
  Delta,
  EmptyState,
  FilterChip,
  Legend,
  LiveState,
  Menu,
  Metric,
  MetricTabs,
  PageHeader,
  RangePicker,
  Segmented,
  Sparkline,
  TimeSeriesChart,
  Toolbar,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowRight,
  ChevronDown,
  CircleCheck,
  CircleX,
  Clock,
  CloudOff,
  Inbox,
  Send,
} from "lucide-react";
import { createContext, type ReactNode, useContext, useState } from "react";
import type { MetricName, MetricRow, MetricsReport } from "../api/index.ts";
import { metricsQuery } from "../queries.ts";
import { stringifySearch } from "../search.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read } from "./api-requests.ts";
import { failure } from "./copy.ts";
import {
  axisEvery,
  type BreakdownDimension,
  bucketLabel,
  change,
  changeMetricSearch,
  FILTERS,
  type FilterKey,
  filtersOf,
  formatCount,
  formatPercent,
  fromFormTime,
  isLive,
  METRIC_PAGES,
  type MetricPageId,
  type MetricSearch,
  messagesHref,
  metricPath,
  pickable,
  rangeLabel,
  rangePresets,
  rangeQuery,
  toFormTime,
  value,
} from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";

const MetricLive = createContext<{ paused: boolean; toggle: () => void }>({
  paused: false,
  toggle: () => {},
});

/** Holds whether the person paused the live updates of a metric page. */
export function MetricLiveProvider({ children }: { children: ReactNode }) {
  const [paused, setPaused] = useState(false);
  return (
    <MetricLive.Provider value={{ paused, toggle: () => setPaused((p) => !p) }}>
      {children}
    </MetricLive.Provider>
  );
}

/** Whether the queries of a metric page refresh: the range ends now and the page is not paused. */
export function useMetricLive(search: MetricSearch) {
  const { paused } = useContext(MetricLive);
  return isLive(search) && !paused;
}

export interface MetricPageProps {
  search: MetricSearch;
  onSearchChange: (next: MetricSearch) => void;
}

const TAB_ICON: Record<MetricPageId, ReactNode> = {
  sent: <Send size={16} aria-hidden />,
  delivered: <CircleCheck size={16} aria-hidden />,
  deferred: <Clock size={16} aria-hidden />,
  returned: <CircleX size={16} aria-hidden />,
};

const TAB_TREND: Record<
  MetricPageId,
  { metric: string; tone: "neutral" | "ok" | "warn" | "fail" }
> = {
  sent: { metric: "sent", tone: "neutral" },
  delivered: { metric: "delivered_rate", tone: "ok" },
  deferred: { metric: "deferred_rate", tone: "warn" },
  returned: { metric: "returned_rate", tone: "fail" },
};

/** The shape of a tab's metric over the range, from the buckets of the tab report. */
function tabTrend(id: MetricPageId, report?: MetricsReport) {
  const values = (report?.rows ?? []).map((r) => value(r.values, TAB_TREND[id].metric) ?? 0);
  return values.length > 1 ? (
    <Sparkline values={values} tone={TAB_TREND[id].tone} />
  ) : (
    <svg className="af-sparkline" viewBox="0 0 84 24" aria-hidden="true" />
  );
}

const TAB_METRICS: MetricName[] = [
  "sent",
  "delivered_rate",
  "deferred_rate",
  "deferred",
  "returned_rate",
];

const time = (ms: number) => new Date(ms).toISOString().slice(11, 19);

function tabDetail(id: MetricPageId, report?: MetricsReport) {
  if (!report) return { value: "-", detail: undefined, tone: undefined };
  const t = report.totals;
  const p = report.previous;
  const rate = (name: string, better: "up" | "down") => {
    const d = change(value(t, name), value(p, name), "pt");
    const tone =
      d === null || Math.abs(d) < 0.05 ? undefined : d > 0 === (better === "up") ? "ok" : "fail";
    const sign = d === null ? "" : d > 0.05 ? "+" : d < -0.05 ? "-" : "";
    return {
      value: formatPercent(value(t, name)),
      unit: value(t, name) === null ? undefined : "%",
      detail: d === null ? undefined : `${sign}${Math.abs(d).toFixed(1)} pt`,
      tone: tone as "ok" | "fail" | undefined,
    };
  };
  if (id === "sent") {
    const d = change(value(t, "sent"), value(p, "sent"), "%");
    return {
      value: formatCount(value(t, "sent")),
      detail:
        d === null
          ? undefined
          : `${d > 0.05 ? "+" : d < -0.05 ? "-" : ""}${Math.abs(d).toFixed(1)}%`,
      tone: undefined,
    };
  }
  if (id === "deferred")
    return {
      ...rate("deferred_rate", "down"),
      detail: `${formatCount(value(t, "deferred"))} in queue`,
      tone: undefined,
    };
  return rate(
    id === "delivered" ? "delivered_rate" : "returned_rate",
    id === "delivered" ? "up" : "down",
  );
}

/** One chip per filter: a menu of the values in range when offered, the values when applied. */
function FilterChips({ search, onSearchChange }: MetricPageProps) {
  return (
    <>
      {FILTERS.map(({ key, label }) => (
        <FilterMenu
          key={key}
          filter={key}
          label={label}
          search={search}
          onSearchChange={onSearchChange}
        />
      ))}
    </>
  );
}

function FilterMenu({
  filter,
  label,
  search,
  onSearchChange,
}: MetricPageProps & { filter: FilterKey; label: string }) {
  const options = useQuery(
    metricsQuery(
      {
        ...rangeQuery(search),
        ...filtersOf({ ...search, [filter]: undefined }),
        metrics: ["sent"],
        group_by: filter,
        limit: 20,
      },
      false,
    ),
  );
  const applied = search[filter];
  const name = (id: string) => options.data?.rows.find((r) => r.key?.id === id)?.key?.label ?? id;
  if (applied) {
    return (
      <FilterChip
        label={label}
        value={applied.map(name).join(" or ")}
        onRemove={() => onSearchChange(changeMetricSearch(search, { [filter]: undefined }))}
      />
    );
  }
  return (
    <Menu.Root>
      <Menu.Trigger render={<FilterChip label={label} />} />
      <Menu.Popup align="start">
        {(options.data?.rows ?? []).map((row) => (
          <Menu.Item
            key={row.key?.id}
            onClick={() =>
              onSearchChange(changeMetricSearch(search, { [filter]: [row.key?.id ?? ""] }))
            }
          >
            {row.key?.label}
          </Menu.Item>
        ))}
      </Menu.Popup>
    </Menu.Root>
  );
}

/** The frame of every metric page: the header, the four metrics as tabs, and the filters. */
export function MetricPage({
  page,
  search,
  onSearchChange,
  status,
  error,
  updatedAt,
  requests = [],
  children,
}: MetricPageProps & {
  page: MetricPageId;
  status?: "delivered" | "deferred" | "returned";
  error?: unknown;
  updatedAt?: number;
  /** What the page reads besides the four tabs. */
  requests?: ApiRequest[];
  children: ReactNode;
}) {
  const live = isLive(search);
  const pause = useContext(MetricLive);
  const title = METRIC_PAGES.find((p) => p.id === page)?.label ?? "";
  const tabQuery = {
    ...rangeQuery(search),
    ...filtersOf(search),
    metrics: TAB_METRICS,
    compare: "previous_period" as const,
  };
  const tabs = useQuery(metricsQuery(tabQuery, live && !pause.paused));

  useTitle(`${title}`);

  const range =
    search.start && search.end
      ? { from: toFormTime(search.start), to: toFormTime(search.end) }
      : undefined;
  const failed = error && !updatedAt;

  return (
    <>
      <PageHeader
        crumbs="Metrics"
        title={title}
        description={rangeLabel(search)}
        actions={
          <>
            <ApiRequestButton requests={[read("/v1/stats/metrics", tabQuery), ...requests]} />
            {updatedAt ? (
              <LiveState
                state={error ? "stale" : live && !pause.paused ? "live" : "paused"}
                at={
                  live || error
                    ? time(updatedAt)
                    : `${range?.from.slice(5)} to ${range?.to.slice(5)}`
                }
                updatedAt={live ? updatedAt : undefined}
                onToggle={live ? pause.toggle : undefined}
              />
            ) : null}
            <RangePicker
              presets={rangePresets(Date.now())}
              value={live ? search.window : "custom"}
              min={pickable(Date.now()).min}
              max={pickable(Date.now()).max}
              onValueChange={(window) => onSearchChange(changeMetricSearch(search, { window }))}
              range={range}
              onRangeChange={(next) =>
                onSearchChange(
                  changeMetricSearch(search, {
                    start: fromFormTime(next.from),
                    end: fromFormTime(next.to),
                  }),
                )
              }
            />
            <Button render={<a href={messagesHref(search, status)} />}>
              Messages
              <ArrowRight size={16} aria-hidden />
            </Button>
          </>
        }
      />
      <MetricTabs label="Metric">
        {METRIC_PAGES.map((tab) => {
          const d = tabDetail(tab.id, tabs.data);
          return (
            <Metric
              key={tab.id}
              href={`${metricPath(tab.id)}${stringifySearch({ ...search })}`}
              current={tab.id === page}
              icon={TAB_ICON[tab.id]}
              label={tab.label}
              value={d.value}
              unit={"unit" in d ? d.unit : undefined}
              detail={d.detail ?? <>&nbsp;</>}
              tone={d.tone}
              spark={tabTrend(tab.id, tabs.data)}
            />
          );
        })}
      </MetricTabs>
      <Toolbar
        end={
          <Segmented
            label="Compare"
            value={search.compare === "off" ? "off" : "on"}
            onValueChange={(v) =>
              onSearchChange(
                changeMetricSearch(search, { compare: v === "off" ? "off" : undefined }),
              )
            }
            options={[
              { value: "on", label: "Previous period" },
              { value: "off", label: "Off" },
            ]}
          />
        }
      >
        <FilterChips search={search} onSearchChange={onSearchChange} />
      </Toolbar>
      {failed ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={`${title} did not load.`}
          description={failure(error)}
        />
      ) : (
        children
      )}
    </>
  );
}

/** The rows of a time series report as chart buckets. */
export function series(report: MetricsReport | undefined, name: string, scale = 1) {
  const rows = report?.rows ?? [];
  const span = report ? (Date.parse(report.end) - Date.parse(report.start)) / 1000 : 0;
  const buckets = rows.map((r) =>
    bucketLabel(r.start ?? "", report?.resolution_seconds ?? 0, span),
  );
  const now = rows.map((r) => {
    const v = value(r.values, name);
    return v === null ? null : v * scale;
  });
  const before = rows.map((r) => {
    const v = value(r.previous, name);
    return v === null ? null : v * scale;
  });
  const partialFrom = rows.findIndex((r) => r.complete === false);
  const sent = rows.map((r) => value(r.values, "sent") ?? 0);
  return {
    buckets,
    now,
    before,
    partialFrom: partialFrom < 0 ? undefined : partialFrom,
    sent,
    every: axisEvery(rows.length),
  };
}

/** The chart of one metric with the previous period, its thresholds and the messages sent under it. */
export function MetricChart({
  report,
  metric,
  label,
  tone,
  format,
  scale = 1,
  compare,
  previousLabel,
  references = [],
  zoom = false,
  weakUnder,
}: {
  report?: MetricsReport;
  metric: string;
  label: string;
  tone: "airmail" | "warn" | "fail";
  format: (v: number) => string;
  scale?: number;
  compare: boolean;
  previousLabel: string;
  references?: ChartReference[];
  zoom?: boolean;
  weakUnder?: number;
}) {
  if (!report) {
    return (
      <div className="af-chart">
        <div className="aspect-[720/232]" />
      </div>
    );
  }
  if (value(report.totals, "sent") === 0) {
    return (
      <div className="af-chart grid aspect-[720/232] place-items-center">
        <EmptyState icon={<Inbox size={16} aria-hidden />} title="No mail in this range." />
      </div>
    );
  }
  const s = series(report, metric, scale);
  const values = [...s.now, ...(compare ? s.before : [])].filter((v): v is number => v !== null);
  const low = Math.min(...values, ...references.map((r) => r.value));
  const domain: [number, number] | undefined = zoom
    ? [Math.max(0, Math.floor(low) - 1), 100]
    : undefined;
  const weak =
    weakUnder === undefined ? [] : s.sent.flatMap((n, i) => (n > 0 && n < weakUnder ? [i] : []));
  return (
    <>
      <Legend
        series={[
          { id: "now", label, tone, mark: "line" },
          ...(compare
            ? [
                {
                  id: "before",
                  label: previousLabel,
                  tone: "neutral" as const,
                  mark: "dash" as const,
                },
              ]
            : []),
          ...references.map((r) => ({
            id: r.label,
            label: r.label,
            tone: r.tone,
            mark: "dash" as const,
          })),
        ]}
      />
      <TimeSeriesChart
        label={`${label} per bucket, ${format(value(report.totals, metric) === null ? 0 : (value(report.totals, metric) ?? 0) * scale)} over the range`}
        buckets={s.buckets}
        series={[
          { id: "now", label, tone, values: s.now },
          ...(compare
            ? [
                {
                  id: "before",
                  label: previousLabel,
                  tone: "neutral" as const,
                  values: s.before,
                  variant: "ghost" as const,
                },
              ]
            : []),
        ]}
        domain={domain}
        format={format}
        references={references}
        partialFrom={s.partialFrom}
        weak={weak}
        strip={{ label: "Sent", values: s.sent }}
        every={s.every}
      />
    </>
  );
}

interface BreakdownColumn {
  id: string;
  header: string;
  width?: number;
  align?: "end";
  cell: (row: MetricRow, total: MetricsReport) => ReactNode;
}

export const SENT_COLUMN: BreakdownColumn = {
  id: "sent",
  header: "Sent",
  width: 90,
  align: "end",
  cell: (r) => formatCount(value(r.values, "sent")),
};

/** The query of a page's own report: its metrics over the range, with the filters. */
export const reportQuery = (search: MetricSearch, metrics: MetricName[]) => ({
  ...rangeQuery(search),
  ...filtersOf(search),
  metrics,
  compare: search.compare !== "off" ? ("previous_period" as const) : ("none" as const),
});

export function useMetricReport(search: MetricSearch, metrics: MetricName[]) {
  return useQuery(metricsQuery(reportQuery(search, metrics), useMetricLive(search)));
}

/** The breakdown of a page by one dimension: each row filters the page, the rest is in Other. */
export function Breakdown({
  search,
  onSearchChange,
  page,
  dimensions,
  metrics,
  columns,
}: MetricPageProps & {
  page: MetricPageId;
  dimensions: BreakdownDimension[];
  metrics: MetricName[];
  columns: BreakdownColumn[];
}) {
  const by =
    search.by && dimensions.includes(search.by) ? search.by : (dimensions[0] ?? "provider");
  const compare = search.compare !== "off";
  const report = useQuery(
    metricsQuery(
      {
        ...rangeQuery(search),
        ...filtersOf(search),
        metrics,
        group_by: by,
        compare: compare ? "previous_period" : "none",
        trend_points: 12,
        limit: 10,
      },
      useMetricLive(search),
    ),
  );
  const label = FILTERS.find((f) => f.key === by)?.label ?? "";
  const cols: Column<MetricRow>[] = [
    {
      id: "name",
      header: label,
      cell: (r) => (
        <span className={by === "source" || by === "ip_pool" ? "af-mono" : undefined}>
          {r.key?.label}
        </span>
      ),
    },
    ...columns.map((c) => ({
      id: c.id,
      header: c.header,
      width: c.width,
      align: c.align,
      mono: c.align === "end",
      cell: (r: MetricRow) => (report.data ? c.cell(r, report.data) : null),
    })),
  ];
  return (
    <Card
      title="Breakdown"
      aside={
        <Menu.Root>
          <Menu.Trigger render={<Button size="sm" />}>
            {`By ${label.toLowerCase()}`}
            <ChevronDown size={16} aria-hidden />
          </Menu.Trigger>
          <Menu.Popup align="end">
            <Menu.RadioGroup
              value={by}
              onValueChange={(next: string) =>
                onSearchChange(changeMetricSearch(search, { by: next as BreakdownDimension }))
              }
            >
              {dimensions.map((d) => (
                <Menu.RadioItem key={d} value={d}>
                  {FILTERS.find((f) => f.key === d)?.label ?? d}
                </Menu.RadioItem>
              ))}
            </Menu.RadioGroup>
          </Menu.Popup>
        </Menu.Root>
      }
    >
      <DataTable
        bare
        label={`${METRIC_PAGES.find((p) => p.id === page)?.label} by ${label.toLowerCase()}`}
        columns={cols}
        rows={report.data?.rows ?? []}
        rowKey={(r) => r.key?.id ?? ""}
        rowHref={(r) =>
          search[by]?.includes(r.key?.id ?? "")
            ? `${metricPath(page)}${stringifySearch({ ...search })}`
            : `${metricPath(page)}${stringifySearch({ ...changeMetricSearch(search, { [by]: [...(search[by] ?? []), r.key?.id ?? ""] }) })}`
        }
        pending={report.isPlaceholderData}
        {...(report.data ? {} : placeholder(cols, 6))}
        empty={
          report.data ? (
            <EmptyState icon={<Inbox size={16} aria-hidden />} title="No mail in this range." />
          ) : undefined
        }
      />
    </Card>
  );
}

export const trendCell = (r: MetricRow, tone: "neutral" | "fail" = "neutral") =>
  r.trend && r.trend.length > 1 ? (
    <Sparkline values={r.trend.map((v) => v ?? 0)} tone={tone} />
  ) : null;

export const deltaCell = (r: MetricRow, name: string, unit: "pt" | "%", better?: "up" | "down") => {
  const d = change(value(r.values, name), value(r.previous, name), unit);
  return d === null ? (
    <span className="af-muted">-</span>
  ) : (
    <Delta value={d} unit={unit} better={better} />
  );
};
