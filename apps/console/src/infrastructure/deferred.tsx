import { Attention, Button, Card, Delta, EmptyState, MetricHero, ReplySample } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CircleCheck } from "lucide-react";
import type { MetricName } from "../api/index.ts";
import { findingsQuery, metricsQuery, queueQuery, replyQuery } from "../queries.ts";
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
import { formatAge, replyCode } from "./overview-model.ts";
import { QUEUES_PATH } from "./queues.tsx";

const METRICS: MetricName[] = [
  "sent",
  "deferred",
  "deferred_rate",
  "deferral_attempts",
  "attempts_2",
  "attempts_3_5",
  "attempts_6_plus",
];

const QUEUES_HREF = QUEUES_PATH;

const lastAt = (iso?: string) => (iso ? iso.slice(11, 16) : "-");

export function Deferred({ search, onSearchChange }: MetricPageProps) {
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
  const queue = useQuery(queueQuery(filters));
  const replies = useQuery(
    replyQuery(
      { ...rangeQuery(search), ...filters, class: "deferred", samples: 1, limit: 5 },
      live,
    ),
  );
  const findings = useQuery(findingsQuery());
  const t = report.data?.totals;
  const p = report.data?.previous;
  const d = change(value(t, "deferred_rate"), value(p, "deferred_rate"), "pt");
  const providerFindings = (findings.data?.data ?? []).filter((f) => f.subject.type === "provider");

  return (
    <MetricPage
      page="deferred"
      status="deferred"
      search={search}
      onSearchChange={onSearchChange}
      error={report.error}
      updatedAt={report.dataUpdatedAt || undefined}
    >
      {providerFindings.length > 0 ? (
        <Attention
          items={providerFindings.map((f) => ({
            id: f.id,
            tone: f.severity,
            title: f.title,
            detail: f.detail,
            action: (
              <Button size="sm" render={<a href={QUEUES_HREF} />}>
                Queues
              </Button>
            ),
          }))}
        />
      ) : null}
      <MetricHero
        label="Deferred"
        value={formatPercent(value(t, "deferred_rate"))}
        unit={value(t, "deferred_rate") === null ? undefined : "%"}
        change={
          d === null ? undefined : (
            <>
              <Delta value={d} unit="pt" better="down" />
              from {formatPercent(value(p, "deferred_rate"))}%
            </>
          )
        }
        count={
          t
            ? `${formatCount(value(t, "deferred"))} of ${formatCount(value(t, "sent"))} still in queue`
            : "-"
        }
        facts={[
          { label: "Deferred attempts", value: formatCount(value(t, "deferral_attempts")) },
          {
            label: "Deferred first, then delivered",
            value: t
              ? formatCount(
                  (value(t, "attempts_2") ?? 0) +
                    (value(t, "attempts_3_5") ?? 0) +
                    (value(t, "attempts_6_plus") ?? 0),
                )
              : "-",
          },
          {
            label: "In queue now, all ranges",
            value: <a href={QUEUES_HREF}>{formatCount(queue.data?.total)}</a>,
          },
          {
            label: "Oldest in queue",
            value:
              queue.data && queue.data.oldest_seconds > 0
                ? formatAge(queue.data.oldest_seconds)
                : "-",
          },
        ]}
        aria-busy={report.isPlaceholderData || report.isPending}
      >
        <MetricChart
          report={report.data}
          metric="deferral_attempts"
          label="Deferred attempts"
          tone="warn"
          format={(v) => formatCount(Math.round(v))}
          compare={compare}
          previousLabel={previousLabel(search)}
        />
      </MetricHero>
      <Card
        title="Reasons"
        aside={
          replies.data ? <span className="af-count">{replies.data.data.length}</span> : undefined
        }
      >
        <div className="af-card-body af-stack">
          {replies.data && replies.data.data.length === 0 ? (
            <EmptyState
              icon={<CircleCheck size={16} aria-hidden />}
              title="No deferrals in this range."
            />
          ) : (
            (replies.data?.data ?? []).map((r) => (
              <ReplySample
                key={replyCode(r)}
                cause={REPLY_CATEGORY_LABEL[r.category ?? "unknown"]}
                code={replyCode(r)}
                text={r.samples?.[0]?.text ?? ""}
                meta={`${formatCount(r.count)} attempts${r.top_provider ? `, mostly ${r.top_provider.label}` : ""}, last at ${lastAt(r.last_seen_at)}`}
              />
            ))
          )}
        </div>
      </Card>
      <Breakdown
        page="deferred"
        search={search}
        onSearchChange={onSearchChange}
        dimensions={["provider", "source", "sending_domain", "ip_pool"]}
        metrics={["deferral_attempts", "sent", "deferred", "deferred_rate"]}
        columns={[
          {
            id: "sent",
            header: "Sent",
            width: 90,
            align: "end",
            cell: (r) => formatCount(value(r.values, "sent")),
          },
          {
            id: "attempts",
            header: "Deferred attempts",
            width: 140,
            align: "end",
            cell: (r) => formatCount(value(r.values, "deferral_attempts")),
          },
          {
            id: "queue",
            header: "In queue",
            width: 90,
            align: "end",
            cell: (r) => formatCount(value(r.values, "deferred")),
          },
          {
            id: "rate",
            header: "Deferred",
            width: 96,
            align: "end",
            cell: (r) => `${formatPercent(value(r.values, "deferred_rate"))}%`,
          },
          {
            id: "change",
            header: "Change",
            width: 110,
            align: "end",
            cell: (r) => deltaCell(r, "deferred_rate", "pt", "down"),
          },
          {
            id: "trend",
            header: "Trend",
            width: 110,
            cell: (r) =>
              trendCell(
                r,
                (change(
                  value(r.values, "deferred_rate"),
                  value(r.previous, "deferred_rate"),
                  "pt",
                ) ?? 0) >= 1
                  ? "fail"
                  : "neutral",
              ),
          },
        ]}
      />
    </MetricPage>
  );
}
