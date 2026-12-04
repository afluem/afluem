import {
  Attention,
  BarChart,
  type BarSeries,
  Button,
  Card,
  type Column,
  DataTable,
  EmptyState,
  Legend,
  Metric,
  Metrics,
  PageHeader,
  Segmented,
  Sparkline,
} from "@afluem/react";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  CircleCheck,
  CircleX,
  Clock,
  CloudOff,
  Inbox,
  RefreshCw,
  Send,
  Server,
} from "lucide-react";
import { type ReactNode, useState } from "react";
import {
  type DeliveryStats,
  type Finding,
  type ReplyStats,
  type SourceStats,
  STATS_WINDOWS,
  type StatsWindow,
} from "../api/index.ts";
import {
  anyProviderQuery,
  deliveryStatsQuery,
  findingsQuery,
  instanceQuery,
  replyStatsQuery,
  sourceStatsQuery,
} from "../queries.ts";
import { stringifySearch } from "../search.ts";
import { CONNECT_PROVIDER_PATH, providerPath } from "../settings/providers-model.ts";
import { useTitle } from "../title.ts";
import { BUCKET_LABEL, failure, namedByPeople, SOURCE_TYPE_LABEL, WINDOW_LABEL } from "./copy.ts";
import { domainPath } from "./domains-model.ts";
import { ipPath } from "./ips-model.ts";
import { MESSAGES_PATH } from "./messages-model.ts";
import { formatCount, metricPath } from "./metric-model.ts";
import {
  AXIS_EVERY,
  bucketLabel,
  bucketTitle,
  formatRate,
  type MetricModel,
  metrics,
  rate,
  replyCause,
  replyCode,
} from "./overview-model.ts";
import { placeholder } from "./placeholder.tsx";
import { QUEUES_PATH } from "./queues.tsx";
import { SendTestButton, SendTestDialog } from "./send-test.tsx";
import { webhookPath } from "./webhooks-model.ts";

const SERIES: BarSeries[] = [
  { id: "delivered", label: "Delivered", tone: "neutral" },
  { id: "deferred", label: "Deferred", tone: "warn" },
  { id: "returned", label: "Returned", tone: "fail" },
];

const METRIC_ICON: Record<MetricModel["id"], ReactNode> = {
  sent: <Send size={16} aria-hidden />,
  delivered: <CircleCheck size={16} aria-hidden />,
  deferred: <Clock size={16} aria-hidden />,
  returned: <CircleX size={16} aria-hidden />,
};

const SPARK_TONE = {
  sent: "neutral",
  delivered: "ok",
  deferred: "warn",
  returned: "fail",
} as const;

const PENDING_METRICS: MetricModel[] = [
  { id: "sent", label: "Sent", value: "-", spark: [] },
  { id: "delivered", label: "Delivered", value: "-", spark: [] },
  { id: "deferred", label: "Deferred", value: "-", spark: [] },
  { id: "returned", label: "Returned", value: "-", spark: [] },
];

/** The page where a finding is fixed, when the console has it. */
function findingAction(f: Finding) {
  const href =
    f.subject.type === "domain"
      ? domainPath(f.subject.id)
      : f.subject.type === "ip"
        ? ipPath(f.subject.name)
        : f.subject.type === "provider"
          ? QUEUES_PATH
          : f.subject.type === "webhook"
            ? webhookPath(f.subject.id)
            : f.subject.type === "connection"
              ? providerPath(f.subject.id)
              : undefined;
  if (!href) return undefined;
  return (
    <Button size="sm" render={<a href={href} />}>
      {f.subject.type === "provider" ? "Queues" : f.subject.type === "connection" ? "Open" : "Fix"}
    </Button>
  );
}

/** The page of a metric, for the same window. */
const metricHref = (window: StatsWindow, id: MetricModel["id"]) =>
  `${metricPath(id)}${stringifySearch({ window })}`;

const percentOf = (part: number, row: SourceStats) => formatRate(rate(part, row.sent));

const SOURCE_COLUMNS: Column<SourceStats>[] = [
  {
    id: "name",
    header: "Source",
    cell: (s) =>
      namedByPeople(s.source.type) ? (
        s.source.name
      ) : (
        <span className="af-mono">{s.source.name}</span>
      ),
  },
  {
    id: "type",
    header: "Kind",
    width: 140,
    cell: (s) => <span className="af-muted">{SOURCE_TYPE_LABEL[s.source.type]}</span>,
  },
  {
    id: "sent",
    header: "Sent",
    width: 90,
    align: "end",
    mono: true,
    cell: (s) => formatCount(s.sent),
  },
  {
    id: "delivered",
    header: "Delivered",
    width: 90,
    align: "end",
    mono: true,
    cell: (s) => `${percentOf(s.delivered, s)}%`,
  },
  {
    id: "returned",
    header: "Returned",
    width: 90,
    align: "end",
    mono: true,
    cell: (s) => `${percentOf(s.returned, s)}%`,
  },
];

const REPLY_COLUMNS: Column<ReplyStats>[] = [
  { id: "code", header: "Reply", width: 110, mono: true, cell: replyCode },
  { id: "cause", header: "Cause", cell: replyCause },
  {
    id: "count",
    header: "Count",
    width: 90,
    align: "end",
    mono: true,
    cell: (r) => <span className="af-muted">{formatCount(r.count)}</span>,
  },
];

function chartData(window: StatsWindow, stats: DeliveryStats) {
  return stats.buckets.map((b) => ({
    label: bucketLabel(b.start, window),
    title: bucketTitle(b.start),
    values: [b.delivered, b.deferred, b.returned],
  }));
}

export interface OverviewProps {
  window: StatsWindow;
  onWindowChange: (window: StatsWindow) => void;
}

export function Overview({ window, onWindowChange }: OverviewProps) {
  const queryClient = useQueryClient();
  const [testing, setTesting] = useState(false);
  const [delivery, sources, replies, findings] = useQueries({
    queries: [
      deliveryStatsQuery(window),
      sourceStatsQuery(window),
      replyStatsQuery(window),
      findingsQuery(),
    ],
  });
  const providers = useQuery(anyProviderQuery());
  const all = [delivery, sources, replies, findings];
  const failed = all.find((q) => q.isError && q.data === undefined)?.error;
  const refreshing = all.some((q) => q.isFetching) && all.every((q) => q.data !== undefined);

  useTitle("Overview");

  if (providers.data?.total === 0) {
    return (
      <>
        <PageHeader crumbs="Infrastructure" title="Overview" />
        <EmptyState
          icon={<Server size={16} aria-hidden />}
          title="No provider connected yet."
          action={
            <Button variant="primary" size="sm" render={<a href={CONNECT_PROVIDER_PATH} />}>
              Connect a provider
            </Button>
          }
        />
      </>
    );
  }

  const refresh = () => {
    for (const query of [
      deliveryStatsQuery(window),
      sourceStatsQuery(window),
      replyStatsQuery(window),
      findingsQuery(),
      instanceQuery(),
    ]) {
      void queryClient.invalidateQueries({ queryKey: query.queryKey });
    }
  };

  const header = (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Overview"
        description={`${WINDOW_LABEL[window]}, times in UTC.`}
        actions={
          <>
            <Segmented
              label="Range"
              value={window}
              onValueChange={onWindowChange}
              options={STATS_WINDOWS.map((value) => ({ value, label: value }))}
            />
            <Button onClick={refresh} loading={refreshing}>
              <RefreshCw size={16} aria-hidden />
              Refresh
            </Button>
            <SendTestButton onOpen={() => setTesting(true)} />
          </>
        }
      />
      <SendTestDialog open={testing} onOpenChange={setTesting} />
    </>
  );

  if (failed) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The overview did not load."
          description={failure(failed)}
          action={
            <Button size="sm" onClick={refresh}>
              <RefreshCw size={16} aria-hidden />
              Retry
            </Button>
          }
        />
      </>
    );
  }

  const stale = (q: { isPlaceholderData: boolean; isPending: boolean }) =>
    q.isPlaceholderData || q.isPending;
  const findingList = findings.data?.data ?? [];

  return (
    <>
      {header}
      <Metrics aria-busy={stale(delivery)}>
        {(delivery.data ? metrics(delivery.data) : PENDING_METRICS).map((m) => (
          <Metric
            key={m.id}
            href={delivery.data ? metricHref(window, m.id) : undefined}
            icon={METRIC_ICON[m.id]}
            label={m.label}
            value={m.value}
            unit={m.unit}
            detail={m.detail ?? "\u00a0"}
            tone={m.tone}
            spark={
              m.spark.length > 1 ? (
                <Sparkline values={m.spark} tone={SPARK_TONE[m.id]} />
              ) : (
                <svg className="af-sparkline" viewBox="0 0 84 24" aria-hidden />
              )
            }
          />
        ))}
      </Metrics>
      <Card title="Volume" aside={<Legend series={SERIES} />} aria-busy={stale(delivery)}>
        {delivery.data && delivery.data.totals.sent > 0 ? (
          <BarChart
            label={`Messages per ${BUCKET_LABEL[window]}, ${WINDOW_LABEL[window].toLowerCase()}, stacked by outcome`}
            series={SERIES}
            data={chartData(window, delivery.data)}
            every={AXIS_EVERY[window]}
          />
        ) : (
          <div className="af-chart">
            <div className="grid aspect-[4/1] place-items-center">
              {delivery.data ? (
                <EmptyState
                  icon={<Inbox size={16} aria-hidden />}
                  title="No mail in this window."
                />
              ) : null}
            </div>
          </div>
        )}
      </Card>
      <Card title="Sources" aside={<p>{window}</p>}>
        <DataTable
          bare
          label="Sources"
          columns={SOURCE_COLUMNS}
          rows={sources.data?.data ?? []}
          rowKey={(s) => `${s.source.type}:${s.source.id}`}
          rowHref={(s) => `${MESSAGES_PATH}${stringifySearch({ window, source: s.source.id })}`}
          {...(sources.data ? {} : placeholder(SOURCE_COLUMNS))}
          pending={stale(sources)}
          empty={
            sources.data ? (
              <EmptyState icon={<Inbox size={16} aria-hidden />} title="No mail in this window." />
            ) : undefined
          }
        />
      </Card>
      <div className="af-columns">
        <Card
          title="Needs attention"
          aside={
            findingList.length > 0 ? (
              <span className="af-count">{findingList.length}</span>
            ) : undefined
          }
          aria-busy={findings.isPending}
        >
          {findings.data && findingList.length === 0 ? (
            <EmptyState
              icon={<CircleCheck size={16} aria-hidden />}
              title="Nothing needs attention."
            />
          ) : (
            <Attention
              items={findingList.map((f) => ({
                id: f.id,
                tone: f.severity,
                title: f.title,
                detail: f.detail,
                action: findingAction(f),
              }))}
            />
          )}
        </Card>
        <Card title="Top reply codes" aside={<p>{window}</p>}>
          <DataTable
            bare
            label="Top reply codes"
            columns={REPLY_COLUMNS}
            rows={replies.data?.data ?? []}
            rowKey={replyCode}
            {...(replies.data ? {} : placeholder(REPLY_COLUMNS))}
            pending={stale(replies)}
            empty={
              replies.data ? (
                <EmptyState
                  icon={<Inbox size={16} aria-hidden />}
                  title="No replies in this window."
                />
              ) : undefined
            }
          />
        </Card>
      </div>
    </>
  );
}
