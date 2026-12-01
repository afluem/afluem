import {
  Button,
  Card,
  type Column,
  DataTable,
  EmptyState,
  KeyValue,
  PageHeader,
  Status,
  useLink,
} from "@afluem/react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { ArrowRight, CloudOff, Inbox } from "lucide-react";
import { useEffect } from "react";
import { ApiError, type Message, type Suppression } from "../api/index.ts";
import { messagesQuery, suppressionQuery } from "../queries.ts";
import { failure, namedByPeople } from "./copy.ts";
import {
  listHref,
  type MessagesSearch,
  messageHref,
  STATUS_KIND,
  STATUS_WORD,
  stamp,
} from "./messages-model.ts";
import { placeholder } from "./placeholder.tsx";
import { RemoveSuppression } from "./suppression-actions.tsx";
import { ReasonStatus } from "./suppressions.tsx";
import { SUPPRESSIONS_PATH, topicLabel } from "./suppressions-model.ts";

const dash = <span className="af-muted">-</span>;

const decision = (value?: "suppressed" | "not_suppressed") =>
  value === undefined ? (
    "-"
  ) : value === "suppressed" ? (
    <Status status="fail">Suppressed</Status>
  ) : (
    <Status status="ok">Not suppressed</Status>
  );

const MESSAGE_COLUMNS: Column<Message>[] = [
  { id: "subject", header: "Subject", cell: (m) => m.subject },
  {
    id: "source",
    header: "Source",
    width: 180,
    cell: (m) => (
      <span className={namedByPeople(m.source.type) ? undefined : "af-mono"}>{m.source.name}</span>
    ),
  },
  {
    id: "status",
    header: "Status",
    width: 120,
    cell: (m) => <Status status={STATUS_KIND[m.status]}>{STATUS_WORD[m.status]}</Status>,
  },
  {
    id: "created",
    header: "Sent, UTC",
    width: 150,
    align: "end",
    mono: true,
    cell: (m) => stamp(m.created_at),
  },
];

/** One suppressed address: each record that stops mail to it, and the mail it got. */
export function SuppressionPage({ recipient }: { recipient: string }) {
  const detail = useQuery(suppressionQuery(recipient));
  const d = detail.data;
  const link = useLink();
  const list: MessagesSearch = { window: "7d", q: recipient };
  const messages = useInfiniteQuery(messagesQuery(list));
  const page = messages.data?.pages[0];

  const recordColumns: Column<Suppression>[] = [
    { id: "topic", header: "Topic", width: 120, cell: (s) => topicLabel(s.topic) },
    { id: "reason", header: "Reason", width: 150, cell: (s) => <ReasonStatus reason={s.reason} /> },
    { id: "evidence", header: "Evidence", width: 190, mono: true, cell: (s) => s.evidence ?? dash },
    {
      id: "origin",
      header: "Source",
      cell: (s) =>
        s.origin ? (
          <span className={namedByPeople(s.origin.type) ? undefined : "af-mono"}>
            {s.origin.name}
          </span>
        ) : (
          dash
        ),
    },
    {
      id: "message",
      header: "Message",
      width: 140,
      mono: true,
      cell: (s) =>
        s.message_id
          ? link({
              href: messageHref(s.message_id, { window: "7d" }),
              className: "af-link",
              children: s.message_id,
            })
          : dash,
    },
    {
      id: "added",
      header: "Added, UTC",
      width: 150,
      align: "end",
      mono: true,
      cell: (s) => stamp(s.created_at),
    },
    {
      id: "expires",
      header: "Expires, UTC",
      width: 150,
      align: "end",
      mono: true,
      cell: (s) => (s.expires_at ? stamp(s.expires_at) : "Never"),
    },
    {
      id: "actions",
      header: <span className="af-sr">Actions</span>,
      width: 100,
      align: "end",
      cell: (s) => <RemoveSuppression record={s} />,
    },
  ];

  useEffect(() => {
    document.title = `${recipient} - Suppressions - afluem`;
  }, [recipient]);

  if (detail.isError && !d) {
    const notFound = detail.error instanceof ApiError && detail.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Suppressions" title={recipient} />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={notFound ? "This address is not suppressed." : "The address did not load."}
          description={notFound ? undefined : failure(detail.error)}
          action={
            <Button size="sm" render={<a href={SUPPRESSIONS_PATH} />}>
              All suppressions
            </Button>
          }
        />
      </>
    );
  }

  return (
    <>
      <PageHeader
        crumbs="Suppressions"
        title={recipient}
        actions={
          <Button render={<a href={listHref(list)} />}>
            Messages
            <ArrowRight size={16} aria-hidden />
          </Button>
        }
      />
      <Card title="Next message" padded>
        <KeyValue
          wide
          items={[
            { label: "Transactional", value: decision(d?.transactional) },
            { label: "Marketing", value: decision(d?.marketing) },
          ]}
        />
      </Card>
      <Card title="Records" aside={d ? <p>{d.records.length}</p> : undefined}>
        <DataTable
          bare
          label={`Suppression records of ${recipient}`}
          columns={recordColumns}
          rows={d?.records ?? []}
          rowKey={(s) => s.topic}
          {...(d ? {} : placeholder(recordColumns, 1))}
        />
      </Card>
      <Card title="Messages" aside={page ? <p>{`Last 7 days, ${page.total}`}</p> : undefined}>
        <DataTable
          bare
          label={`Messages to ${recipient}`}
          columns={MESSAGE_COLUMNS}
          rows={page?.data ?? []}
          rowKey={(m) => m.id}
          rowHref={(m) => messageHref(m.id, list)}
          rowNavigation
          {...(page ? {} : placeholder(MESSAGE_COLUMNS, 3))}
          empty={
            page ? (
              <EmptyState icon={<Inbox size={16} aria-hidden />} title="No message in 7 days." />
            ) : undefined
          }
        />
      </Card>
    </>
  );
}
