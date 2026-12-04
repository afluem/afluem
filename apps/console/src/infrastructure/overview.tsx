import {
  Alert,
  Attention,
  BarChart,
  type BarSeries,
  Button,
  Card,
  type Column,
  DataTable,
  EmptyState,
  Legend,
  LinkList,
  Metric,
  Metrics,
  PageHeader,
  Section,
  Segmented,
  Sparkline,
  Status,
} from "@afluem/react";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, CloudOff, Inbox, RefreshCw, Server } from "lucide-react";
import { useState } from "react";
import {
  type DeliveryStats,
  type Finding,
  type ReplyStats,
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
import { BUCKET_LABEL, failure, namedByPeople, WINDOW_LABEL } from "./copy.ts";
import { domainPath } from "./domains-model.ts";
import { ipPath } from "./ips-model.ts";
import { MESSAGES_PATH } from "./messages-model.ts";
import { formatCount, metricPath } from "./metric-model.ts";
import {
  AXIS_EVERY,
  bucketLabel,
  bucketTitle,
  type MetricModel,
  metrics,
  replyCause,
  replyCode,
  sourceLine,
} from "./overview-model.ts";
import { placeholder } from "./placeholder.tsx";
import { queuePath } from "./queues.tsx";
import { SendTestButton, SendTestDialog } from "./send-test.tsx";
import { webhookPath } from "./webhooks-model.ts";

const SERIES: BarSeries[] = [
  { id: "delivered", label: "Delivered", tone: "neutral" },
  { id: "deferred", label: "Deferred", tone: "warn" },
  { id: "returned", label: "Returned", tone: "fail" },
];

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
function findingHref(f: Finding): string | undefined {
  if (f.subject.type === "domain") return domainPath(f.subject.id);
  if (f.subject.type === "ip") return ipPath(f.subject.name);
  if (f.subject.type === "provider") return queuePath(f.subject.id);
  if (f.subject.type === "webhook") return webhookPath(f.subject.id);
  if (f.subject.type === "connection") return providerPath(f.subject.id);
  return undefined;
}

const FINDING_STATUS = {
  fail: { kind: "fail", word: "Failing" },
  warn: { kind: "warn", word: "Warning" },
} as const;

/** The page of a metric, for the same window. */
const metricHref = (window: StatsWindow, id: MetricModel["id"]) =>
  `${metricPath(id)}${stringifySearch({ window })}`;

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
  const [view, setView] = useState<"replies" | "sources">("replies");
  const [allSources, setAllSources] = useState(false);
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
  const delivering = findingList.filter((f) => f.subject.type === "provider");
  const setup = findingList.filter((f) => f.subject.type !== "provider");
  const linked = setup.filter((f) => findingHref(f));
  const unlinked = setup.filter((f) => !findingHref(f));
  const sourceRows = sources.data?.data ?? [];
  const replyRows = (replies.data?.data ?? []).filter((r) => r.code >= 300);
  const accepted = (replies.data?.data ?? [])
    .filter((r) => r.code < 300)
    .reduce((n, r) => n + r.count, 0);
  const shownSources = allSources ? sourceRows : sourceRows.slice(0, 5);

  return (
    <>
      {header}
      {delivering.map((f) => (
        <Alert
          key={f.id}
          tone={f.severity}
          title={f.title}
          action={
            <Button size="sm" render={<a href={queuePath(f.subject.id)} />}>
              Open queue
              <ArrowRight size={16} aria-hidden />
            </Button>
          }
        >
          {f.detail}
        </Alert>
      ))}
      <Metrics aria-busy={stale(delivery)}>
        {(delivery.data ? metrics(delivery.data) : PENDING_METRICS).map((m) => (
          <Metric
            key={m.id}
            href={delivery.data ? metricHref(window, m.id) : undefined}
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
      <Section
        title="Setup to fix"
        description="What loses bounces, events or reputation until it is fixed."
        aria-busy={findings.isPending}
      >
        {findings.data && setup.length === 0 ? (
          <EmptyState
            icon={<CircleCheck size={16} aria-hidden />}
            title="Nothing needs attention."
          />
        ) : (
          <>
            <LinkList
              label="Setup to fix"
              rows={linked.map((f) => ({
                id: f.id,
                href: findingHref(f) ?? "",
                title: <span className="whitespace-normal">{f.title}</span>,
                detail: f.detail,
                end: (
                  <Status status={FINDING_STATUS[f.severity].kind}>
                    {FINDING_STATUS[f.severity].word}
                  </Status>
                ),
              }))}
            />
            {unlinked.length > 0 ? (
              <Attention
                items={unlinked.map((f) => ({
                  id: f.id,
                  tone: f.severity,
                  title: f.title,
                  detail: f.detail,
                }))}
              />
            ) : null}
          </>
        )}
      </Section>
      <Section
        title={view === "replies" ? "Why mail waits or returns" : "Sources"}
        description={
          view === "replies"
            ? `The replies other than 250, ${WINDOW_LABEL[window].toLowerCase()}${accepted > 0 ? `; ${formatCount(accepted)} were accepted` : ""}.`
            : `Where mail came from, ${WINDOW_LABEL[window].toLowerCase()}. Each opens its messages.`
        }
        aside={
          <Segmented
            label="Show"
            value={view}
            onValueChange={(next) => setView(next as "replies" | "sources")}
            options={[
              { value: "replies", label: "Replies" },
              { value: "sources", label: "Sources" },
            ]}
          />
        }
      >
        {view === "replies" ? (
          <DataTable
            label="Top reply codes"
            columns={REPLY_COLUMNS}
            rows={replyRows}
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
        ) : sources.data && sourceRows.length === 0 ? (
          <EmptyState icon={<Inbox size={16} aria-hidden />} title="No mail in this window." />
        ) : (
          <LinkList
            label="Sources"
            aria-busy={stale(sources)}
            rows={shownSources.map((src) => ({
              id: `${src.source.type}:${src.source.id}`,
              href: `${MESSAGES_PATH}${stringifySearch({ window, source: src.source.id })}`,
              title: src.source.name,
              mono: !namedByPeople(src.source.type),
              detail: sourceLine(src),
              end: (
                <span className="af-mono text-ink-muted">{`${formatCount(src.sent)} sent`}</span>
              ),
            }))}
            footer={
              sourceRows.length > 5 ? (
                <Button size="sm" variant="ghost" onClick={() => setAllSources(!allSources)}>
                  {allSources ? "Show fewer" : `Show all ${sourceRows.length} sources`}
                </Button>
              ) : undefined
            }
          />
        )}
      </Section>
    </>
  );
}
