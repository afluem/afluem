import {
  Button,
  type Column,
  DataTable,
  EmptyState,
  ListSearch,
  PageHeader,
  PageIcon,
  Status,
  Tabs,
  Toolbar,
  useLink,
} from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { Ban, CloudOff, Pause, Plus, Search } from "lucide-react";
import { useEffect } from "react";
import type { Journey } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import { journeysQuery } from "../queries.ts";
import {
  authorLine,
  JOURNEY_STATUS,
  JOURNEY_STATUS_TAB,
  JOURNEY_STATUSES,
  type JourneysSearch,
  journeysHref,
  NEW_JOURNEY_PATH,
  openJourneyPath,
  triggerText,
} from "./journeys-model.ts";
import { rate } from "./messaging-model.ts";

const dash = <span className="af-muted">-</span>;

const tabLabel = (word: string, count?: number) => (
  <>
    {word}
    {count ? <span className="af-count">{formatCount(count)}</span> : null}
  </>
);

export function JourneyStatusWord({ j }: { j: Pick<Journey, "status" | "checks_failed"> }) {
  const s = JOURNEY_STATUS[j.status];
  return (
    <Status
      status={s.kind}
      icon={j.status === "paused" ? <Pause size={14} aria-hidden /> : undefined}
    >
      {s.word}
    </Status>
  );
}

const started = (j: Journey) => j.status === "live" || j.status === "paused";

const COLUMNS: Column<Journey>[] = [
  { id: "name", header: "Journey", cell: (j) => j.name, detail: authorLine },
  {
    id: "status",
    header: "Status",
    width: 150,
    cell: (j) => <JourneyStatusWord j={j} />,
    detail: (j) =>
      j.checks_failed > 0 && !started(j) ? (
        <span className="af-fail">
          {`${j.checks_failed} failed ${j.checks_failed === 1 ? "check" : "checks"}`}
        </span>
      ) : undefined,
  },
  {
    id: "trigger",
    header: "Trigger",
    width: 230,
    cell: (j) => triggerText(j.trigger),
    detail: (j) => j.topic,
  },
  {
    id: "in",
    header: "In it now",
    width: 100,
    align: "end",
    mono: true,
    cell: (j) => (started(j) ? formatCount(j.in_journey) : dash),
  },
  {
    id: "sent",
    header: "Emails sent",
    width: 110,
    align: "end",
    mono: true,
    cell: (j) => (started(j) ? formatCount(j.emails_sent) : dash),
  },
  {
    id: "result",
    header: "Result",
    width: 130,
    align: "end",
    mono: true,
    cell: (j) =>
      j.converted_rate !== undefined
        ? `${rate(j.converted_rate)}%`
        : j.clicked_rate !== undefined
          ? `${rate(j.clicked_rate)}%`
          : dash,
    detail: (j) =>
      j.converted_rate !== undefined
        ? "converted"
        : j.clicked_rate !== undefined
          ? "clicked"
          : undefined,
  },
];

export interface JourneysProps {
  search: JourneysSearch;
  onSearchChange: (next: JourneysSearch) => void;
}

export function Journeys({ search, onSearchChange }: JourneysProps) {
  const list = useQuery(journeysQuery({ status: search.status, q: search.q }));
  const link = useLink();
  const data = list.data;
  const counts = data?.counts;

  useEffect(() => {
    document.title = "Journeys - afluem";
  }, []);

  const header = (
    <PageHeader
      crumbs="Messaging"
      title="Journeys"
      count={counts && !search.q ? formatCount(counts.all) : undefined}
      actions={
        <Button variant="primary" render={(props) => link({ ...props, href: NEW_JOURNEY_PATH })}>
          <Plus size={16} aria-hidden />
          New journey
        </Button>
      }
    />
  );

  if (list.isError && !data) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Journeys did not load."
          description={failure(list.error)}
        />
      </>
    );
  }

  const base = { q: search.q };
  return (
    <>
      {header}
      <Tabs
        label="Journeys"
        current={search.status ?? "all"}
        tabs={[
          { id: "all", label: tabLabel("All", counts?.all), href: journeysHref(base) },
          ...JOURNEY_STATUSES.map((status) => ({
            id: status,
            label: tabLabel(JOURNEY_STATUS_TAB[status], counts?.[status]),
            href: journeysHref({ ...base, status }),
          })),
        ]}
      />
      <Toolbar>
        <ListSearch
          value={search.q ?? ""}
          onSearch={(q) => onSearchChange({ ...search, q: q || undefined })}
          label="Search journeys"
        />
      </Toolbar>
      <DataTable
        label="Journeys"
        columns={COLUMNS}
        rows={data?.data ?? []}
        rowKey={(j) => j.id}
        rowHref={openJourneyPath}
        rowNavigation
        pending={list.isPlaceholderData}
        {...(data
          ? {}
          : placeholder(
              COLUMNS.map(({ detail: _d, ...c }) => c),
              4,
            ))}
        empty={
          data ? (
            search.q || search.status ? (
              <EmptyState
                icon={search.q ? <Search size={16} aria-hidden /> : <Ban size={16} aria-hidden />}
                title={
                  search.q
                    ? `No journey matches "${search.q}".`
                    : `No journey is ${JOURNEY_STATUS[search.status ?? "draft"].word.toLowerCase()}.`
                }
              />
            ) : (
              <EmptyState
                icon={<PageIcon name="loop" />}
                title="No journeys yet."
                action={
                  <Button size="sm" render={(props) => link({ ...props, href: NEW_JOURNEY_PATH })}>
                    New journey
                  </Button>
                }
              />
            )
          ) : undefined
        }
      />
    </>
  );
}
