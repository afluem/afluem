import {
  Alert,
  Button,
  Card,
  CodeBlock,
  DisclosureList,
  EmptyState,
  KeyValue,
  Metric,
  Metrics,
  PageHeader,
  Receipt,
  type ReceiptLine,
  Section,
  Status,
  Timeline,
  type TimelineItem,
  useShortcut,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, ChevronDown, ChevronUp, Clock, CloudOff } from "lucide-react";
import {
  ApiError,
  type EngagementEvent,
  type EngagementMachine,
  type MessageDetail,
  type Session,
} from "../api/index.ts";
import { messageQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, segment } from "./api-requests.ts";
import { failure, REPLY_CATEGORY_LABEL, SOURCE_TYPE_LABEL } from "./copy.ts";
import {
  listHref,
  listQuery,
  type MessagesSearch,
  messageHref,
  messageIssue,
  STATUS_KIND,
  STATUS_WORD,
  stamp,
} from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { replyCode } from "./overview-model.ts";
import { dash } from "./placeholder.tsx";
import { queuePath } from "./queues.tsx";
import { observedName, SourceText } from "./source.tsx";
import { when } from "./when.tsx";

export interface MessageProps {
  id: string;
  tab: "timeline" | "headers";
  search: MessagesSearch;
  onNavigate: (href: string) => void;
}

const sessionTone = (s: Session): TimelineItem["status"] => {
  const code = s.reply?.code ?? 0;
  if (code >= 500) return "fail";
  if (code >= 200 && code < 300) return "ok";
  return "warn";
};

function SourceName({ m }: { m: MessageDetail }) {
  if (!m.source) return <SourceText m={m} />;
  return <span className="af-mono">{m.source.name}</span>;
}

const sessionTitle = (s: Session) =>
  `Attempt ${s.number}: ${s.reply ? replyCode(s.reply) : "no reply"}`;

const MACHINE: Record<EngagementMachine, string> = {
  apple_mpp: "Apple Mail Privacy Protection",
  scanner: "a link scanner",
  prefetch: "a prefetch",
};

/** One open or click: who made it, as far as the request tells, and the link. */
export function engagementItem(e: EngagementEvent, k: number): TimelineItem {
  const who = e.machine ? `By ${MACHINE[e.machine]}` : (e.user_agent ?? "");
  const where = e.ip ? `, from ${e.ip}` : "";
  return {
    id: `${e.type}-${k}`,
    status: e.machine ? "waiting" : "ok",
    title: e.type === "opened" ? "Opened" : `Clicked link ${(e.link ?? 0) + 1}`,
    detail:
      e.type === "clicked" ? (
        <>
          <span className="af-mono break-all">{e.url}</span>. {who}
          {where}
        </>
      ) : (
        `${who}${where}`
      ),
    time: when(e.occurred_at),
  };
}

function timeline(m: MessageDetail): TimelineItem[] {
  const items: TimelineItem[] = [
    {
      id: "accepted",
      status: "ok",
      title: m.source
        ? `Accepted from ${SOURCE_TYPE_LABEL[m.source.type]}`
        : `Read from ${observedName(m) ?? "a provider"}`,
      detail: m.source ? (
        <>
          <SourceName m={m} />, {m.header_message_id}
        </>
      ) : (
        m.header_message_id
      ),
      time: when(m.created_at),
    },
    {
      id: "queued",
      status: m.status === "deferred" ? "waiting" : "ok",
      title: `Queued for ${m.mailbox.label}`,
      detail: `Pool ${m.ip_pool}, IP ${m.ip}`,
      time: when(m.created_at),
    },
    ...m.sessions.map((s) => ({
      id: `attempt-${s.number}`,
      status: sessionTone(s),
      title: sessionTitle(s),
      detail: `${s.reply_text}${s.next_attempt_at ? `. Next try at ${stamp(s.next_attempt_at)}.` : ""}`,
      time: when(s.started_at),
    })),
  ];
  if (m.status === "delivered") {
    items.push({ id: "end", status: "ok", title: "Delivered", time: when(m.finished_at) });
    const events = m.engagement?.events ?? [];
    items.push(...[...events].reverse().map(engagementItem));
  } else if (m.status === "returned") {
    const cause = m.last_reply?.category;
    items.push({
      id: "end",
      status: "fail",
      title: cause === "expired" ? "Returned: queue lifetime ran out" : "Returned",
      detail: cause && cause !== "expired" ? REPLY_CATEGORY_LABEL[cause] : undefined,
      time: when(m.finished_at),
    });
  } else {
    items.push({
      id: "end",
      status: "pending",
      title: "Next attempt",
      detail: `Returned if not delivered by ${stamp(m.expires_at)}`,
      time: when(m.next_attempt_at),
    });
  }
  return items;
}

export const receiptLines = (s: Session): ReceiptLine[] =>
  s.transcript.map((line, k) => ({
    from: line.from,
    text: line.text,
    ms: line.ms,
    ...(k === s.transcript.length - 2 && s.reply && s.reply.code >= 400
      ? {
          notes: [
            {
              text:
                s.reply.code >= 500
                  ? "returned"
                  : `deferred${s.next_attempt_at ? `, next try at ${stamp(s.next_attempt_at)}` : ""}`,
              tone: s.reply.code >= 500 ? ("fail" as const) : ("warn" as const),
            },
          ],
        }
      : {}),
  }));

function Facts({ m }: { m: MessageDetail }) {
  const last = m.sessions[m.sessions.length - 1];
  return (
    <div className="af-columns">
      <Card title="Message" padded>
        <KeyValue
          items={[
            { label: "Id", value: m.id, mono: true, copy: true },
            { label: "From", value: m.from, copy: true },
            { label: "To", value: m.to, copy: true },
            {
              label: "Size",
              value:
                m.size_bytes === undefined
                  ? dash
                  : `${formatCount(Math.round(m.size_bytes / 1000))} KB`,
              mono: true,
            },
            {
              label: "Source",
              value: m.source ? (
                <span>
                  <SourceName m={m} />, {SOURCE_TYPE_LABEL[m.source.type]}
                </span>
              ) : (
                <SourceName m={m} />
              ),
            },
          ]}
        />
      </Card>
      <Card title="Delivery" padded>
        <KeyValue
          items={[
            {
              label: "Mailbox",
              value: <a href={queuePath(m.mailbox.id)}>{m.mailbox.label}</a>,
            },
            { label: "MX", value: last?.mx ?? "-", mono: true, copy: Boolean(last?.mx) },
            {
              label: "IP",
              value: m.ip ? `${m.ip}, ${m.ip_pool}` : "-",
              mono: true,
              copy: m.ip ?? false,
            },
            { label: "TLS", value: last?.tls ?? "None", mono: true },
            {
              label: "DKIM",
              value: m.dkim_domain ? `d=${m.dkim_domain}` : "-",
              mono: true,
              copy: m.dkim_domain ?? false,
            },
          ]}
        />
      </Card>
    </div>
  );
}

/** The three numbers under the title: when it came in, how many tries, and when it ended or tries next. */
function Numbers({ m }: { m?: MessageDetail }) {
  const n = m?.sessions.length ?? 0;
  const last = m?.sessions.at(-1);
  const at = (iso?: string) => when(iso, iso ? stamp(iso).slice(6) : undefined);
  const day = (iso?: string) => (iso ? `${stamp(iso).slice(0, 5)}, UTC` : "\u00a0");
  const end =
    m?.status === "deferred"
      ? {
          label: "Next try",
          value: at(m.next_attempt_at),
          detail: m.expires_at ? `gives up ${stamp(m.expires_at).slice(0, 11)} UTC` : "\u00a0",
        }
      : {
          label: m?.status === "returned" ? "Returned" : "Delivered",
          value: at(m?.finished_at),
          detail: day(m?.finished_at),
        };
  return (
    <Metrics aria-busy={!m}>
      <Metric label="Accepted" value={at(m?.created_at)} detail={day(m?.created_at)} />
      <Metric
        label="Attempts"
        value={m ? formatCount(n) : "-"}
        detail={
          !m
            ? "\u00a0"
            : n === 0
              ? "none yet"
              : m.status === "deferred"
                ? n === 1
                  ? "deferred"
                  : "all deferred"
                : last?.reply
                  ? `last ${replyCode(last.reply)}`
                  : "\u00a0"
        }
      />
      <Metric label={end.label} value={end.value} detail={end.detail} />
      {m?.engagement ? (
        <Metric
          label="Opens and clicks"
          value={`${formatCount(m.engagement.opens)} / ${formatCount(m.engagement.clicks)}`}
          detail={
            m.engagement.opened_at
              ? `first open ${stamp(m.engagement.opened_at).slice(6)}`
              : "no open by a person"
          }
        />
      ) : null}
    </Metrics>
  );
}

const sessionKind = (s: Session) => {
  const code = s.reply?.code ?? 0;
  return code >= 500 ? "fail" : code >= 200 && code < 300 ? "ok" : "warn";
};

/** One message: what happened to it, step by step, and each SMTP session as it went. */
export function Message({ id, tab, search, onNavigate }: MessageProps) {
  const message = useQuery(messageQuery(id, listQuery(search)));
  const m = message.data;
  const neighbors = m?.id === id ? m.neighbors : undefined;
  const previous = neighbors?.previous_id
    ? messageHref(neighbors.previous_id, search, tab === "headers" ? "headers" : undefined)
    : undefined;
  const next = neighbors?.next_id
    ? messageHref(neighbors.next_id, search, tab === "headers" ? "headers" : undefined)
    : undefined;

  useShortcut({
    keys: "j",
    description: "Next message",
    group: "Message",
    run: () => next && onNavigate(next),
  });
  useShortcut({
    keys: "k",
    description: "Previous message",
    group: "Message",
    run: () => previous && onNavigate(previous),
  });

  useTitle(`${m?.to ?? "Message"}`);

  const back = { label: "Messages", href: listHref(search) };
  const requestButton = (
    <ApiRequestButton requests={[read(`/v1/messages/${segment(id)}`, listQuery(search))]} />
  );
  const issue = m ? messageIssue(m) : undefined;

  if (message.isError && !m) {
    const notFound = message.error instanceof ApiError && message.error.status === 404;
    return (
      <>
        <PageHeader back={back} title={id} mono actions={requestButton} />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={
            notFound ? "This message is not in the last 14 days." : "The message did not load."
          }
          description={notFound ? undefined : failure(message.error)}
          action={
            <Button size="sm" render={<a href={listHref(search)} />}>
              Back to the list
            </Button>
          }
        />
      </>
    );
  }

  return (
    <>
      <PageHeader
        back={back}
        title={m?.to ?? "-"}
        sticky
        status={
          m ? (
            <Status
              status={STATUS_KIND[m.status]}
              icon={m.status === "deferred" ? <Clock size={14} aria-hidden /> : undefined}
            >
              {STATUS_WORD[m.status]}
            </Status>
          ) : null
        }
        description={m ? m.subject || "(no subject)" : "\u00a0"}
        actions={
          <>
            {requestButton}
            {neighbors ? (
              <span className="af-mono af-muted">{`${formatCount(neighbors.position)}${neighbors.capped && neighbors.position > neighbors.total ? "+" : ""} of ${formatCount(neighbors.total)}${neighbors.capped ? "+" : ""}`}</span>
            ) : null}
            <Button
              iconOnly
              aria-label="Previous message"
              disabled={!previous}
              render={previous ? (props) => <a {...props} href={previous} /> : undefined}
            >
              <ChevronUp size={16} aria-hidden />
            </Button>
            <Button
              iconOnly
              aria-label="Next message"
              disabled={!next}
              render={next ? (props) => <a {...props} href={next} /> : undefined}
            >
              <ChevronDown size={16} aria-hidden />
            </Button>
          </>
        }
      />
      {m && issue ? (
        <Alert
          tone={issue.tone}
          title={issue.title}
          action={
            m.status === "deferred" ? (
              <Button size="sm" render={<a href={queuePath(m.mailbox.id)} />}>
                {`${m.mailbox.label} queue`}
                <ArrowRight size={16} aria-hidden />
              </Button>
            ) : undefined
          }
        >
          {issue.text}
        </Alert>
      ) : null}
      <Numbers m={m} />
      <Section title="What happened" description="Each step, in UTC." aria-busy={!m}>
        {m ? <Timeline items={timeline(m)} /> : null}
      </Section>
      {m && m.sessions.length > 0 ? (
        <Section
          title="Sessions"
          description="What each attempt sent and what the receiver answered."
        >
          <DisclosureList
            key={m.id}
            items={m.sessions.map((s, k) => ({
              id: String(s.number),
              title: sessionTitle(s),
              detail: `${stamp(s.started_at)} UTC, ${s.mx}`,
              end: (
                <Status status={sessionKind(s)}>
                  {sessionKind(s) === "ok"
                    ? "Accepted"
                    : sessionKind(s) === "fail"
                      ? "Refused"
                      : "Deferred"}
                </Status>
              ),
              defaultOpen: k === m.sessions.length - 1 && m.status !== "delivered",
              children: (
                <Receipt
                  title={`Attempt ${s.number}`}
                  target={s.mx}
                  lines={receiptLines(s)}
                  total
                />
              ),
            }))}
          />
        </Section>
      ) : null}
      {m ? (
        <Section title="Details" description="Who sent it, and how it was sent.">
          <Facts m={m} />
        </Section>
      ) : null}
      {m ? (
        <DisclosureList
          items={[
            {
              id: "headers",
              title: "Headers",
              detail: `The message headers as sent, ${formatCount(m.headers.length)} lines`,
              defaultOpen: tab === "headers",
              children: (
                <CodeBlock
                  title="Headers"
                  code={m.headers.map((h) => `${h.name}: ${h.value}`).join("\n")}
                  copy
                />
              ),
            },
          ]}
        />
      ) : null}
    </>
  );
}
