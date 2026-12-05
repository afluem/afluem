import {
  Alert,
  AlertMark,
  BarChart,
  type BarSeries,
  Button,
  Card,
  type Column,
  DataTable,
  type DataTableSubRow,
  EmptyState,
  LoadMore,
  Menu,
  Metric,
  Metrics,
  PageHeader,
  RankedBars,
  ShareBar,
  Status,
  Tabs,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, CloudOff, Mail } from "lucide-react";
import { type CSSProperties, useState } from "react";
import {
  DMARC_WINDOWS,
  type DmarcClass,
  type DmarcReport,
  type DmarcSource,
} from "../api/index.ts";
import {
  dmarcReportsQuery,
  dmarcSeriesQuery,
  dmarcSourcesQuery,
  domainsQuery,
} from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read } from "./api-requests.ts";
import { failure } from "./copy.ts";
import {
  CLASS_HELP,
  CLASS_LABEL,
  changeDmarcSearch,
  DEFAULT_TAB,
  DMARC_CLASSES,
  DMARC_VIEWS,
  type DmarcSearch,
  type DmarcView,
  disposition,
  dmarcHref,
  fixText,
  groupSources,
  groupsIn,
  rankBy,
  rateTone,
  reportedDays,
  type SourceGroup,
  share,
  shortDay,
  THREAT_TEXT,
  tabCounts,
  unprotected,
} from "./dmarc-model.ts";
import { domainPath } from "./domains-model.ts";
import { RANKED_NEUTRAL } from "./ds-interim.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";

const day = (iso: string) => iso.slice(0, 10);

const percent = (part: number, whole: number) => {
  const s = share(part, whole);
  return s === null ? "-" : `${formatPercent(s)}%`;
};

const SERIES: BarSeries[] = [
  { id: "compliant", label: "Compliant", tone: "neutral" },
  { id: "forwarded", label: "Forwarded", tone: "faint" },
  { id: "noncompliant", label: "Non-compliant", tone: "warn" },
  { id: "threat", label: "Threat", tone: "fail" },
];

const VIEW_LABEL: Record<DmarcView, string> = {
  source: "Sending source",
  domain: "Domain",
  reporter: "Reporter",
};

const REPORT_STEP = 20;

const RANKED_ROWS = 6;

const WINDOW_LABEL = { "7d": "Last 7 days", "30d": "Last 30 days" } as const;

const TONE_TEXT = { neutral: "text-ink-muted", warn: "text-warn", fail: "text-fail" } as const;

function Rate({ part, whole }: { part: number; whole: number }) {
  return (
    <span className={`af-mono ${TONE_TEXT[rateTone(share(part, whole))]}`}>
      {percent(part, whole)}
    </span>
  );
}

function aligned(part: number, whole: number) {
  const rate = share(part, whole);
  return (
    <ShareBar value={rate ?? 0} tone={rateTone(rate)}>
      {percent(part, whole)}
    </ShareBar>
  );
}

function sourceColumns(tab: DmarcClass): Column<SourceGroup>[] {
  return [
    {
      id: "source",
      header: "Source",
      mono: false,
      cell: (g) => <span className={g.kind === "unknown" ? "af-mono" : undefined}>{g.name}</span>,
      detail: (g) => g.detail,
    },
    { id: "domain", header: "Domain", width: 190, mono: true, cell: (g) => g.domain },
    {
      id: "messages",
      header: "Messages",
      width: 110,
      align: "end",
      mono: true,
      cell: (g) => formatCount(g.classes[tab]),
    },
    {
      id: "spf",
      header: "SPF aligned",
      width: 170,
      cell: (g) => aligned(g.spfPassed, g.messages),
    },
    {
      id: "dkim",
      header: "DKIM aligned",
      width: 170,
      cell: (g) => aligned(g.dkimPassed, g.messages),
    },
    {
      id: "reporters",
      header: "Reporters",
      width: 100,
      align: "end",
      mono: true,
      cell: (g) => formatCount(g.reporters),
    },
  ];
}

function ptrLine(s: DmarcSource) {
  if (!s.ptr) return <small className="af-mono text-fail">no PTR record</small>;
  return (
    <small className="af-mono truncate text-ink-muted">
      {s.ptr_confirmed ? s.ptr : `${s.ptr}, not confirmed`}
    </small>
  );
}

function subRows(g: SourceGroup, tab: DmarcClass): DataTableSubRow[] {
  return g.sources
    .filter((s) => s.classes[tab] > 0)
    .map((s) => {
      const held = disposition(s);
      return {
        key: s.source_ip,
        cells: {
          source: (
            <span className="grid min-w-0 leading-tight">
              <span className="af-mono">{s.source_ip}</span>
              {ptrLine(s)}
            </span>
          ),
          domain: tab === "compliant" ? null : <Status status={held.kind}>{held.word}</Status>,
          messages: formatCount(s.classes[tab]),
          spf: <Rate part={s.spf_passed} whole={s.messages} />,
          dkim: <Rate part={s.dkim_passed} whole={s.messages} />,
          reporters: formatCount(s.reporters),
        },
      };
    });
}

function note(g: SourceGroup, tab: DmarcClass) {
  if (tab === "noncompliant" && g.fix) {
    return (
      <>
        <b>To fix</b>
        <span className="min-w-0 flex-1">{fixText(g.fix, g)}</span>
        {g.fix === "instance" ? (
          <Button render={<a href={domainPath(g.domainId)} />}>Open {g.domain}</Button>
        ) : null}
      </>
    );
  }
  if (tab === "threat") {
    return (
      <>
        <b>Not in the catalog</b>
        <span className="min-w-0 flex-1">{THREAT_TEXT}</span>
      </>
    );
  }
  return null;
}

const REPORT_COLUMNS: Column<DmarcReport>[] = [
  { id: "end", header: "Day, UTC", width: 110, mono: true, cell: (r) => day(r.begin) },
  { id: "org", header: "Reporter", width: 150, cell: (r) => r.org_name },
  { id: "domain", header: "Domain", width: 170, mono: true, cell: (r) => r.domain },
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
  const tab = search.tab ?? DEFAULT_TAB;
  const view = search.view ?? "source";
  const go = (changes: Partial<DmarcSearch>) => onSearchChange(changeDmarcSearch(search, changes));
  const query = { window, domain: search.domain };
  const sources = useQuery(dmarcSourcesQuery({ ...query, limit: 500 }));
  const series = useQuery(dmarcSeriesQuery(query));
  const reports = useQuery(dmarcReportsQuery({ ...query, limit: 500 }));
  const domains = useQuery(domainsQuery());
  const [open, setOpen] = useState<Set<string>>(() => new Set());
  const [reportRows, setReportRows] = useState(REPORT_STEP);
  const today = new Date().toISOString().slice(0, 10);

  useTitle("DMARC");

  const domainName = (id: string) => domains.data?.data.find((d) => d.id === id)?.name ?? id;
  const data = sources.data;
  const groups = groupSources(data?.data ?? []);
  const counts = tabCounts(groups);
  const rows = groupsIn(groups, tab);
  const totals = data?.totals;
  const messages = totals
    ? totals.compliant + totals.forwarded + totals.noncompliant + totals.threat
    : 0;
  const known = groups.filter((g) => g.kind === "known");
  const knownNames = new Set(known.map((g) => g.name));
  const toFix = new Set(known.filter((g) => g.classes.noncompliant > 0).map((g) => g.name));
  const threatSources = groups.filter((g) => g.classes.threat > 0).length;
  const ranked = rankBy(view, groups, reports.data?.data ?? []);
  const top = ranked[0]?.messages ?? 0;
  const warnings = unprotected(groups, reports.data?.data ?? []);

  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="DMARC"
      description={`${WINDOW_LABEL[window]} of aggregate reports, by the day each report ends, in UTC.`}
      actions={
        <>
          <ApiRequestButton
            requests={[
              read("/v1/dmarc/sources", { ...query, limit: 500 }),
              read("/v1/dmarc/series", query),
              read("/v1/dmarc/reports", { ...query, limit: 500 }),
            ]}
          />
          <Menu.Root>
            <Menu.Trigger render={<Button />}>
              {search.domain ? domainName(search.domain) : "All domains"}
              <ChevronDown size={16} aria-hidden />
            </Menu.Trigger>
            <Menu.Popup align="end">
              <Menu.RadioGroup
                value={search.domain ?? ""}
                onValueChange={(value: string) => go({ domain: value || undefined })}
              >
                <Menu.RadioItem closeOnClick value="">
                  All domains
                </Menu.RadioItem>
                {(domains.data?.data ?? []).map((d) => (
                  <Menu.RadioItem closeOnClick key={d.id} value={d.id}>
                    {d.name}
                  </Menu.RadioItem>
                ))}
              </Menu.RadioGroup>
            </Menu.Popup>
          </Menu.Root>
          <Menu.Root>
            <Menu.Trigger render={<Button />}>
              {WINDOW_LABEL[window]}
              <ChevronDown size={16} aria-hidden />
            </Menu.Trigger>
            <Menu.Popup align="end">
              <Menu.RadioGroup
                value={window}
                onValueChange={(value: string) => go({ window: value as typeof window })}
              >
                {DMARC_WINDOWS.map((w) => (
                  <Menu.RadioItem closeOnClick key={w} value={w}>
                    {WINDOW_LABEL[w]}
                  </Menu.RadioItem>
                ))}
              </Menu.RadioGroup>
            </Menu.Popup>
          </Menu.Root>
        </>
      }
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

  if (data && data.data.length === 0) {
    return (
      <>
        {header}
        <EmptyState
          icon={<Mail size={16} aria-hidden />}
          title="No DMARC reports yet."
          description="Receivers such as Gmail and Outlook send one report a day to the rua address of each domain's DMARC record, starting the day after mail goes out."
        />
      </>
    );
  }

  const busy = !data || sources.isPlaceholderData;
  const columns = sourceColumns(tab);
  const shown = rows.reduce((n, g) => n + g.classes[tab], 0);
  return (
    <>
      {header}
      {warnings.map((w) => (
        <Alert
          key={w.domainId}
          tone="warn"
          title={
            <>
              {w.domain} publishes <AlertMark>p=none</AlertMark>, so receivers deliver mail that
              fails DMARC.
            </>
          }
        >
          {w.failing.slice(0, 2).join(" and ")}
          {w.failing.length > 2 ? ` and ${w.failing.length - 2} more` : ""} still fail for it. Fix
          them, then move the policy to quarantine.{" "}
          <a href={domainPath(w.domainId)}>Open the domain</a>
        </Alert>
      ))}
      <Metrics aria-busy={busy}>
        <Metric
          label="Pass rate"
          value={formatPercent(totals ? share(totals.compliant, messages) : null)}
          unit={totals && messages > 0 ? "%" : undefined}
          detail={totals ? `${formatCount(totals.forwarded)} forwarded` : undefined}
        />
        <Metric
          label="Messages reported"
          value={totals ? formatCount(messages) : "-"}
          detail={reports.data ? `${formatCount(reports.data.data.length)} reports` : undefined}
        />
        <Metric
          label="Failing from unknown sources"
          value={totals ? formatCount(totals.threat) : "-"}
          detail={totals ? `${formatCount(threatSources)} sources` : undefined}
          tone={totals && totals.threat > 0 ? "fail" : undefined}
        />
        <Metric
          label="Known senders"
          value={data ? formatCount(knownNames.size) : "-"}
          detail={data ? `${formatCount(toFix.size)} to fix` : undefined}
          tone={toFix.size > 0 ? "fail" : undefined}
        />
      </Metrics>
      <div
        className="af-columns"
        style={{ "--af-columns": "minmax(0, 1fr) 380px" } as CSSProperties}
      >
        <Card title="Messages by DMARC result">
          <div className="af-chart" aria-busy={!series.data || series.isPlaceholderData}>
            <BarChart
              label="Messages by DMARC result and day"
              series={SERIES}
              every={1}
              data={reportedDays(series.data?.data ?? [], today).map((d) => ({
                label: shortDay(d.day),
                title: shortDay(d.day),
                values: [d.compliant, d.forwarded, d.noncompliant, d.threat],
              }))}
            />
          </div>
        </Card>
        <Card
          title="By"
          padded
          aside={
            <Menu.Root>
              <Menu.Trigger render={<Button />}>
                {VIEW_LABEL[view]}
                <ChevronDown size={16} aria-hidden />
              </Menu.Trigger>
              <Menu.Popup align="end">
                <Menu.RadioGroup
                  value={view}
                  onValueChange={(value: string) => go({ view: value as DmarcView })}
                >
                  {DMARC_VIEWS.map((v) => (
                    <Menu.RadioItem closeOnClick key={v} value={v}>
                      {VIEW_LABEL[v]}
                    </Menu.RadioItem>
                  ))}
                </Menu.RadioGroup>
              </Menu.Popup>
            </Menu.Root>
          }
        >
          <RankedBars
            className={RANKED_NEUTRAL}
            label={`Messages by ${VIEW_LABEL[view].toLowerCase()}`}
            head={{ label: VIEW_LABEL[view], value: "Messages", delta: "Pass" }}
            rows={ranked.slice(0, RANKED_ROWS).map((r) => ({
              label: r.label,
              mono: r.mono,
              value: top > 0 ? r.messages / top : 0,
              display: formatCount(r.messages),
              delta: <Rate part={r.passed} whole={r.messages} />,
            }))}
          />
        </Card>
      </div>
      <section className="af-stack" aria-labelledby="sources-heading">
        <h2 id="sources-heading" className="af-sr">
          Sources
        </h2>
        <Tabs
          label="DMARC result"
          current={tab}
          tabs={DMARC_CLASSES.map((c) => ({
            id: c,
            label: CLASS_LABEL[c],
            href: dmarcHref(changeDmarcSearch(search, { tab: c })),
            count: counts[c],
            tone: c === "noncompliant" ? "warn" : c === "threat" ? "fail" : undefined,
          }))}
        />
        <p className="af-muted">{CLASS_HELP[tab]}</p>
        <DataTable
          label="Sources"
          columns={columns}
          rows={rows}
          rowKey={(g) => g.key}
          pending={sources.isPlaceholderData}
          {...(data ? {} : placeholder(columns, 4))}
          expansion={{
            open,
            onOpenChange: setOpen,
            label: (g) => `addresses of ${g.name}`,
            rows: (g) => subRows(g, tab),
            note: (g) => note(g, tab),
          }}
          empty={
            data ? (
              <EmptyState
                icon={<Mail size={16} aria-hidden />}
                title={`No ${CLASS_LABEL[tab].toLowerCase()} mail in this window.`}
                description="Another window or domain may have some."
              />
            ) : undefined
          }
          footer={
            data && rows.length > 0
              ? `${formatCount(rows.length)} sources, ${formatCount(shown)} messages`
              : undefined
          }
        />
      </section>
      <section className="af-stack" aria-labelledby="reports-heading">
        <h2 id="reports-heading">Reports</h2>
        <DataTable
          label="Reports"
          columns={REPORT_COLUMNS}
          rows={(reports.data?.data ?? []).slice(0, reportRows)}
          rowKey={(r) => r.id}
          pending={reports.isPlaceholderData}
          {...(reports.data ? {} : placeholder(REPORT_COLUMNS, 4))}
          footer={
            reports.data ? (
              <LoadMore
                shown={Math.min(reportRows, reports.data.data.length)}
                total={reports.data.data.length}
                step={REPORT_STEP}
                onLoadMore={() => setReportRows((n) => n + REPORT_STEP)}
              />
            ) : undefined
          }
        />
      </section>
    </>
  );
}
