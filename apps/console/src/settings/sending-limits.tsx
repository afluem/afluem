import {
  Card,
  type Column,
  DataTable,
  EmptyState,
  KeyValue,
  PageHeader,
  Progress,
  Toolbar,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import type { MailboxLimit, SourceLimit } from "../api/index.ts";
import { failure, SOURCE_TYPE_LABEL } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { dash, placeholder } from "../infrastructure/placeholder.tsx";
import { sendingLimitsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";

const MAILBOX_COLUMNS: Column<MailboxLimit>[] = [
  { id: "mailbox", header: "Mailbox", width: 160, cell: (p) => p.mailbox.label },
  {
    id: "sessions",
    header: "Sessions per IP",
    width: 140,
    align: "end",
    mono: true,
    cell: (p) => `${p.sessions_in_use} of ${p.sessions}`,
  },
  {
    id: "sent",
    header: "Last minute",
    width: 110,
    align: "end",
    mono: true,
    cell: (p) => formatCount(p.sent_last_minute),
  },
];

const SOURCE_COLUMNS: Column<SourceLimit>[] = [
  {
    id: "source",
    header: "Source",
    width: 220,
    cell: (s) => <span className="af-mono">{s.source.name}</span>,
  },
  { id: "kind", header: "Kind", width: 150, cell: (s) => SOURCE_TYPE_LABEL[s.source.type] },
  {
    id: "limit",
    header: "Limit",
    width: 120,
    align: "end",
    mono: true,
    cell: (s) => (s.messages_per_hour ? `${formatCount(s.messages_per_hour)}/h` : dash),
  },
  {
    id: "sent",
    header: "Last hour",
    width: 110,
    align: "end",
    mono: true,
    cell: (s) => formatCount(s.sent_last_hour),
  },
  {
    id: "use",
    header: "Of limit",
    align: "end",
    mono: true,
    cell: (s) =>
      s.messages_per_hour ? `${Math.round((100 * s.sent_last_hour) / s.messages_per_hour)}%` : dash,
  },
];

/** The limits the instance sends under, and how much of each is in use now. */
export function SendingLimitsPage() {
  const limits = useQuery(sendingLimitsQuery());
  const l = limits.data;

  useTitle("Sending limits");

  if (limits.isError && !l) {
    return (
      <>
        <PageHeader crumbs="Settings" title="Sending limits" />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The sending limits did not load."
          description={failure(limits.error)}
        />
      </>
    );
  }

  return (
    <>
      <PageHeader crumbs="Settings" title="Sending limits" />
      <div className="af-columns">
        <Card title="Rate" padded>
          {l?.instance.messages_per_second ? (
            <Progress
              label="Messages per second"
              value={l.instance.rate_last_minute}
              max={l.instance.messages_per_second}
            />
          ) : null}
          <KeyValue
            wide
            items={[
              {
                label: "Limit",
                value: l
                  ? l.instance.messages_per_second
                    ? `${l.instance.messages_per_second}/s`
                    : "None"
                  : "-",
                mono: true,
              },
              {
                label: "Last minute",
                value: l ? `${l.instance.rate_last_minute}/s` : "-",
                mono: true,
              },
            ]}
          />
        </Card>
        <Card title="Sessions" padded>
          {l ? (
            <Progress
              label="Sessions"
              value={l.instance.sessions_in_use}
              max={l.instance.sessions}
            />
          ) : null}
          <KeyValue
            wide
            items={[
              {
                label: "Per delivery node",
                value: l ? formatCount(l.instance.sessions) : "-",
                mono: true,
              },
              {
                label: "Open now",
                value: l ? formatCount(l.instance.sessions_in_use) : "-",
                mono: true,
              },
            ]}
          />
        </Card>
      </div>
      <section className="af-stack" aria-labelledby="mailboxes-heading">
        <Toolbar>
          <h2 id="mailboxes-heading">By mailbox</h2>
        </Toolbar>
        <DataTable
          label="Limits by mailbox"
          columns={MAILBOX_COLUMNS}
          rows={l?.mailboxes ?? []}
          rowKey={(p) => p.mailbox.id}
          {...(l ? {} : placeholder(MAILBOX_COLUMNS, 7))}
        />
      </section>
      <section className="af-stack" aria-labelledby="sources-heading">
        <Toolbar>
          <h2 id="sources-heading">By source</h2>
        </Toolbar>
        <DataTable
          label="Limits by source"
          columns={SOURCE_COLUMNS}
          rows={l?.sources ?? []}
          rowKey={(s) => s.source.id}
          {...(l ? {} : placeholder(SOURCE_COLUMNS, 5))}
        />
      </section>
    </>
  );
}
