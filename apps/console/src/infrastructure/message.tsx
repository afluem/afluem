import {
  Button,
  Card,
  CodeBlock,
  EmptyState,
  KeyValue,
  PageHeader,
  Panel,
  PanelSection,
  Receipt,
  type ReceiptLine,
  Segmented,
  Select,
  Status,
  Tabs,
  Timeline,
  type TimelineItem,
  Toolbar,
  useShortcut,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronUp, Clock, CloudOff } from "lucide-react";
import { useState } from "react";
import { ApiError, type MessageDetail, type Session } from "../api/index.ts";
import { MESSAGING } from "../features.ts";
import { journeyPath } from "../messaging/journeys-model.ts";
import { newsletterPath } from "../messaging/messaging-model.ts";
import { messageQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure, namedByPeople, REPLY_CATEGORY_LABEL, SOURCE_TYPE_LABEL } from "./copy.ts";
import {
  listHref,
  listQuery,
  type MessagesSearch,
  messageHref,
  STATUS_KIND,
  STATUS_WORD,
  stamp,
} from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { replyCode } from "./overview-model.ts";
import { dash } from "./placeholder.tsx";
import { observedName, SourceText } from "./source.tsx";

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
  if (MESSAGING && m.source.type === "newsletter")
    return <a href={newsletterPath(m.source.id, "report")}>{m.source.name}</a>;
  if (MESSAGING && m.source.type === "journey")
    return <a href={journeyPath(m.source.id, "report")}>{m.source.name}</a>;
  return (
    <span className={namedByPeople(m.source.type) ? undefined : "af-mono"}>{m.source.name}</span>
  );
}

const sessionTitle = (s: Session) =>
  `Attempt ${s.number}: ${s.reply ? replyCode(s.reply) : "no reply"}`;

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
          <SourceName m={m} />, {m.message_id}
        </>
      ) : (
        m.message_id
      ),
      time: stamp(m.created_at),
    },
    {
      id: "queued",
      status: m.status === "deferred" ? "waiting" : "ok",
      title: `Queued for ${m.provider.label}`,
      detail: `Pool ${m.ip_pool}, IP ${m.ip}`,
      time: stamp(m.created_at),
    },
    ...m.sessions.map((s) => ({
      id: `attempt-${s.number}`,
      status: sessionTone(s),
      title: sessionTitle(s),
      detail: `${s.reply_text}${s.next_attempt_at ? `. Next try at ${stamp(s.next_attempt_at)}.` : ""}`,
      time: stamp(s.started_at),
    })),
  ];
  if (m.status === "delivered") {
    items.push({ id: "end", status: "ok", title: "Delivered", time: stamp(m.finished_at) });
  } else if (m.status === "returned") {
    const cause = m.last_reply?.category;
    items.push({
      id: "end",
      status: "fail",
      title: cause === "expired" ? "Returned: queue lifetime ran out" : "Returned",
      detail: cause && cause !== "expired" ? REPLY_CATEGORY_LABEL[cause] : undefined,
      time: stamp(m.finished_at),
    });
  } else {
    items.push({
      id: "end",
      status: "pending",
      title: "Next attempt",
      detail: `Returned if not delivered by ${stamp(m.expires_at)}`,
      time: stamp(m.next_attempt_at),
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

function Sessions({ sessions }: { sessions: Session[] }) {
  const [picked, setPicked] = useState<string | null>(null);
  const last = String(sessions.length);
  const value = picked && Number(picked) <= sessions.length ? picked : last;
  const session = sessions[Number(value) - 1];
  if (!session) return null;
  return (
    <section className="af-stack" aria-labelledby="session-heading">
      <Toolbar
        end={
          sessions.length === 1 ? undefined : sessions.length <= 4 ? (
            <Segmented
              label="Attempt"
              value={value}
              onValueChange={setPicked}
              options={sessions.map((s) => ({ value: String(s.number), label: String(s.number) }))}
            />
          ) : (
            <Select aria-label="Attempt" value={value} onChange={(e) => setPicked(e.target.value)}>
              {sessions.map((s) => (
                <option key={s.number} value={s.number}>
                  {`Attempt ${s.number}, ${stamp(s.started_at)}`}
                </option>
              ))}
            </Select>
          )
        }
      >
        <h2 id="session-heading">Session</h2>
      </Toolbar>
      <Receipt
        title={`Attempt ${session.number}`}
        target={session.mx}
        lines={receiptLines(session)}
        total
      />
    </section>
  );
}

function Facts({ m }: { m: MessageDetail }) {
  const last = m.sessions[m.sessions.length - 1];
  return (
    <Panel label="Message facts">
      <PanelSection title="Message">
        <KeyValue
          wide
          items={[
            { label: "Id", value: m.id, mono: true },
            { label: "From", value: m.from },
            { label: "To", value: m.to },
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
                <>
                  <SourceName m={m} />, {SOURCE_TYPE_LABEL[m.source.type]}
                </>
              ) : (
                <SourceName m={m} />
              ),
            },
          ]}
        />
      </PanelSection>
      <PanelSection title="Delivery">
        <KeyValue
          wide
          items={[
            { label: "Provider", value: m.provider.label },
            { label: "MX", value: last?.mx ?? "-", mono: true },
            { label: "IP", value: `${m.ip}, ${m.ip_pool}`, mono: true },
            { label: "TLS", value: last?.tls ?? "None", mono: true },
            { label: "DKIM", value: m.dkim_domain ? `d=${m.dkim_domain}` : "-", mono: true },
            ...(m.status === "deferred"
              ? [
                  { label: "Next try", value: stamp(m.next_attempt_at), mono: true },
                  { label: "Gives up", value: stamp(m.expires_at), mono: true },
                ]
              : [{ label: "Finished", value: stamp(m.finished_at), mono: true }]),
          ]}
        />
      </PanelSection>
    </Panel>
  );
}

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

  if (message.isError && !m) {
    const notFound = message.error instanceof ApiError && message.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Messages" title={id} mono />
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
        crumbs="Messages"
        title={m?.to ?? "-"}
        actions={
          <>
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
      <Tabs
        label="Message"
        current={tab}
        tabs={[
          { id: "timeline", label: "Timeline", href: messageHref(id, search) },
          { id: "headers", label: "Headers", href: messageHref(id, search, "headers") },
        ]}
      />
      {!m ? (
        <div aria-busy="true" className="af-split af-split--narrow">
          <Card title="-" className="af-paper">
            <div className="h-64" />
          </Card>
        </div>
      ) : tab === "headers" ? (
        <CodeBlock
          title="Headers"
          code={m.headers.map((h) => `${h.name}: ${h.value}`).join("\n")}
          copy
        />
      ) : (
        <div className="af-split af-split--narrow" aria-busy={message.isPlaceholderData}>
          <div className="af-stack af-stack--loose">
            <Card
              className="af-paper"
              title={m.subject || "(no subject)"}
              aside={
                <Status
                  status={STATUS_KIND[m.status]}
                  icon={m.status === "deferred" ? <Clock size={14} aria-hidden /> : undefined}
                >
                  {STATUS_WORD[m.status]}
                </Status>
              }
            >
              <Timeline items={timeline(m)} />
            </Card>
            {m.sessions.length > 0 ? <Sessions key={m.id} sessions={m.sessions} /> : null}
          </div>
          <Facts m={m} />
        </div>
      )}
    </>
  );
}
