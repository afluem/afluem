import {
  Card,
  type Column,
  DataTable,
  EmptyState,
  KeyValue,
  PageHeader,
  Progress,
  Status,
  Toolbar,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import type { ProviderLimit, SourceLimit } from "../api/index.ts";
import { failure, namedByPeople, SOURCE_TYPE_LABEL } from "../infrastructure/copy.ts";
import { stamp } from "../infrastructure/messages-model.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { replyCode } from "../infrastructure/overview-model.ts";
import { dash, placeholder } from "../infrastructure/placeholder.tsx";
import { sendingLimitsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";

const PROVIDER_COLUMNS: Column<ProviderLimit>[] = [
  { id: "provider", header: "Provider", width: 160, cell: (p) => p.provider.label },
  {
    id: "connections",
    header: "Connections",
    width: 120,
    align: "end",
    mono: true,
    cell: (p) => `${p.connections_in_use} of ${p.connections}`,
  },
  {
    id: "rate",
    header: "Per IP",
    width: 110,
    align: "end",
    mono: true,
    cell: (p) => (p.messages_per_minute ? `${p.messages_per_minute}/min` : dash),
  },
  {
    id: "sent",
    header: "Last minute",
    width: 110,
    align: "end",
    mono: true,
    cell: (p) => formatCount(p.sent_last_minute),
  },
  {
    id: "status",
    header: "Status",
    width: 190,
    cell: (p) =>
      p.backoff ? (
        <Status status="warn">{`Backing off, ${p.backoff.messages_per_minute}/min`}</Status>
      ) : (
        <Status status="ok">Normal</Status>
      ),
  },
  {
    id: "since",
    header: "Since, UTC",
    width: 150,
    mono: true,
    cell: (p) => (p.backoff ? stamp(p.backoff.since) : dash),
  },
  {
    id: "reply",
    header: "Reply",
    mono: true,
    cell: (p) => (p.backoff ? replyCode(p.backoff.reply) : dash),
  },
];

const SOURCE_COLUMNS: Column<SourceLimit>[] = [
  {
    id: "source",
    header: "Source",
    width: 220,
    cell: (s) => (
      <span className={namedByPeople(s.source.type) ? undefined : "af-mono"}>{s.source.name}</span>
    ),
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
        <Card title="Connections" padded>
          {l ? (
            <Progress
              label="Connections"
              value={l.instance.connections_in_use}
              max={l.instance.connections}
            />
          ) : null}
          <KeyValue
            wide
            items={[
              {
                label: "Per worker",
                value: l ? formatCount(l.instance.connections) : "-",
                mono: true,
              },
              {
                label: "Open now",
                value: l ? formatCount(l.instance.connections_in_use) : "-",
                mono: true,
              },
            ]}
          />
        </Card>
      </div>
      <section className="af-stack" aria-labelledby="providers-heading">
        <Toolbar>
          <h2 id="providers-heading">By provider</h2>
        </Toolbar>
        <DataTable
          label="Limits by provider"
          columns={PROVIDER_COLUMNS}
          rows={l?.providers ?? []}
          rowKey={(p) => p.provider.id}
          {...(l ? {} : placeholder(PROVIDER_COLUMNS, 7))}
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
