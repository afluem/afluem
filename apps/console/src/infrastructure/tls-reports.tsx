import {
  Alert,
  Button,
  type Column,
  DataTable,
  DisclosureList,
  EmptyState,
  Metric,
  Metrics,
  PageHeader,
  Section,
  Segmented,
  Status,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, CloudOff, Lock } from "lucide-react";
import { DMARC_WINDOWS } from "../api/index.ts";
import { instanceSettingsQuery, tlsReportsQuery } from "../queries.ts";
import { INSTANCE_SETTINGS_PATH } from "../settings/settings-model.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read } from "./api-requests.ts";
import { failure } from "./copy.ts";
import { share } from "./dmarc-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";
import {
  type FailureRow,
  failureRows,
  failureWords,
  type ReporterRow,
  reporterRows,
  reportRows,
  type TlsReportRow,
  type TlsReportsSearch,
  tlsTotals,
} from "./tls-reports-model.ts";
import { when } from "./when.tsx";

const sessionsWord = (n: number) => `${formatCount(n)} ${n === 1 ? "session" : "sessions"}`;

const REPORTER_COLUMNS: Column<ReporterRow>[] = [
  { id: "org", header: "Reporter", cell: (r) => r.org },
  {
    id: "sessions",
    header: "Sessions",
    width: 110,
    align: "end",
    mono: true,
    cell: (r) => formatCount(r.sessions),
  },
  {
    id: "failed",
    header: "Failed",
    width: 140,
    cell: (r) =>
      r.failed > 0 ? (
        <Status status="fail">{sessionsWord(r.failed)}</Status>
      ) : (
        <Status status="ok">None</Status>
      ),
  },
  {
    id: "last",
    header: "Last report, UTC",
    width: 170,
    align: "end",
    mono: true,
    cell: (r) => when(r.last),
  },
];

const FAILURE_COLUMNS: Column<FailureRow>[] = [
  { id: "type", header: "Failure", mono: true, cell: (r) => r.type },
  { id: "host", header: "Host", width: 200, mono: true, cell: (r) => r.host },
  {
    id: "from",
    header: "Sending IP",
    width: 140,
    mono: true,
    cell: (r) => r.sendingIp ?? "-",
  },
  {
    id: "sessions",
    header: "Sessions",
    width: 100,
    align: "end",
    mono: true,
    cell: (r) => formatCount(r.sessions),
  },
  {
    id: "last",
    header: "Last, UTC",
    width: 150,
    align: "end",
    mono: true,
    cell: (r) => when(r.last),
  },
];

const REPORT_COLUMNS: Column<TlsReportRow>[] = [
  { id: "day", header: "Day, UTC", width: 110, mono: true, cell: (r) => r.day },
  { id: "org", header: "Reporter", width: 150, cell: (r) => r.org },
  { id: "domain", header: "Policy domain", width: 200, mono: true, cell: (r) => r.domain },
  { id: "type", header: "Policy", width: 90, mono: true, cell: (r) => r.type },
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
  const settings = useQuery(instanceSettingsQuery());

  useTitle("TLS reports");

  const data = reports.data?.data;
  const t = tlsTotals(data ?? []);
  const failures = failureRows(data ?? []);
  const reporters = reporterRows(data ?? []);
  const sts = settings.data?.mta_sts;
  const range = window === "30d" ? "30 days" : "7 days";
  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="TLS reports"
      description={`What senders reported about TLS to this instance's inbound, the last ${range}.`}
      actions={
        <>
          <ApiRequestButton requests={[read("/v1/tlsrpt/reports", { window, limit: 500 })]} />
          <Segmented
            label="Range"
            value={window}
            onValueChange={(next) => onSearchChange(next === "7d" ? {} : { window: next })}
            options={DMARC_WINDOWS.map((value) => ({ value, label: value }))}
          />
        </>
      }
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

  const worst = failures[0];
  const succeeded = share(t.sessions - t.failed, t.sessions);
  const toSettings = (
    <Button size="sm" render={<a href={INSTANCE_SETTINGS_PATH} />}>
      Instance settings
      <ArrowRight size={16} aria-hidden />
    </Button>
  );

  return (
    <>
      {header}
      {worst ? (
        <Alert
          tone="fail"
          title={`${sessionsWord(t.failed)} could not use TLS: ${failureWords(worst.type)} on ${worst.host}.`}
          action={toSettings}
        >
          {`${worst.reporters.join(" and ")} reported it, the last time on ${worst.last.slice(5, 10)} UTC.${
            sts?.mode === "enforce"
              ? " The policy enforces TLS, so those senders did not deliver."
              : sts?.mode === "testing"
                ? " The policy is in testing, so those senders delivered anyway."
                : ""
          }`}
        </Alert>
      ) : data && sts?.mode === "testing" && t.sessions > 0 ? (
        <Alert tone="info" title="MTA-STS is in testing mode." action={toSettings}>
          {`No session failed TLS in the last ${range}. Senders report failures but still deliver in testing; switch the policy to enforce once a month shows none.`}
        </Alert>
      ) : null}
      {data && data.length === 0 ? null : (
        <Metrics aria-busy={!data || reports.isPlaceholderData}>
          <Metric
            label="Sessions"
            value={data ? formatCount(t.sessions) : "-"}
            detail={
              data
                ? `from ${formatCount(t.reporters)} ${t.reporters === 1 ? "reporter" : "reporters"}`
                : " "
            }
          />
          <Metric
            label="Succeeded"
            value={formatPercent(succeeded)}
            unit={succeeded === null ? undefined : "%"}
            detail={" "}
          />
          <Metric
            label="Failed"
            value={data ? formatCount(t.failed) : "-"}
            detail={
              data
                ? t.failureTypes === 0
                  ? "no failure"
                  : `${formatCount(t.failureTypes)} ${t.failureTypes === 1 ? "failure type" : "failure types"}`
                : " "
            }
            tone={t.failed > 0 ? "fail" : undefined}
          />
          <Metric
            label="MTA-STS"
            value={sts ? sts.mode : "-"}
            detail={settings.data ? `mta-sts.${settings.data.hostname}` : " "}
          />
        </Metrics>
      )}
      {data && data.length === 0 ? (
        <EmptyState
          icon={<Lock size={16} aria-hidden />}
          title="No TLS reports yet."
          description="Senders that support TLS reporting send one report a day to tlsrpt@ the instance's hostname once the _smtp._tls records in Settings > Instance and each domain are published."
        />
      ) : (
        <>
          <Section
            title="Reporters"
            description="Each organization that sent TLS reports, and what it saw."
          >
            <DataTable
              label="Reporters"
              columns={REPORTER_COLUMNS}
              rows={reporters}
              rowKey={(r) => r.org}
              pending={reports.isPlaceholderData}
              {...(data ? {} : placeholder(REPORTER_COLUMNS, 2))}
            />
          </Section>
          <Section
            title="Failures by type"
            description="Why a session could not use TLS, at which host, the most sessions first."
          >
            <DataTable
              label="Failures by type"
              columns={FAILURE_COLUMNS}
              rows={failures}
              rowKey={(r) => r.id}
              pending={reports.isPlaceholderData}
              {...(data ? {} : placeholder(FAILURE_COLUMNS, 2))}
              empty={
                data ? (
                  <EmptyState
                    icon={<Lock size={16} aria-hidden />}
                    title={`No session failed TLS in the last ${range}.`}
                  />
                ) : undefined
              }
            />
          </Section>
          <DisclosureList
            items={[
              {
                id: "reports",
                title: "Every report",
                detail: data
                  ? `${formatCount(data.length)} ${data.length === 1 ? "report" : "reports"}, one row per report and policy, the newest first`
                  : "\u00a0",
                children: (
                  <DataTable
                    bare
                    label="TLS reports"
                    columns={REPORT_COLUMNS}
                    rows={reportRows(data ?? [])}
                    rowKey={(r) => r.id}
                    pending={reports.isPlaceholderData}
                    {...(data ? {} : placeholder(REPORT_COLUMNS, 6))}
                  />
                ),
              },
            ]}
          />
        </>
      )}
    </>
  );
}
