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
  Status,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, Clock, CloudOff, Pause } from "lucide-react";
import type { QueueMailboxRow } from "../api/index.ts";
import { findingsQuery, queueQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read } from "./api-requests.ts";
import { failure } from "./copy.ts";
import { liveState, useHeld, useLivePause } from "./live.ts";
import { MESSAGES_PATH } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { formatAge } from "./overview-model.ts";
import { mailboxLine, queueState, queueSummary, rateLine } from "./queues-model.ts";

export const QUEUES_PATH = "/infrastructure/queues";

export const queuePath = (mailbox: string) => `${QUEUES_PATH}/${mailbox}`;

const time = (iso: string) => iso.slice(11, 19);

/** The state of a mailbox's queue as a status. */
export function QueueStatus({ row }: { row: QueueMailboxRow }) {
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

function Rate({ row }: { row: QueueMailboxRow }) {
  return <span className="af-mono hidden w-[220px] text-ink-muted sm:block">{rateLine(row)}</span>;
}

/** What waits in the queue now: how much, how old, for which mailbox, and how fast it may go out. */
/** What the queues page reads. */
export const queuesRequests = () => [read("/v1/stats/queue"), read("/v1/findings")];

export function Queues() {
  const live = useLivePause();
  const queue = useQuery(queueQuery({}, !live.paused));
  const findings = useQuery(findingsQuery());
  const q = useHeld(queue.data, live.paused);
  const updatedAt = useHeld(queue.dataUpdatedAt, live.paused);
  const mailboxFindings = (findings.data?.data ?? []).filter((f) => f.subject.type === "mailbox");
  const mailboxes = q?.mailboxes ?? [];
  const waiting = mailboxes.filter((row) => row.total > 0);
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
              at={time(q.computed_at)}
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
      {mailboxFindings.length > 0 ? (
        <Attention
          items={mailboxFindings.map((f) => ({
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
          detail={q ? `${formatCount(waiting.length)} mailboxes` : "\u00a0"}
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
        title="Mailboxes"
        description="What waits for each mailbox, and what it took a minute over the last 10 minutes."
      >
        {q && mailboxes.length === 0 ? (
          <EmptyState
            icon={<CircleCheck size={16} aria-hidden />}
            title="Nothing is waiting."
            description="New mail goes out as it arrives."
          />
        ) : (
          <LinkList
            label="Mailboxes"
            aria-busy={!q}
            navigation
            rows={mailboxes.map((row) => ({
              id: row.mailbox.id,
              href: queuePath(row.mailbox.id),
              title: row.mailbox.label,
              detail: mailboxLine(row, buckets),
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
        <Section title="Age" description="How long the messages for each mailbox have waited.">
          <AgeMatrix
            label="Messages in queue by mailbox and age"
            rowHeader="Mailbox"
            columns={buckets.map((b) => b.label)}
            rows={waiting.map((row) => ({
              id: row.mailbox.id,
              label: row.paused_at ? `${row.mailbox.label}, paused` : row.mailbox.label,
              values: row.counts,
            }))}
            total
          />
        </Section>
      ) : null}
    </>
  );
}
