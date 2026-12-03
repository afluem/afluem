import { type Column, DataTable, EmptyState, PageHeader, Status } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { Clock, CloudOff, Globe } from "lucide-react";
import type { Domain, RecordKind } from "../api/index.ts";
import { domainsQuery, metricsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import { DOMAIN_STATUS, domainPath, RECORD_LABEL, RECORD_WORD } from "./domains-model.ts";
import { formatCount } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";
import { AddDomain } from "./setup-actions.tsx";

const KINDS: RecordKind[] = [
  "spf",
  "dkim",
  "dmarc",
  "return_path",
  "tracking",
  "mta_sts",
  "mta_sts_host",
  "tls_rpt",
  "dmarc_report",
];

const time = (iso?: string) => (iso ? `${iso.slice(11, 16)} UTC` : "-");

function columns(
  sent: (name: string) => number | undefined,
  kinds: RecordKind[],
): Column<Domain>[] {
  return [
    { id: "name", header: "Domain", mono: true, cell: (d) => d.name },
    {
      id: "status",
      header: "Status",
      width: 150,
      cell: (d) => (
        <Status
          status={DOMAIN_STATUS[d.status].kind}
          icon={d.status === "pending" ? <Clock size={14} aria-hidden /> : undefined}
        >
          {DOMAIN_STATUS[d.status].word}
        </Status>
      ),
    },
    ...kinds.map((kind) => ({
      id: kind,
      header: RECORD_LABEL[kind],
      width: 116,
      cell: (d: Domain) => {
        const r = d.records.find((x) => x.kind === kind);
        if (!r) return null;
        return (
          <Status
            status={r.state === "pending" ? "info" : r.severity}
            icon={r.state === "pending" ? <Clock size={14} aria-hidden /> : undefined}
          >
            {RECORD_WORD[r.state]}
          </Status>
        );
      },
    })),
    {
      id: "sent",
      header: "Sent, 24h",
      width: 96,
      align: "end",
      mono: true,
      cell: (d) => formatCount(sent(d.name) ?? 0),
    },
    {
      id: "checked",
      header: "Checked",
      width: 96,
      align: "end",
      mono: true,
      cell: (d) => time(d.checked_at),
    },
  ];
}

/** Every domain the instance sends from and whether its DNS is ready. */
export function Domains({ onAdded }: { onAdded?: (id: string) => void } = {}) {
  const domains = useQuery(domainsQuery());
  const volume = useQuery(
    metricsQuery({ window: "24h", metrics: ["sent"], group_by: "sending_domain", limit: 50 }, true),
  );
  const sent = (name: string) =>
    volume.data?.rows.find((r) => r.key?.id === name)?.values.sent ?? undefined;
  const shown = domains.data?.data.length
    ? KINDS.filter((k) => domains.data.data.some((d) => d.records.some((r) => r.kind === k)))
    : KINDS;
  const cols = columns((name) => (volume.data ? (sent(name) ?? 0) : undefined), shown);

  useTitle("Domains");

  const data = domains.data?.data;
  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Domains"
        count={data ? formatCount(data.length) : undefined}
        actions={<AddDomain onAdded={onAdded} />}
      />
      {domains.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Domains did not load."
          description={failure(domains.error)}
        />
      ) : (
        <DataTable
          label="Domains"
          columns={cols}
          rows={data ?? []}
          rowKey={(d) => d.id}
          rowHref={(d) => domainPath(d.id)}
          rowNavigation
          {...(data ? {} : placeholder(cols, 4))}
          empty={
            data ? (
              <EmptyState icon={<Globe size={16} aria-hidden />} title="No domains yet." />
            ) : undefined
          }
        />
      )}
    </>
  );
}
