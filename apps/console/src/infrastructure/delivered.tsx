import { Card, Delta, MetricHero, ShareBar } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import type { MetricName } from "../api/index.ts";
import { metricsQuery } from "../queries.ts";
import {
  change,
  filtersOf,
  formatCount,
  formatPercent,
  formatSeconds,
  isLive,
  previousLabel,
  rangeQuery,
  value,
} from "./metric-model.ts";
import {
  Breakdown,
  deltaCell,
  MetricChart,
  MetricPage,
  type MetricPageProps,
  trendCell,
} from "./metric-page.tsx";

const METRICS: MetricName[] = [
  "sent",
  "delivered",
  "delivered_rate",
  "first_attempt_rate",
  "latency_p50",
  "latency_p95",
  "tls_rate",
  "attempts_1",
  "attempts_2",
  "attempts_3_5",
  "attempts_6_plus",
  "latency_under_1s",
  "latency_1s_5s",
  "latency_5s_30s",
  "latency_30s_5m",
  "latency_over_5m",
];

const ATTEMPTS = [
  ["attempts_1", "1"],
  ["attempts_2", "2"],
  ["attempts_3_5", "3 to 5"],
  ["attempts_6_plus", "6 or more"],
] as const;

const LATENCY = [
  ["latency_under_1s", "Under 1 s"],
  ["latency_1s_5s", "1 to 5 s"],
  ["latency_5s_30s", "5 to 30 s"],
  ["latency_30s_5m", "30 s to 5 m"],
  ["latency_over_5m", "Over 5 m"],
] as const;

function Distribution({
  rows,
  values,
  total,
}: {
  rows: readonly (readonly [string, string])[];
  values?: Record<string, number | null>;
  total: number;
}) {
  return (
    <dl className="af-card-body af-stack m-0">
      {rows.map(([name, label]) => {
        const n = values?.[name] ?? 0;
        return (
          <div key={name} className="grid grid-cols-[96px_minmax(0,1fr)_72px] items-center gap-3">
            <dt>{label}</dt>
            <dd className="m-0">
              <ShareBar value={total === 0 ? 0 : n / total}>
                {total === 0 ? "-" : `${((n / total) * 100).toFixed(1)}%`}
              </ShareBar>
            </dd>
            <dd className="af-mono m-0 text-right">{values ? formatCount(n) : "-"}</dd>
          </div>
        );
      })}
    </dl>
  );
}

export function Delivered({ search, onSearchChange }: MetricPageProps) {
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
  const d = change(value(t, "delivered_rate"), value(p, "delivered_rate"), "pt");
  const delivered = value(t, "delivered") ?? 0;
  const pt = (name: string) => {
    const c = change(value(t, name), value(p, name), "pt");
    return c === null ? null : <Delta value={c} unit="pt" better="up" />;
  };

  return (
    <MetricPage
      page="delivered"
      status="delivered"
      search={search}
      onSearchChange={onSearchChange}
      error={report.error}
      updatedAt={report.dataUpdatedAt || undefined}
    >
      <MetricHero
        label="Delivered"
        value={formatPercent(value(t, "delivered_rate"))}
        unit={value(t, "delivered_rate") === null ? undefined : "%"}
        change={
          d === null ? undefined : (
            <>
              <Delta value={d} unit="pt" better="up" />
              from {formatPercent(value(p, "delivered_rate"))}%
            </>
          )
        }
        count={
          t ? `${formatCount(value(t, "delivered"))} of ${formatCount(value(t, "sent"))}` : "-"
        }
        facts={[
          {
            label: "First attempt",
            value: (
              <span className="af-row">
                {`${formatPercent(value(t, "first_attempt_rate"))}%`}
                {pt("first_attempt_rate")}
              </span>
            ),
          },
          { label: "Time to deliver, p50", value: formatSeconds(value(t, "latency_p50")) },
          { label: "Time to deliver, p95", value: formatSeconds(value(t, "latency_p95")) },
          { label: "Over TLS", value: `${formatPercent(value(t, "tls_rate"))}%` },
        ]}
        aria-busy={report.isPlaceholderData || report.isPending}
      >
        <MetricChart
          report={report.data}
          metric="delivered_rate"
          label="Delivered"
          tone="airmail"
          scale={100}
          format={(v) => `${v.toFixed(1)}%`}
          compare={compare}
          previousLabel={previousLabel(search)}
          references={[{ value: 95, label: "95%", tone: "warn" }]}
          zoom
          weakUnder={20}
        />
      </MetricHero>
      <div className="af-columns">
        <Card title="Attempts to deliver" aside={<p>{formatCount(delivered)} delivered</p>}>
          <Distribution rows={ATTEMPTS} values={t} total={delivered} />
        </Card>
        <Card
          title="Time to deliver"
          aside={
            <p>{`p50 ${formatSeconds(value(t, "latency_p50"))}, p95 ${formatSeconds(value(t, "latency_p95"))}`}</p>
          }
        >
          <Distribution rows={LATENCY} values={t} total={delivered} />
        </Card>
      </div>
      <Breakdown
        page="delivered"
        search={search}
        onSearchChange={onSearchChange}
        dimensions={["provider", "sending_domain", "source", "ip_pool"]}
        metrics={["delivered_rate", "sent", "latency_p95"]}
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
            id: "rate",
            header: "Delivered",
            width: 100,
            align: "end",
            cell: (r) => `${formatPercent(value(r.values, "delivered_rate"))}%`,
          },
          {
            id: "change",
            header: "Change",
            width: 110,
            align: "end",
            cell: (r) => deltaCell(r, "delivered_rate", "pt", "up"),
          },
          {
            id: "p95",
            header: "p95",
            width: 90,
            align: "end",
            cell: (r) => formatSeconds(value(r.values, "latency_p95")),
          },
          {
            id: "trend",
            header: "Trend",
            width: 110,
            cell: (r) =>
              trendCell(
                r,
                (change(
                  value(r.values, "delivered_rate"),
                  value(r.previous, "delivered_rate"),
                  "pt",
                ) ?? 0) <= -1
                  ? "fail"
                  : "neutral",
              ),
          },
        ]}
      />
    </MetricPage>
  );
}
