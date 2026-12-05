import {
  type Column,
  DataTable,
  EmptyState,
  Metric,
  Metrics,
  PageHeader,
  Segmented,
  Status,
  Toolbar,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CircleCheck, CloudOff, Lock, Mail } from "lucide-react";
import { DMARC_WINDOWS } from "../api/index.ts";
import { tlsReportsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read } from "./api-requests.ts";
import { failure } from "./copy.ts";
import { share } from "./dmarc-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";
import {
  reportRows,
  type TlsReportRow,
  type TlsReportsSearch,
  tlsTotals,
} from "./tls-reports-model.ts";

const COLUMNS: Column<TlsReportRow>[] = [
  { id: "day", header: "Day, UTC", width: 110, mono: true, cell: (r) => r.day },
  { id: "org", header: "Reporter", width: 150, cell: (r) => r.org },
  { id: "domain", header: "Policy domain", width: 200, mono: true, cell: (r) => r.domain },
  { id: "type", header: "Policy", width: 130, mono: true, cell: (r) => r.type },
  {
    id: "sessions",
    header: "Sessions",
    width: 100,
    align: "end",
    mono: true,
    cell: (r) => formatCount(r.sessions),
  },
  {
    id: "failed",
    header: "Failed",
    width: 110,
    cell: (r) =>
      r.failed > 0 ? (
        <Status status="fail">{formatCount(r.failed)}</Status>
      ) : (
        <Status status="ok">None</Status>
      ),
  },
  { id: "results", header: "Failure", mono: true, cell: (r) => r.results || "-" },
];

export interface TlsReportsProps {
  search: TlsReportsSearch;
  onSearchChange: (next: TlsReportsSearch) => void;
}

/** The TLS reports senders send about mail to the instance's own inbound: whether they could use TLS as its MTA-STS policy asks. */
export function TlsReports({ search, onSearchChange }: TlsReportsProps) {
  const window = search.window ?? "7d";
  const reports = useQuery(tlsReportsQuery({ window, limit: 500 }));

  useTitle("TLS reports");

  const data = reports.data?.data;
  const rows = reportRows(data ?? []);
  const t = tlsTotals(data ?? []);
  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="TLS reports"
      count={data ? formatCount(data.length) : undefined}
      actions={<ApiRequestButton requests={[read("/v1/tlsrpt/reports", { window, limit: 500 })]} />}
    />
  );

  if (reports.isError && !data) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="TLS reports did not load."
          description={failure(reports.error)}
        />
      </>
    );
  }

  const failedShare = share(t.failed, t.sessions);
  return (
    <>
      {header}
      <Toolbar
        end={
          <Segmented
            label="Range"
            value={window}
            onValueChange={(next) => onSearchChange(next === "7d" ? {} : { window: next })}
            options={DMARC_WINDOWS.map((value) => ({ value, label: value }))}
          />
        }
      />
      <Metrics aria-busy={!data || reports.isPlaceholderData}>
        <Metric
          icon={<Mail size={16} aria-hidden />}
          label={`Sessions reported, ${window}`}
          value={data ? formatCount(t.sessions) : "-"}
        />
        <Metric
          icon={
            t.failed > 0 ? <Lock size={16} aria-hidden /> : <CircleCheck size={16} aria-hidden />
          }
          label="Failed TLS"
          value={formatPercent(failedShare)}
          unit={failedShare === null ? undefined : "%"}
          detail={data && t.failed > 0 ? `${formatCount(t.failed)} sessions` : undefined}
          tone={t.failed > 0 ? "fail" : undefined}
        />
        <Metric
          icon={<Lock size={16} aria-hidden />}
          label="Reporters"
          value={data ? formatCount(t.reporters) : "-"}
        />
      </Metrics>
      <DataTable
        label="TLS reports"
        columns={COLUMNS}
        rows={rows}
        rowKey={(r) => r.id}
        pending={reports.isPlaceholderData}
        {...(data ? {} : placeholder(COLUMNS, 6))}
        empty={
          data && data.length === 0 ? (
            <EmptyState
              icon={<Lock size={16} aria-hidden />}
              title="No TLS reports yet."
              description="Senders that support TLS reporting send one report a day to tlsrpt@ the instance's hostname once the _smtp._tls records in Settings > Instance and each domain are published."
            />
          ) : undefined
        }
      />
    </>
  );
}
