import { type Column, DataTable, EmptyState, PageHeader, PageIcon, Status } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { CloudOff } from "lucide-react";
import { useEffect } from "react";
import type { Newsletter, NewsletterTemplate, Topic } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import { newslettersQuery, templatesQuery, topicsQuery } from "../queries.ts";
import { contactsHref } from "./contacts-model.ts";
import {
  authorLine,
  blockSummary,
  NEWSLETTER_STATUS,
  newsletterPath,
  when,
} from "./messaging-model.ts";

function useTitle(title: string) {
  useEffect(() => {
    document.title = `${title} - afluem`;
  }, [title]);
}

function Empty({
  title,
  icon,
  empty,
}: {
  title: string;
  icon: Parameters<typeof PageIcon>[0]["name"];
  empty: string;
}) {
  useTitle(title);
  return (
    <>
      <PageHeader crumbs="Messaging" title={title} />
      <EmptyState icon={<PageIcon name={icon} />} title={empty} />
    </>
  );
}

export const Home = () => <Empty title="Home" icon="house" empty="No activity yet." />;

export const Journeys = () => <Empty title="Journeys" icon="loop" empty="No journeys yet." />;

const REVIEW_COLUMNS: Column<Newsletter>[] = [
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
];

export function Review() {
  useTitle("Review");
  const list = useQuery(newslettersQuery("in_review"));
  const data = list.data?.data;
  return (
    <>
      <PageHeader
        crumbs="Messaging"
        title="Review"
        count={data ? formatCount(data.length) : undefined}
      />
      {list.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Newsletters in review did not load."
          description={failure(list.error)}
        />
      ) : (
        <DataTable
          label="In review"
          columns={REVIEW_COLUMNS}
          rows={data ?? []}
          rowKey={(n) => n.id}
          rowHref={(n) => newsletterPath(n.id, "checks")}
          rowNavigation
          {...(data ? {} : placeholder(REVIEW_COLUMNS, 2))}
          empty={
            data ? (
              <EmptyState icon={<PageIcon name="receipt" />} title="Nothing to review." />
            ) : undefined
          }
        />
      )}
    </>
  );
}

const KIND_WORD: Record<NewsletterTemplate["kind"], string> = {
  starter: "Ready to use",
  blank: "Ready to use",
  saved: "Yours",
};

const TEMPLATE_COLUMNS: Column<NewsletterTemplate>[] = [
  { id: "name", header: "Template", cell: (t) => t.name, detail: (t) => t.hint },
  { id: "kind", header: "Kind", width: 140, cell: (t) => KIND_WORD[t.kind] },
  {
    id: "blocks",
    header: "Blocks",
    width: 320,
    cell: (t) =>
      blockSummary(t.blocks)
        .map((b) => b.label)
        .join(", "),
  },
];

export function Templates() {
  useTitle("Templates");
  const list = useQuery(templatesQuery());
  const data = list.data?.data;
  return (
    <>
      <PageHeader
        crumbs="Messaging"
        title="Templates"
        count={data ? formatCount(data.length) : undefined}
      />
      {list.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Templates did not load."
          description={failure(list.error)}
        />
      ) : (
        <DataTable
          label="Templates"
          columns={TEMPLATE_COLUMNS}
          rows={data ?? []}
          rowKey={(t) => t.id}
          {...(data ? {} : placeholder(TEMPLATE_COLUMNS, 6))}
          empty={
            data ? (
              <EmptyState icon={<PageIcon name="page" />} title="No templates yet." />
            ) : undefined
          }
        />
      )}
    </>
  );
}

const TOPIC_COLUMNS: Column<Topic>[] = [
  { id: "name", header: "Topic", cell: (t) => t.name },
  {
    id: "subscribers",
    header: "Subscribers",
    width: 120,
    align: "end",
    mono: true,
    cell: (t) => formatCount(t.subscribers),
  },
  {
    id: "sent",
    header: "Newsletters sent",
    width: 150,
    align: "end",
    mono: true,
    cell: (t) => formatCount(t.newsletters_sent),
  },
  {
    id: "last",
    header: "Last sent, UTC",
    width: 140,
    align: "end",
    mono: true,
    cell: (t) => when(t.last_sent_at),
  },
];

export function Topics() {
  useTitle("Topics");
  const list = useQuery(topicsQuery());
  const data = list.data?.data;
  return (
    <>
      <PageHeader
        crumbs="Messaging"
        title="Topics"
        count={data ? formatCount(data.length) : undefined}
      />
      {list.isError && !data ? (
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Topics did not load."
          description={failure(list.error)}
        />
      ) : (
        <DataTable
          label="Topics"
          columns={TOPIC_COLUMNS}
          rows={data ?? []}
          rowKey={(t) => t.id}
          rowHref={(t) => contactsHref({ topic: t.name })}
          rowNavigation
          {...(data ? {} : placeholder(TOPIC_COLUMNS, 4))}
          empty={
            data ? (
              <EmptyState icon={<PageIcon name="signature" />} title="No topics yet." />
            ) : undefined
          }
        />
      )}
    </>
  );
}
