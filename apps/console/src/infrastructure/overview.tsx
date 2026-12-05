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
  LiveState,
  Metric,
  Metrics,
  PageHeader,
  Section,
  Segmented,
  Sparkline,
  Status,
  StatusLine,
} from "@afluem/react";
import { useQueries, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, CloudOff, Inbox, RefreshCw } from "lucide-react";
import { useState } from "react";
import {
  type DeliveryStats,
  type Finding,
  type ReplyStats,
  STATS_WINDOWS,
  type StatsWindow,
} from "../api/index.ts";
import { DOCS } from "../docs.ts";
import {
  deliveryStatsQuery,
  findingsQuery,
  instanceQuery,
  queueQuery,
  replyStatsQuery,
  sourceStatsQuery,
} from "../queries.ts";
import { stringifySearch } from "../search.ts";
import { providerPath } from "../settings/providers-model.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, write } from "./api-requests.ts";
import { BUCKET_LABEL, failure, namedByPeople, WINDOW_LABEL } from "./copy.ts";
import { domainPath } from "./domains-model.ts";
import { ipPath } from "./ips-model.ts";
import { clockOf, liveState, useHeld, useLivePause } from "./live.ts";
import { MESSAGES_PATH } from "./messages-model.ts";
import { formatCount, metricPath } from "./metric-model.ts";
import {
  AXIS_EVERY,
  bucketLabel,
  bucketTitle,
  type MetricModel,
  mailStatus,
  metrics,
  replyCause,
  replyCode,
  sourceLine,
} from "./overview-model.ts";
import { placeholder } from "./placeholder.tsx";
import { QUEUES_PATH, QueueStatus, queuePath } from "./queues.tsx";
import { providerLine } from "./queues-model.ts";
import { SendTestButton, SendTestDialog } from "./send-test.tsx";
import { SetupChecklist, useSetup } from "./setup.tsx";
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

/** What the overview reads, then what it writes. */
export const overviewRequests = (window: StatsWindow) => [
  read("/v1/stats/delivery", { window }),
  read("/v1/stats/sources", { window, limit: 10 }),
  read("/v1/stats/replies", { window, limit: 5 }),
  read("/v1/findings"),
  read("/v1/stats/queue"),
  write("POST", "/v1/test-sends"),
];

export function Overview({ window, onWindowChange }: OverviewProps) {
  const queryClient = useQueryClient();
  const [testing, setTesting] = useState(false);
  const [view, setView] = useState<"replies" | "sources">("replies");
  const [allSources, setAllSources] = useState(false);
  const { paused, toggle, resume } = useLivePause();
  const live = !paused;
  const [delivery, sources, replies, findings, queue] = useQueries({
    queries: [
      deliveryStatsQuery(window, live),
      sourceStatsQuery(window, live),
      replyStatsQuery(window, live),
      findingsQuery(live),
      queueQuery({}, live),
    ],
  });
  const onboarding = useSetup();
  const all = [delivery, sources, replies, findings];
  const failed = all.find((q) => q.isError && q.data === undefined)?.error;
  const refreshing = all.some((q) => q.isFetching) && all.every((q) => q.data !== undefined);
  const updatedAt = delivery.dataUpdatedAt;
  const findingData = findings.data;
  const snapshot = useHeld(queue.data, paused);

  useTitle("Overview");

  if (onboarding && !onboarding.every((s) => s.id === "send" || s.state === "done")) {
    return (
      <>
        <PageHeader crumbs="Infrastructure" title="Overview" />
        <SetupChecklist steps={onboarding} />
      </>
    );
  }

  const refresh = () => {
    resume();
    for (const query of [
      deliveryStatsQuery(window),
      sourceStatsQuery(window),
      replyStatsQuery(window),
      findingsQuery(),
      queueQuery({}),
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
            <ApiRequestButton requests={overviewRequests(window)} />
            <Segmented
              label="Range"
              value={window}
              onValueChange={onWindowChange}
              options={STATS_WINDOWS.map((value) => ({ value, label: value }))}
            />
            {updatedAt ? (
              <LiveState
                state={liveState(paused, all.find((q) => q.isError)?.error)}
                at={clockOf(updatedAt)}
                updatedAt={updatedAt}
                onToggle={toggle}
              />
            ) : null}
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
  const findingList = findingData?.data ?? [];
  const status = findingData && snapshot ? mailStatus(findingList, snapshot) : undefined;
  const queueRows = snapshot?.providers ?? [];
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
      {status ? (
        <StatusLine status={status.status} title={status.title} detail={status.detail} />
      ) : null}
      {onboarding ? <SetupChecklist steps={onboarding} /> : null}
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
        description={
          <>
            What loses bounces, events or reputation until it is fixed.{" "}
            <a className="af-link" href={DOCS.setupToFix} target="_blank" rel="noreferrer">
              How each is fixed
            </a>
          </>
        }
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
        title="Providers"
        description="What waits for each receiving provider, and whether its queue moves."
        aria-busy={queue.isPending}
      >
        {snapshot && queueRows.length === 0 ? (
          <EmptyState
            icon={<CircleCheck size={16} aria-hidden />}
            title="Nothing is waiting."
            description="New mail goes out as it arrives."
          />
        ) : (
          <LinkList
            label="Providers"
            rows={queueRows.map((row) => ({
              id: row.provider.id,
              href: queuePath(row.provider.id),
              title: row.provider.label,
              detail: providerLine(row, snapshot?.age_buckets ?? []),
              end: <QueueStatus row={row} />,
            }))}
            footer={
              snapshot ? (
                <Button size="sm" variant="ghost" render={<a href={QUEUES_PATH} />}>
                  All queues
                  <ArrowRight size={16} aria-hidden />
                </Button>
              ) : undefined
            }
          />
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
