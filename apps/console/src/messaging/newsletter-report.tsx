import {
  BarChart,
  type BarSeries,
  Card,
  type Column,
  DataTable,
  EmptyState,
  Legend,
  Metric,
  Metrics,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import type { NewsletterReport } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import { newsletterReportQuery } from "../queries.ts";
import { hhmm, points, rate } from "./messaging-model.ts";

type Link = NewsletterReport["links"][number];
type Inbox = NewsletterReport["providers"][number];

const LINK_COLUMNS: Column<Link>[] = [
  { id: "url", header: "Link", mono: true, cell: (l) => l.url },
  {
    id: "clicks",
    header: "Clicks",
    width: 90,
    align: "end",
    mono: true,
    cell: (l) => formatCount(l.clicks),
  },
];

const pct = (value: number, digits = 1) => `${rate(value, digits)}%`;

const INBOX_COLUMNS: Column<Inbox>[] = [
  { id: "provider", header: "Provider", cell: (p) => p.provider.label },
  ...(
    [
      ["sent", "Sent", (p: Inbox) => formatCount(p.sent)],
      ["delivered", "Delivered", (p: Inbox) => pct(p.delivered_rate)],
      ["opened", "Opened", (p: Inbox) => pct(p.opened_rate)],
      ["clicked", "Clicked", (p: Inbox) => pct(p.clicked_rate)],
      ["spam", "Marked spam", (p: Inbox) => pct(p.spam_rate, 2)],
    ] as const
  ).map(
    ([id, header, cell]): Column<Inbox> => ({
      id,
      header,
      width: id === "spam" ? 130 : 110,
      align: "end",
      mono: true,
      cell,
    }),
  ),
];

const vs = (current: number, average: number) => `${points(current, average)} vs last 10`;

const OPEN_SERIES: BarSeries[] = [
  { id: "opened", label: "Opened, no click", tone: "neutral" },
  { id: "clicked", label: "Opened and clicked", tone: "airmail" },
];

export function Report({ id }: { id: string }) {
  const report = useQuery(newsletterReportQuery(id));
  const r = report.data;
  if (report.isError && !r) {
    return (
      <EmptyState
        icon={<CloudOff size={16} aria-hidden />}
        title="The report did not load."
        description={failure(report.error)}
      />
    );
  }
  const a = r?.average;
  return (
    <>
      <Metrics aria-busy={!r}>
        <Metric
          label="Delivered"
          value={rate(r?.delivered_rate)}
          unit={r ? "%" : undefined}
          detail={
            r
              ? `${formatCount(r.delivered)} of ${formatCount(r.sent)}, ${formatCount(r.bounced)} bounced`
              : ""
          }
        />
        <Metric
          label="Opened"
          value={rate(r?.opened_rate)}
          unit={r ? "%" : undefined}
          detail={r && a ? vs(r.opened_rate, a.opened_rate) : ""}
        />
        <Metric
          label="Clicked"
          value={rate(r?.clicked_rate)}
          unit={r ? "%" : undefined}
          detail={r && a ? vs(r.clicked_rate, a.clicked_rate) : ""}
        />
        <Metric
          label="Unsubscribed"
          value={rate(r?.unsubscribed_rate, 2)}
          unit={r ? "%" : undefined}
          detail={r ? `${formatCount(r.unsubscribed)}, from this topic` : ""}
        />
      </Metrics>
      <div className="af-columns af-columns--lead">
        <Card title="Opens by hour, first 24 hours" aside={<Legend series={OPEN_SERIES} />} padded>
          <BarChart
            label="People who opened in the first 24 hours, by the hour of their first open, split by whether they clicked"
            series={OPEN_SERIES}
            data={(r?.opens_by_hour ?? []).map((h) => ({
              label: hhmm(h.start),
              title: `${h.start.slice(5, 10)} ${hhmm(h.start)} UTC`,
              values: [h.opened - h.clicked, h.clicked],
            }))}
            every={6}
          />
        </Card>
        <Card title="Links">
          <DataTable
            bare
            label="Links"
            columns={LINK_COLUMNS}
            rows={r?.links ?? []}
            rowKey={(l) => l.url}
            {...(r ? {} : placeholder(LINK_COLUMNS, 4))}
          />
        </Card>
      </div>
      <Card title="Inboxes" aside={<p>Where it went</p>}>
        <DataTable
          bare
          label="Inboxes"
          columns={INBOX_COLUMNS}
          rows={r?.providers ?? []}
          rowKey={(p) => p.provider.id}
          {...(r ? {} : placeholder(INBOX_COLUMNS, 6))}
        />
      </Card>
    </>
  );
}
