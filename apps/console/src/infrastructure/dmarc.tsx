import {
  type Column,
  DataTable,
  EmptyState,
  FilterChip,
  Menu,
  Metric,
  Metrics,
  PageHeader,
  Segmented,
  Status,
  Toolbar,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CircleCheck, CloudOff, Mail, ShieldAlert, ShieldCheck } from "lucide-react";
import { DMARC_WINDOWS, type DmarcReport, type DmarcSource } from "../api/index.ts";
import { dmarcReportsQuery, dmarcSourcesQuery, domainsQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import {
  changeDmarcSearch,
  type DmarcSearch,
  senderWord,
  share,
  totals,
  verdict,
} from "./dmarc-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";

const day = (iso: string) => iso.slice(0, 10);

const percent = (part: number, whole: number) => {
  const s = share(part, whole);
  return s === null ? "-" : `${formatPercent(s)}%`;
};

const SOURCE_COLUMNS: Column<DmarcSource>[] = [
  { id: "domain", header: "Domain", width: 150, mono: true, cell: (s) => s.domain },
  { id: "ip", header: "Source IP", width: 150, mono: true, cell: (s) => s.source_ip },
  {
    id: "sender",
    header: "Sender",
    width: 120,
    cell: (s) => <span className={s.ours ? undefined : "af-muted"}>{senderWord(s)}</span>,
  },
  {
    id: "result",
    header: "DMARC",
    width: 150,
    cell: (s) => {
      const v = verdict(s);
      return (
        <Status status={v.kind}>
          {v.word} {percent(s.passed, s.messages)}
        </Status>
      );
    },
  },
  {
    id: "messages",
    header: "Messages",
    width: 100,
    align: "end",
    mono: true,
    cell: (s) => formatCount(s.messages),
  },
  {
    id: "dkim",
    header: "DKIM",
    width: 80,
    align: "end",
    mono: true,
    cell: (s) => percent(s.dkim_passed, s.messages),
  },
  {
    id: "spf",
    header: "SPF",
    width: 80,
    align: "end",
    mono: true,
    cell: (s) => percent(s.spf_passed, s.messages),
  },
  {
    id: "held",
    header: "Quarantined or rejected",
    width: 120,
    align: "end",
    mono: true,
    cell: (s) => formatCount(s.quarantined + s.rejected),
  },
  {
    id: "reporters",
    header: "Reporters",
    width: 90,
    align: "end",
    mono: true,
    cell: (s) => formatCount(s.reporters),
  },
  {
    id: "seen",
    header: "Last report",
    width: 110,
    align: "end",
    mono: true,
    cell: (s) => day(s.last_seen),
  },
];

const REPORT_COLUMNS: Column<DmarcReport>[] = [
  { id: "end", header: "Day, UTC", width: 110, mono: true, cell: (r) => day(r.begin) },
  { id: "org", header: "Reporter", width: 150, cell: (r) => r.org_name },
  { id: "domain", header: "Domain", width: 150, mono: true, cell: (r) => r.domain },
  {
    id: "messages",
    header: "Messages",
    width: 100,
    align: "end",
    mono: true,
    cell: (r) => formatCount(r.messages),
  },
  {
    id: "passed",
    header: "Passed",
    width: 90,
    align: "end",
    mono: true,
    cell: (r) => percent(r.passed, r.messages),
  },
  { id: "policy", header: "Policy", mono: true, cell: (r) => `p=${r.policy}` },
];

export interface DmarcProps {
  search: DmarcSearch;
  onSearchChange: (next: DmarcSearch) => void;
}

/** Who sends as the instance's domains and whether it passes DMARC, from the reports receivers send. */
export function Dmarc({ search, onSearchChange }: DmarcProps) {
  const window = search.window ?? "7d";
  const go = (changes: Partial<DmarcSearch>) => onSearchChange(changeDmarcSearch(search, changes));
  const query = { window, domain: search.domain, limit: 500 };
  const sources = useQuery(dmarcSourcesQuery(query));
  const reports = useQuery(dmarcReportsQuery({ ...query, limit: 100 }));
  const domains = useQuery(domainsQuery());

  useTitle("DMARC");

  const domainName = (id: string) => domains.data?.data.find((d) => d.id === id)?.name ?? id;
  const data = sources.data?.data;
  const t = totals(data ?? []);
  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="DMARC"
      count={data ? formatCount(data.length) : undefined}
    />
  );

  if (sources.isError && !data) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="DMARC reports did not load."
          description={failure(sources.error)}
        />
      </>
    );
  }

  const none = data && data.length === 0;
  return (
    <>
      {header}
      <Toolbar
        end={
          <Segmented
            label="Range"
            value={window}
            onValueChange={(next) => go({ window: next })}
            options={DMARC_WINDOWS.map((value) => ({ value, label: value }))}
          />
        }
      >
        {search.domain ? (
          <FilterChip
            label="Domain"
            value={domainName(search.domain)}
            onRemove={() => go({ domain: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Domain" />} />
            <Menu.Popup align="start">
              {(domains.data?.data ?? []).map((d) => (
                <Menu.Item key={d.id} onClick={() => go({ domain: d.id })}>
                  {d.name}
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
      </Toolbar>
      <Metrics aria-busy={!data || sources.isPlaceholderData}>
        <Metric
          icon={<Mail size={16} aria-hidden />}
          label={`Messages reported, ${window}`}
          value={data ? formatCount(t.messages) : "-"}
        />
        <Metric
          icon={<CircleCheck size={16} aria-hidden />}
          label="Passed DMARC"
          value={formatPercent(share(t.passed, t.messages))}
          unit={share(t.passed, t.messages) === null ? undefined : "%"}
        />
        <Metric
          icon={
            t.failingOthers > 0 ? (
              <ShieldAlert size={16} aria-hidden />
            ) : (
              <ShieldCheck size={16} aria-hidden />
            )
          }
          label="Other sources"
          value={data ? formatCount(t.others) : "-"}
          detail={data && t.others > 0 ? `${formatCount(t.failingOthers)} failing` : undefined}
          tone={t.failingOthers > 0 ? "fail" : undefined}
        />
      </Metrics>
      <DataTable
        label="Sources"
        columns={SOURCE_COLUMNS}
        rows={data ?? []}
        rowKey={(s) => `${s.domain_id}|${s.source_ip}`}
        pending={sources.isPlaceholderData}
        {...(data ? {} : placeholder(SOURCE_COLUMNS, 6))}
        empty={
          none ? (
            <EmptyState
              icon={<Mail size={16} aria-hidden />}
              title="No DMARC reports yet."
              description="Receivers such as Gmail and Outlook send one report a day to the rua address of each domain's DMARC record, starting the day after mail goes out."
            />
          ) : undefined
        }
      />
      {none ? null : (
        <section className="af-stack" aria-labelledby="reports-heading">
          <Toolbar>
            <h2 id="reports-heading">Reports</h2>
          </Toolbar>
          <DataTable
            label="Reports"
            columns={REPORT_COLUMNS}
            rows={reports.data?.data ?? []}
            rowKey={(r) => r.id}
            pending={reports.isPlaceholderData}
            {...(reports.data ? {} : placeholder(REPORT_COLUMNS, 4))}
          />
        </section>
      )}
    </>
  );
}
