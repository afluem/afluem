import {
  AgeMatrix,
  Attention,
  Button,
  Card,
  type Column,
  DataTable,
  EmptyState,
  LiveState,
  Metric,
  Metrics,
  PageHeader,
  Status,
  useToast,
} from "@afluem/react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  CircleCheck,
  Clock,
  CloudOff,
  Hourglass,
  Inbox,
  Layers,
  Pause,
  Play,
  RefreshCw,
} from "lucide-react";
import { useEffect } from "react";
import { api, type Message, type ReplyStats } from "../api/index.ts";
import { findingsQuery, messagesQuery, queueQuery, queueRepliesQuery } from "../queries.ts";
import { failure, namedByPeople, SOURCE_TYPE_LABEL } from "./copy.ts";
import { listHref, type MessagesSearch, messageHref, stamp } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { formatAge, replyCause, replyCode } from "./overview-model.ts";
import { placeholder } from "./placeholder.tsx";
import { QUEUES_PATH } from "./queues.tsx";

const dash = <span className="af-muted">-</span>;

const REPLY_COLUMNS: Column<ReplyStats>[] = [
  { id: "code", header: "Reply", width: 120, mono: true, cell: replyCode },
  { id: "cause", header: "Cause", cell: replyCause },
  {
    id: "count",
    header: "Count",
    width: 90,
    align: "end",
    mono: true,
    cell: (r) => formatCount(r.count),
  },
  {
    id: "last",
    header: "Last seen, UTC",
    width: 150,
    align: "end",
    mono: true,
    cell: (r) => stamp(r.last_seen_at),
  },
];

const MESSAGE_COLUMNS: Column<Message>[] = [
  { id: "to", header: "To", cell: (m) => m.to },
  {
    id: "source",
    header: "Source",
    width: 180,
    cell: (m) => (
      <span
        className={namedByPeople(m.source.type) ? undefined : "af-mono"}
        title={SOURCE_TYPE_LABEL[m.source.type]}
      >
        {m.source.name}
      </span>
    ),
  },
  {
    id: "reply",
    header: "Last reply",
    width: 120,
    mono: true,
    cell: (m) => (m.last_reply ? replyCode(m.last_reply) : dash),
  },
  {
    id: "attempts",
    header: "Attempts",
    width: 90,
    align: "end",
    mono: true,
    cell: (m) => m.attempts,
  },
  {
    id: "created",
    header: "Queued, UTC",
    width: 140,
    align: "end",
    mono: true,
    cell: (m) => stamp(m.created_at),
  },
  {
    id: "next",
    header: "Next try, UTC",
    width: 140,
    align: "end",
    mono: true,
    cell: (m) =>
      m.next_attempt_at ? stamp(m.next_attempt_at) : <span className="af-muted">Paused</span>,
  },
];

const time = (iso: string) => iso.slice(11, 19);

/** One provider's part of the queue: how much waits, how long, what it answers, and each message. */
export function QueuePage({ provider }: { provider: string }) {
  const queue = useQuery(queueQuery({ provider: [provider] }));
  const replies = useQuery(queueRepliesQuery(provider));
  const findings = useQuery(findingsQuery());
  const list: MessagesSearch = { window: "7d", status: ["deferred"], provider: [provider] };
  const messages = useInfiniteQuery(messagesQuery(list));
  const q = queue.data;
  const row = q?.providers.find((p) => p.provider.id === provider);
  const label = row?.provider.label ?? provider;
  const notes = (findings.data?.data ?? []).filter(
    (f) => f.subject.type === "provider" && f.subject.id === provider,
  );
  const page = messages.data?.pages[0];
  const queryClient = useQueryClient();
  const toast = useToast();
  const paused = row?.paused_at !== undefined;
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: ["stats", "queue"] }),
      queryClient.invalidateQueries({ queryKey: ["messages"] }),
    ]);
  const fail = (title: string) => (error: Error) =>
    toast.add({ kind: "fail", title, description: error.message });
  const retry = useMutation({
    mutationFn: () => api.retryQueue(provider),
    onSuccess: (r) => {
      toast.add({
        kind: "ok",
        title: `Trying ${formatCount(r.retried)} messages to ${r.provider.label} now`,
      });
      return refresh();
    },
    onError: fail("The queue was not retried."),
  });
  const pause = useMutation({
    mutationFn: () => (paused ? api.resumeQueue(provider) : api.pauseQueue(provider)),
    onSuccess: (r) => {
      toast.add({
        kind: "ok",
        title: r.paused_at ? `Paused ${r.provider.label}` : `Resumed ${r.provider.label}`,
      });
      return refresh();
    },
    onError: fail(paused ? "The queue was not resumed." : "The queue was not paused."),
  });

  useEffect(() => {
    document.title = `${label} - Queues - afluem`;
  }, [label]);

  if ((queue.isError && !q) || (q && !row)) {
    const notFound = Boolean(q && !row);
    return (
      <>
        <PageHeader crumbs="Queues" title={label} />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={
            notFound ? "This provider is not one the instance sends to." : "The queue did not load."
          }
          description={notFound ? undefined : failure(queue.error)}
          action={
            <Button size="sm" render={<a href={QUEUES_PATH} />}>
              All queues
            </Button>
          }
        />
      </>
    );
  }

  return (
    <>
      <PageHeader
        crumbs="Queues"
        title={label}
        actions={
          <>
            {paused && row?.paused_at ? (
              <Status
                status="warn"
                icon={<Pause size={14} aria-hidden />}
              >{`Paused since ${time(row.paused_at)}`}</Status>
            ) : q ? (
              <LiveState state={queue.error ? "stale" : "live"} at={time(q.as_of)} />
            ) : null}
            <Button render={<a href={listHref(list)} />}>
              Messages
              <ArrowRight size={16} aria-hidden />
            </Button>
            <Button onClick={() => pause.mutate()} loading={pause.isPending} disabled={!row}>
              {paused ? <Play size={16} aria-hidden /> : <Pause size={16} aria-hidden />}
              {paused ? "Resume" : "Pause"}
            </Button>
            <Button
              variant="primary"
              onClick={() => retry.mutate()}
              loading={retry.isPending}
              disabled={!row || paused || row.total === 0}
            >
              <RefreshCw size={16} aria-hidden />
              Retry now
            </Button>
          </>
        }
      />
      {notes.length > 0 ? (
        <Attention
          items={notes.map((f) => ({
            id: f.id,
            tone: f.severity,
            title: f.title,
            detail: f.detail,
          }))}
        />
      ) : null}
      <Metrics aria-busy={queue.isPending}>
        <Metric
          icon={<Layers size={16} aria-hidden />}
          label="In queue"
          value={formatCount(q?.total)}
          detail={
            row ? (
              `${row.rate_per_minute.toFixed(1)}/min${row.limit_per_minute ? `, limit ${row.limit_per_minute}` : ""}`
            ) : (
              <>&nbsp;</>
            )
          }
        />
        <Metric
          icon={<Clock size={16} aria-hidden />}
          label="Oldest"
          value={q && q.oldest_seconds > 0 ? formatAge(q.oldest_seconds) : "-"}
          detail={<>&nbsp;</>}
        />
        <Metric
          icon={<RefreshCw size={16} aria-hidden />}
          label="Retrying"
          value={formatCount(q?.retrying)}
          detail={q ? `${formatCount(q.never_attempted)} not attempted yet` : <>&nbsp;</>}
        />
        <Metric
          icon={<Hourglass size={16} aria-hidden />}
          label="Expire within 24h"
          value={formatCount(q?.expiring_24h)}
          detail="then returned as 5.4.7"
        />
      </Metrics>
      <Card title="Age" aside={<p>Now</p>}>
        {q && q.total === 0 ? (
          <EmptyState icon={<CircleCheck size={16} aria-hidden />} title="Nothing is waiting." />
        ) : (
          <AgeMatrix
            label={`Messages in queue for ${label} by age`}
            rowHeader="Provider"
            columns={(q?.age_buckets ?? []).map((b) => b.label)}
            rows={
              row ? [{ id: row.provider.id, label: row.provider.label, values: row.counts }] : []
            }
            total
          />
        )}
      </Card>
      <Card title="Replies" aside={<p>4xx, last 24 hours</p>}>
        <DataTable
          bare
          label={`4xx replies from ${label}`}
          columns={REPLY_COLUMNS}
          rows={replies.data?.data ?? []}
          rowKey={replyCode}
          {...(replies.data ? {} : placeholder(REPLY_COLUMNS, 3))}
          empty={
            replies.data ? (
              <EmptyState
                icon={<Inbox size={16} aria-hidden />}
                title="No 4xx replies in 24 hours."
              />
            ) : undefined
          }
        />
      </Card>
      <Card
        title="Waiting"
        aside={
          page ? (
            <p>{`${formatCount(page.data.length)} of ${formatCount(page.total)}`}</p>
          ) : undefined
        }
      >
        <DataTable
          bare
          label={`Messages waiting for ${label}`}
          columns={MESSAGE_COLUMNS}
          rows={page?.data ?? []}
          rowKey={(m) => m.id}
          rowHref={(m) => messageHref(m.id, list)}
          rowNavigation
          {...(page ? {} : placeholder(MESSAGE_COLUMNS, 10))}
          empty={
            page ? (
              <EmptyState
                icon={<CircleCheck size={16} aria-hidden />}
                title="Nothing is waiting."
              />
            ) : undefined
          }
        />
      </Card>
    </>
  );
}
