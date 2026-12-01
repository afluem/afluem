import {
  BarChart,
  type BarSeries,
  Card,
  type Column,
  DataTable,
  Delta,
  EmptyState,
  Legend,
  MetricHero,
  ShareBar,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { Inbox } from "lucide-react";
import type { MetricName, MetricsReport } from "../api/index.ts";
import { metricsQuery } from "../queries.ts";
import {
  change,
  filtersOf,
  formatCount,
  formatPercent,
  isLive,
  type MetricSearch,
  rangeQuery,
  value,
} from "./metric-model.ts";
import {
  Breakdown,
  deltaCell,
  MetricPage,
  type MetricPageProps,
  series,
  trendCell,
} from "./metric-page.tsx";
import { bucketTitle } from "./overview-model.ts";

const METRICS: MetricName[] = [
  "sent",
  "delivered",
  "deferred",
  "returned",
  "peak_per_minute",
  "sources",
  "sending_domains",
];

const OUTCOMES: BarSeries[] = [
  { id: "delivered", label: "Delivered", tone: "neutral" },
  { id: "deferred", label: "Deferred", tone: "warn" },
  { id: "returned", label: "Returned", tone: "fail" },
];

const BULK = 5000;

function Volume({ report }: { report?: MetricsReport }) {
  if (!report) {
    return (
      <div className="af-chart">
        <div className="aspect-[720/180]" />
      </div>
    );
  }
  if (value(report.totals, "sent") === 0) {
    return (
      <div className="af-chart grid aspect-[720/180] place-items-center">
        <EmptyState icon={<Inbox size={16} aria-hidden />} title="No mail in this range." />
      </div>
    );
  }
  const s = series(report, "sent");
  return (
    <>
      <Legend series={OUTCOMES} />
      <BarChart
        label={`Messages sent per bucket, ${formatCount(value(report.totals, "sent"))} in the range, stacked by outcome`}
        series={OUTCOMES}
        data={report.rows.map((r, i) => ({
          label: s.buckets[i] ?? "",
          title: r.start ? bucketTitle(r.start) : undefined,
          values: [
            value(r.values, "delivered") ?? 0,
            value(r.values, "deferred") ?? 0,
            value(r.values, "returned") ?? 0,
          ],
        }))}
        every={s.every}
      />
    </>
  );
}

type BulkRow = { id: string; domain: string; provider: string; count: number };

const BULK_COLUMNS: Column<BulkRow>[] = [
  { id: "domain", header: "From domain", width: 180, mono: true, cell: (r) => r.domain },
  { id: "provider", header: "Provider", width: 140, cell: (r) => r.provider },
  {
    id: "volume",
    header: "Against 5,000",
    cell: (r) => (
      <ShareBar
        value={r.count / (BULK * 1.2)}
        threshold={1 / 1.2}
        tone={r.count >= BULK ? "fail" : r.count >= BULK * 0.8 ? "warn" : "neutral"}
      >
        {`${Math.round((r.count / BULK) * 100)}%`}
      </ShareBar>
    ),
  },
  {
    id: "count",
    header: "Messages, 24h",
    width: 120,
    align: "end",
    mono: true,
    cell: (r) => formatCount(r.count),
  },
];

/** Messages per From domain to Gmail and to Outlook.com over the last 24 hours, against the 5,000 of a bulk sender. */
function BulkVolume({ search }: { search: MetricSearch }) {
  const base = {
    window: "24h" as const,
    ...filtersOf({ ...search, provider: undefined }),
    metrics: ["sent" as const],
    group_by: "sending_domain" as const,
  };
  const gmail = useQuery(metricsQuery({ ...base, provider: ["gmail"] }, true));
  const outlook = useQuery(metricsQuery({ ...base, provider: ["outlook"] }, true));
  const rows: BulkRow[] = [
    ...(gmail.data?.rows ?? []).map((r) => ({
      id: `gmail-${r.key?.id}`,
      domain: r.key?.label ?? "",
      provider: "Gmail",
      count: value(r.values, "sent") ?? 0,
    })),
    ...(outlook.data?.rows ?? []).map((r) => ({
      id: `outlook-${r.key?.id}`,
      domain: r.key?.label ?? "",
      provider: "Outlook.com",
      count: value(r.values, "sent") ?? 0,
    })),
  ].sort((a, b) => b.count - a.count);
  return (
    <Card title="Daily volume per From domain" aside={<p>Rolling 24h</p>}>
      <DataTable
        bare
        label="Daily volume per From domain to Gmail and Outlook.com"
        columns={BULK_COLUMNS}
        rows={rows}
        rowKey={(r) => r.id}
        pending={gmail.isPending || outlook.isPending}
        empty={
          <EmptyState
            icon={<Inbox size={16} aria-hidden />}
            title="No mail to Gmail or Outlook.com in 24 hours."
          />
        }
      />
    </Card>
  );
}

export function Sent({ search, onSearchChange }: MetricPageProps) {
  const compare = search.compare !== "off";
  const report = useQuery(
    metricsQuery(
      {
        ...rangeQuery(search),
        ...filtersOf(search),
        metrics: METRICS,
        compare: compare ? "previous_period" : "none",
      },
      isLive(search),
    ),
  );
  const t = report.data?.totals;
  const p = report.data?.previous;
  const d = change(value(t, "sent"), value(p, "sent"), "%");
  const hours = report.data
    ? (Date.parse(report.data.end) - Date.parse(report.data.start)) / 3_600_000
    : 1;
  return (
    <MetricPage
      page="sent"
      search={search}
      onSearchChange={onSearchChange}
      error={report.error}
      updatedAt={report.dataUpdatedAt || undefined}
    >
      <MetricHero
        label="Sent"
        value={formatCount(value(t, "sent"))}
        change={
          d === null ? undefined : (
            <>
              <Delta value={d} unit="%" />
              from {formatCount(value(p, "sent"))}
            </>
          )
        }
        facts={[
          { label: "Peak per minute", value: formatCount(value(t, "peak_per_minute")) },
          {
            label: "Average per hour",
            value: t ? formatCount(Math.round((value(t, "sent") ?? 0) / hours)) : "-",
          },
          { label: "Sources", value: formatCount(value(t, "sources")) },
          { label: "Sending domains", value: formatCount(value(t, "sending_domains")) },
        ]}
        aria-busy={report.isPlaceholderData || report.isPending}
      >
        <Volume report={report.data} />
      </MetricHero>
      <BulkVolume search={search} />
      <Breakdown
        page="sent"
        search={search}
        onSearchChange={onSearchChange}
        dimensions={["source", "sending_domain", "provider", "ip_pool"]}
        metrics={["sent", "delivered_rate"]}
        columns={[
          {
            id: "sent",
            header: "Sent",
            width: 90,
            align: "end",
            cell: (r) => formatCount(value(r.values, "sent")),
          },
          {
            id: "share",
            header: "Share",
            width: 180,
            cell: (r, all) => {
              const share =
                (value(r.values, "sent") ?? 0) / Math.max(1, value(all.totals, "sent") ?? 0);
              return <ShareBar value={share}>{`${(share * 100).toFixed(1)}%`}</ShareBar>;
            },
          },
          {
            id: "change",
            header: "Change",
            width: 110,
            align: "end",
            cell: (r) => deltaCell(r, "sent", "%"),
          },
          {
            id: "delivered",
            header: "Delivered",
            width: 100,
            align: "end",
            cell: (r) => `${formatPercent(value(r.values, "delivered_rate"))}%`,
          },
          { id: "trend", header: "Trend", width: 110, cell: (r) => trendCell(r) },
        ]}
      />
    </MetricPage>
  );
}
