import {
  AgeMatrix,
  Alert,
  Attention,
  Button,
  type Column,
  DataTable,
  EmptyState,
  LinkList,
  LiveState,
  Metric,
  Metrics,
  PageHeader,
  Section,
  Timestamp,
  useToast,
} from "@afluem/react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, CircleCheck, CloudOff, Inbox, Pause, Play, RefreshCw } from "lucide-react";
import { api, type ReplyStats } from "../api/index.ts";
import {
  findingsQuery,
  messagesQuery,
  PAGE_SIZE,
  QUEUE_REPLIES,
  queueQuery,
  queueRepliesQuery,
  useAdmin,
} from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, segment, write } from "./api-requests.ts";
import { errorText, failure } from "./copy.ts";
import { liveState, useLivePause } from "./live.ts";
import { listHref, type MessagesSearch, messageHref, stamp } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { formatAge, replyCause, replyCode } from "./overview-model.ts";
import { placeholder } from "./placeholder.tsx";
import { QUEUES_PATH, QueueStatus } from "./queues.tsx";
import { nextTry, rateLine, waitingLine } from "./queues-model.ts";
import { SourceText } from "./source.tsx";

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
    cell: (r) =>
      r.last_seen_at ? <Timestamp value={r.last_seen_at}>{stamp(r.last_seen_at)}</Timestamp> : "-",
  },
];

const WAITING: MessagesSearch = { window: "7d", status: ["deferred"] };

/** What a mailbox's queue page reads, then what its actions write. */
export const queueRequests = (mailbox: string, paused: boolean) => [
  read("/v1/stats/queue", { mailbox }),
  read("/v1/stats/replies", { ...QUEUE_REPLIES, mailbox }),
  read("/v1/messages", { ...WAITING, mailbox, limit: PAGE_SIZE }),
  read("/v1/findings"),
  write("POST", `/v1/queues/${segment(mailbox)}/retry`),
  write("POST", `/v1/queues/${segment(mailbox)}/${paused ? "resume" : "pause"}`),
];

const time = (iso: string) => iso.slice(11, 19);

/** One mailbox's part of the queue: how much waits, how long, what it answers, and each message. */
export function QueuePage({ mailbox }: { mailbox: string }) {
  const live = useLivePause();
  const admin = useAdmin();
  const queue = useQuery(queueQuery({ mailbox: [mailbox] }, !live.paused));
  const replies = useQuery(queueRepliesQuery(mailbox, !live.paused));
  const findings = useQuery(findingsQuery());
  const list: MessagesSearch = { ...WAITING, mailbox: [mailbox] };
  const messages = useInfiniteQuery(messagesQuery(list));
  const q = queue.data;
  const row = q?.mailboxes.find((p) => p.mailbox.id === mailbox);
  const label = row?.mailbox.label ?? mailbox;
  const notes = (findings.data?.data ?? []).filter(
    (f) => f.subject.type === "mailbox" && f.subject.id === mailbox,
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
    toast.add({ kind: "fail", title, description: errorText(error) });
  const retry = useMutation({
    mutationFn: () => api.retryQueue(mailbox),
    onSuccess: (r) => {
      toast.add({
        kind: "ok",
        title: `Trying ${formatCount(r.retried)} messages to ${r.mailbox.label} now`,
      });
      return refresh();
    },
    onError: fail("The queue was not retried."),
  });
  const pause = useMutation({
    mutationFn: () => (paused ? api.resumeQueue(mailbox) : api.pauseQueue(mailbox)),
    onSuccess: (r) => {
      toast.add({
        kind: "ok",
        title: r.paused_at ? `Paused ${r.mailbox.label}` : `Resumed ${r.mailbox.label}`,
      });
      return refresh();
    },
    onError: fail(paused ? "The queue was not resumed." : "The queue was not paused."),
  });

  useTitle(`${label} - Queues`);

  const back = { label: "Queues", href: QUEUES_PATH };

  if ((queue.isError && !q) || (q && !row)) {
    const notFound = Boolean(q && !row);
    return (
      <>
        <PageHeader
          back={back}
          title={label}
          actions={<ApiRequestButton requests={queueRequests(mailbox, false)} />}
        />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={
            notFound ? "This mailbox is not one the instance sends to." : "The queue did not load."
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

  const waiting = page?.data ?? [];

  return (
    <>
      <PageHeader
        back={back}
        title={label}
        sticky
        status={row ? <QueueStatus row={row} /> : null}
        description={
          q ? (
            <LiveState
              state={liveState(live.paused, queue.error)}
              at={time(q.computed_at)}
              updatedAt={queue.dataUpdatedAt}
              onToggle={live.toggle}
            />
          ) : (
            "\u00a0"
          )
        }
        stickyAction={
          <Button
            size="sm"
            variant="primary"
            onClick={() => retry.mutate()}
            loading={retry.isPending}
            disabled={!admin || !row || paused || row.total === 0}
          >
            Retry now
          </Button>
        }
        actions={
          <>
            <ApiRequestButton requests={queueRequests(mailbox, paused)} />
            <Button render={<a href={listHref(list)} />}>
              Messages
              <ArrowRight size={16} aria-hidden />
            </Button>
            <Button
              onClick={() => pause.mutate()}
              loading={pause.isPending}
              disabled={!admin || !row}
            >
              {paused ? <Play size={16} aria-hidden /> : <Pause size={16} aria-hidden />}
              {paused ? "Resume" : "Pause"}
            </Button>
            <Button
              variant="primary"
              onClick={() => retry.mutate()}
              loading={retry.isPending}
              disabled={!admin || !row || paused || row.total === 0}
            >
              <RefreshCw size={16} aria-hidden />
              Retry now
            </Button>
          </>
        }
      />
      {paused && row?.paused_at ? (
        <Alert tone="warn" title={`${label} is paused since ${time(row.paused_at)} UTC.`}>
          {`No attempt is made while it is paused; ${formatCount(row.total)} ${row.total === 1 ? "message waits" : "messages wait"} and their lifetimes keep running. Resume to send them.`}
        </Alert>
      ) : null}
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
          label="In queue"
          value={formatCount(q?.total)}
          detail={row ? rateLine(row) : "\u00a0"}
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
        title="Why it waits"
        description={`The 4xx replies from ${label} in the last 24 hours, the most frequent first.`}
      >
        <DataTable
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
      </Section>
      {q && q.total > 0 && row ? (
        <Section title="Age" description={`How long the messages for ${label} have waited.`}>
          <AgeMatrix
            label={`Messages in queue for ${label} by age`}
            rowHeader="Mailbox"
            columns={q.age_buckets.map((b) => b.label)}
            rows={[{ id: row.mailbox.id, label: row.mailbox.label, values: row.counts }]}
            total
          />
        </Section>
      ) : null}
      <Section
        title="Waiting"
        description="The newest first. Each opens the message with every attempt and its SMTP session."
      >
        {page && waiting.length === 0 ? (
          <EmptyState icon={<CircleCheck size={16} aria-hidden />} title="Nothing is waiting." />
        ) : (
          <LinkList
            label={`Messages waiting for ${label}`}
            aria-busy={!page}
            navigation
            rows={waiting.map((m) => ({
              id: m.id,
              href: messageHref(m.id, list),
              title: m.to,
              detail: (
                <>
                  <SourceText m={m} />
                  {`, ${waitingLine(m)}`}
                </>
              ),
              end: <span className="af-mono text-ink-muted">{nextTry(m)}</span>,
            }))}
            footer={
              page && page.total > 0 ? (
                <span className="flex w-full items-center justify-between gap-4">
                  <span className="af-mono text-ink-muted">{`${formatCount(waiting.length)} of ${formatCount(page.total)}`}</span>
                  {page.total > waiting.length ? (
                    <Button size="sm" render={<a href={listHref(list)} />}>
                      {`All ${formatCount(page.total)} in Messages`}
                      <ArrowRight size={16} aria-hidden />
                    </Button>
                  ) : null}
                </span>
              ) : undefined
            }
          />
        )}
      </Section>
    </>
  );
}
