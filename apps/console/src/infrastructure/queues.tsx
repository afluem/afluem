import {
  AgeMatrix,
  Attention,
  Button,
  EmptyState,
  LinkList,
  LiveState,
  Metric,
  Metrics,
  PageHeader,
  Section,
  ShareBar,
  Status,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, Clock, CloudOff, Pause } from "lucide-react";
import type { QueueProviderRow } from "../api/index.ts";
import { findingsQuery, queueQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read } from "./api-requests.ts";
import { failure } from "./copy.ts";
import { liveState, useHeld, useLivePause } from "./live.ts";
import { MESSAGES_PATH } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { formatAge } from "./overview-model.ts";
import { providerLine, queueState, queueSummary, rateLine } from "./queues-model.ts";

export const QUEUES_PATH = "/infrastructure/queues";

export const queuePath = (provider: string) => `${QUEUES_PATH}/${provider}`;

const time = (iso: string) => iso.slice(11, 19);

/** The state of a provider's queue as a status. */
export function QueueStatus({ row }: { row: QueueProviderRow }) {
  const s = queueState(row);
  return (
    <Status
      status={s.kind}
      icon={
        row.paused_at ? (
          <Pause size={14} aria-hidden />
        ) : row.total > 0 ? (
          <Clock size={14} aria-hidden />
        ) : undefined
      }
    >
      {s.word}
    </Status>
  );
}

function Rate({ row }: { row: QueueProviderRow }) {
  const share = row.limit_per_minute ? row.rate_per_minute / row.limit_per_minute : 0;
  return (
    <span className="hidden w-[220px] sm:block">
      {row.limit_per_minute ? (
        <ShareBar value={share} tone={share > 0.85 ? "warn" : "neutral"}>
          {rateLine(row)}
        </ShareBar>
      ) : (
        <span className="af-mono text-ink-muted">{rateLine(row)}</span>
      )}
    </span>
  );
}

/** What waits in the queue now: how much, how old, for which provider, and how fast it may go out. */
/** What the queues page reads. */
export const queuesRequests = () => [read("/v1/stats/queue"), read("/v1/findings")];

export function Queues() {
  const live = useLivePause();
  const queue = useQuery(queueQuery({}, !live.paused));
  const findings = useQuery(findingsQuery());
  const q = useHeld(queue.data, live.paused);
  const updatedAt = useHeld(queue.dataUpdatedAt, live.paused);
  const providerFindings = (findings.data?.data ?? []).filter((f) => f.subject.type === "provider");
  const providers = q?.providers ?? [];
  const waiting = providers.filter((row) => row.total > 0);
  const buckets = q?.age_buckets ?? [];

  useTitle("Queues");

  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="Queues"
      description={q ? queueSummary(q.total, waiting.length) : "\u00a0"}
      actions={
        <>
          <ApiRequestButton requests={queuesRequests()} />
          {q ? (
            <LiveState
              state={liveState(live.paused, queue.error)}
              at={time(q.as_of)}
              updatedAt={updatedAt}
              onToggle={live.toggle}
            />
          ) : null}
          <Button render={<a href={`${MESSAGES_PATH}?window=7d&status=deferred`} />}>
            Deferred messages
            <ArrowRight size={16} aria-hidden />
          </Button>
        </>
      }
    />
  );

  if (queue.isError && !q) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Queues did not load."
          description={failure(queue.error)}
        />
      </>
    );
  }

  return (
    <>
      {header}
      {providerFindings.length > 0 ? (
        <Attention
          items={providerFindings.map((f) => ({
            id: f.id,
            tone: f.severity,
            title: f.title,
            detail: f.detail,
          }))}
        />
      ) : null}
      <Metrics aria-busy={queue.isPending}>
        <Metric
          label="In queue"
          value={formatCount(q?.total)}
          detail={q ? `${formatCount(waiting.length)} providers` : "\u00a0"}
        />
        <Metric
          label="Oldest"
          value={q && q.oldest_seconds > 0 ? formatAge(q.oldest_seconds) : "-"}
          detail={"\u00a0"}
        />
        <Metric
          label="Retrying"
          value={formatCount(q?.retrying)}
          detail={q ? `${formatCount(q.never_attempted)} not attempted yet` : "\u00a0"}
        />
        <Metric
          label="Expire within 24h"
          value={formatCount(q?.expiring_24h)}
          detail="then returned as 5.4.7"
        />
      </Metrics>
      <Section
        title="Providers"
        description="What waits for each receiving provider, and what it takes a minute against its limit over the last 10 minutes."
      >
        {q && providers.length === 0 ? (
          <EmptyState
            icon={<CircleCheck size={16} aria-hidden />}
            title="Nothing is waiting."
            description="New mail goes out as it arrives."
          />
        ) : (
          <LinkList
            label="Providers"
            aria-busy={!q}
            navigation
            rows={providers.map((row) => ({
              id: row.provider.id,
              href: queuePath(row.provider.id),
              title: row.provider.label,
              detail: providerLine(row, buckets),
              end: (
                <span className="inline-flex items-center gap-6">
                  <QueueStatus row={row} />
                  <Rate row={row} />
                </span>
              ),
            }))}
          />
        )}
      </Section>
      {q && q.total > 0 ? (
        <Section title="Age" description="How long the messages for each provider have waited.">
          <AgeMatrix
            label="Messages in queue by provider and age"
            rowHeader="Provider"
            columns={buckets.map((b) => b.label)}
            rows={waiting.map((row) => ({
              id: row.provider.id,
              label: row.paused_at ? `${row.provider.label}, paused` : row.provider.label,
              values: row.counts,
            }))}
            total
          />
        </Section>
      ) : null}
    </>
  );
}
