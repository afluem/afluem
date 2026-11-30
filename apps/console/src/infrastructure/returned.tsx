import {
  Card,
  type Column,
  DataTable,
  Delta,
  EmptyState,
  MetricHero,
  ShareBar,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CircleCheck } from "lucide-react";
import type { MetricName, ReplyStats } from "../api/index.ts";
import { metricsQuery, replyQuery } from "../queries.ts";
import { REPLY_CATEGORY_LABEL } from "./copy.ts";
import {
  change,
  filtersOf,
  formatCount,
  formatPercent,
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
import { replyCode } from "./overview-model.ts";
import { placeholder } from "./placeholder.tsx";

const METRICS: MetricName[] = [
  "sent",
  "returned",
  "returned_rate",
  "returned_recipient",
  "returned_policy",
  "returned_expired",
  "suppressions_added",
];

const LIMIT = 0.02;
const SCALE = 0.03;

const CAUSE_COLUMNS: Column<ReplyStats>[] = [
  {
    id: "cause",
    header: "Cause",
    width: 220,
    cell: (r) => REPLY_CATEGORY_LABEL[r.category ?? "unknown"],
  },
  { id: "code", header: "Code", width: 110, mono: true, cell: replyCode },
  {
    id: "text",
    header: "Latest reply",
    cell: (r) => (
      <span className="af-mono af-muted block truncate">{r.samples?.[0]?.text ?? "-"}</span>
    ),
  },
  {
    id: "returned",
    header: "Returned",
    width: 100,
    align: "end",
    mono: true,
    cell: (r) => formatCount(r.count),
  },
  {
    id: "first",
    header: "Deferred first",
    width: 120,
    align: "end",
    mono: true,
    cell: (r) => (
      <span className={(r.deferred_first ?? 0) > 0 ? "af-warn" : "af-muted"}>
        {formatCount(r.deferred_first ?? 0)}
      </span>
    ),
  },
];

export function Returned({ search, onSearchChange }: MetricPageProps) {
  const compare = search.compare !== "off";
  const live = isLive(search);
  const filters = filtersOf(search);
  const report = useQuery(
    metricsQuery(
      {
        ...rangeQuery(search),
        ...filters,
        metrics: METRICS,
        compare: compare ? "previous_period" : "none",
      },
      live,
    ),
  );
  const causes = useQuery(
    replyQuery(
      { ...rangeQuery(search), ...filters, class: "returned", samples: 1, limit: 10 },
      live,
    ),
  );
  const t = report.data?.totals;
  const p = report.data?.previous;
  const d = change(value(t, "returned_rate"), value(p, "returned_rate"), "pt");

  return (
    <MetricPage
      page="returned"
      status="returned"
      search={search}
      onSearchChange={onSearchChange}
      error={report.error}
      updatedAt={report.dataUpdatedAt || undefined}
    >
      <MetricHero
        label="Returned"
        value={formatPercent(value(t, "returned_rate"))}
        unit={value(t, "returned_rate") === null ? undefined : "%"}
        change={
          d === null ? undefined : (
            <>
              <Delta value={d} unit="pt" better="down" />
              from {formatPercent(value(p, "returned_rate"))}%
            </>
          )
        }
        count={t ? `${formatCount(value(t, "returned"))} of ${formatCount(value(t, "sent"))}` : "-"}
        facts={[
          {
            label: "Recipient does not exist or is full",
            value: formatCount(value(t, "returned_recipient")),
          },
          { label: "Policy and authentication", value: formatCount(value(t, "returned_policy")) },
          { label: "Queue lifetime ran out", value: formatCount(value(t, "returned_expired")) },
          { label: "Added to suppressions", value: formatCount(value(t, "suppressions_added")) },
        ]}
        aria-busy={report.isPlaceholderData || report.isPending}
      >
        <MetricChart
          report={report.data}
          metric="returned_rate"
          label="Returned"
          tone="fail"
          scale={100}
          format={(v) => `${v.toFixed(1)}%`}
          compare={compare}
          previousLabel={previousLabel(search)}
          references={[
            { value: 2, label: "2%", tone: "warn" },
            { value: 5, label: "5%", tone: "fail" },
          ]}
          weakUnder={20}
        />
      </MetricHero>
      <Card
        title="Causes"
        aside={
          causes.data ? <span className="af-count">{causes.data.data.length}</span> : undefined
        }
      >
        <DataTable
          bare
          label="Causes of returned messages"
          columns={CAUSE_COLUMNS}
          rows={causes.data?.data ?? []}
          rowKey={replyCode}
          pending={causes.isPlaceholderData}
          {...(causes.data ? {} : placeholder(CAUSE_COLUMNS, 4))}
          empty={
            causes.data ? (
              <EmptyState
                icon={<CircleCheck size={16} aria-hidden />}
                title="Nothing was returned in this range."
              />
            ) : undefined
          }
        />
      </Card>
      <Breakdown
        page="returned"
        search={search}
        onSearchChange={onSearchChange}
        dimensions={["provider", "source", "sending_domain", "ip_pool"]}
        metrics={["returned_rate", "sent", "returned"]}
        columns={[
          {
            id: "sent",
            header: "Sent",
            width: 90,
            align: "end",
            cell: (r) => formatCount(value(r.values, "sent")),
          },
          {
            id: "returned",
            header: "Returned",
            width: 96,
            align: "end",
            cell: (r) => formatCount(value(r.values, "returned")),
          },
          {
            id: "rate",
            header: "Rate against 2%",
            width: 200,
            cell: (r) => {
              const rate = value(r.values, "returned_rate") ?? 0;
              return (
                <ShareBar
                  value={rate / SCALE}
                  threshold={LIMIT / SCALE}
                  tone={rate >= LIMIT ? "fail" : "neutral"}
                >
                  {`${formatPercent(rate)}%`}
                </ShareBar>
              );
            },
          },
          {
            id: "change",
            header: "Change",
            width: 110,
            align: "end",
            cell: (r) => deltaCell(r, "returned_rate", "pt", "down"),
          },
          {
            id: "trend",
            header: "Trend",
            width: 110,
            cell: (r) =>
              trendCell(r, (value(r.values, "returned_rate") ?? 0) >= LIMIT ? "fail" : "neutral"),
          },
        ]}
      />
    </MetricPage>
  );
}
