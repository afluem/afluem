import {
  Button,
  type Column,
  DataTable,
  EmptyState,
  Metric,
  Metrics,
  PageHeader,
  Status,
  Tabs,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff, Mail, MessageSquare, Plus } from "lucide-react";
import { useEffect } from "react";
import type { Newsletter } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import { newslettersQuery } from "../queries.ts";
import {
  authorLine,
  NEWSLETTER_STATUS,
  NEWSLETTER_STATUSES,
  type NewslettersSearch,
  newslettersHref,
  openPath,
  points,
  rate,
  STATUS_TAB,
  when,
} from "./messaging-model.ts";
import { useNewDialog } from "./new.tsx";

const percent = (value?: number) => (value === undefined ? "-" : `${rate(value)}%`);

const COLUMNS: Column<Newsletter>[] = [
  { id: "name", header: "Newsletter", cell: (n) => n.name, detail: authorLine },
  {
    id: "status",
    header: "Status",
    width: 150,
    cell: (n) => (
      <Status status={NEWSLETTER_STATUS[n.status].kind}>{NEWSLETTER_STATUS[n.status].word}</Status>
    ),
  },
  {
    id: "to",
    header: "To",
    width: 210,
    cell: (n) => n.topic,
    detail: (n) => <span className="af-mono">{`${formatCount(n.recipients)} people`}</span>,
  },
  {
    id: "when",
    header: "When, UTC",
    width: 140,
    align: "end",
    mono: true,
    cell: (n) => when(n.local_time ? n.first_send_at : n.send_at),
    detail: (n) => (n.local_time && n.last_send_at ? `to ${when(n.last_send_at)}` : undefined),
  },
  {
    id: "delivered",
    header: "Delivered",
    width: 96,
    align: "end",
    mono: true,
    cell: (n) => percent(n.delivered_rate),
  },
  {
    id: "opened",
    header: "Opened",
    width: 90,
    align: "end",
    mono: true,
    cell: (n) => percent(n.opened_rate),
  },
  {
    id: "clicked",
    header: "Clicked",
    width: 84,
    align: "end",
    mono: true,
    cell: (n) => percent(n.clicked_rate),
  },
];

export function Newsletters({ search }: { search: NewslettersSearch }) {
  const list = useQuery(newslettersQuery(search.status));
  const openNew = useNewDialog();

  useEffect(() => {
    document.title = "Newsletters - afluem";
  }, []);

  const data = list.data;
  const t = data?.totals;
  const counts = data?.counts;
  const current = search.status ?? "all";
  return (
    <>
      <PageHeader
        crumbs="Messaging"
        title="Newsletters"
        count={counts ? formatCount(counts.all) : undefined}
        actions={
          <>
            <Button onClick={openNew}>
              <MessageSquare size={16} aria-hidden />
              Ask the agent
            </Button>
            <Button variant="primary" onClick={openNew}>
              <Plus size={16} aria-hidden />
              New
            </Button>
          </>
        }
      />
      <Metrics aria-busy={!t}>
        <Metric
          label="Sent, 30 days"
          value={t ? formatCount(t.sent) : "-"}
          detail={
            t
              ? `${t.newsletters} ${t.newsletters === 1 ? "newsletter" : "newsletters"}, ${formatCount(t.unsubscribed)} unsubscribed`
              : ""
          }
        />
        <Metric
          label="Delivered"
          value={rate(t?.delivered_rate)}
          unit={t ? "%" : undefined}
          detail={t ? points(t.delivered_rate, t.previous.delivered_rate) : ""}
        />
        <Metric
          label="Opened"
          value={rate(t?.opened_rate)}
          unit={t ? "%" : undefined}
          detail={t ? points(t.opened_rate, t.previous.opened_rate) : ""}
        />
        <Metric
          label="Clicked"
          value={rate(t?.clicked_rate)}
          unit={t ? "%" : undefined}
          detail={t ? points(t.clicked_rate, t.previous.clicked_rate) : ""}
        />
      </Metrics>
      <Tabs
        label="Newsletters"
        current={current}
        tabs={[
          { id: "all", label: "All", href: newslettersHref({}), count: counts?.all },
          ...NEWSLETTER_STATUSES.map((status) => ({
            id: status,
            label: STATUS_TAB[status],
            href: newslettersHref({ status }),
            count: counts?.[status],
          })),
        ]}
      />
      {list.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Newsletters did not load."
          description={failure(list.error)}
        />
      ) : (
        <DataTable
          label="Newsletters"
          columns={COLUMNS}
          rows={data?.data ?? []}
          rowKey={(n) => n.id}
          rowHref={openPath}
          rowNavigation
          pending={list.isPlaceholderData}
          {...(data ? {} : placeholder(COLUMNS, 6))}
          empty={
            data ? (
              <EmptyState
                icon={<Mail size={16} aria-hidden />}
                title={
                  search.status
                    ? `No newsletter is ${NEWSLETTER_STATUS[search.status].word.toLowerCase()}.`
                    : "No newsletters yet."
                }
              />
            ) : undefined
          }
        />
      )}
    </>
  );
}
