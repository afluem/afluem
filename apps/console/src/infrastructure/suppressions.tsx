import {
  type Column,
  DataTable,
  EmptyState,
  FilterChip,
  ListSearch,
  LoadMore,
  Menu,
  PageHeader,
  Status,
  type StatusKind,
  Toolbar,
} from "@afluem/react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Ban, CloudOff, Search } from "lucide-react";
import { useEffect } from "react";
import type { Suppression, SuppressionReason } from "../api/index.ts";
import { suppressionsQuery } from "../queries.ts";
import { failure, namedByPeople } from "./copy.ts";
import { stamp } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";
import { AddSuppression } from "./suppression-actions.tsx";
import {
  changeSuppressionsSearch,
  REASON_WORD,
  REASONS,
  type SuppressionsSearch,
  suppressionPath,
  topicLabel,
} from "./suppressions-model.ts";

const PAGE = 25;
const dash = <span className="af-muted">-</span>;

export const KIND: Record<SuppressionReason, StatusKind> = {
  hard_bounce: "fail",
  soft_bounce: "warn",
  complaint: "warn",
  unsubscribe: "unknown",
  manual: "unknown",
};

export const ReasonStatus = ({ reason }: { reason: SuppressionReason }) => (
  <Status
    status={KIND[reason]}
    icon={KIND[reason] === "unknown" ? <Ban size={14} aria-hidden /> : undefined}
  >
    {REASON_WORD[reason]}
  </Status>
);

const COLUMNS: Column<Suppression>[] = [
  { id: "recipient", header: "Address", width: 240, cell: (s) => s.recipient },
  { id: "reason", header: "Reason", width: 150, cell: (s) => <ReasonStatus reason={s.reason} /> },
  { id: "topic", header: "Topic", width: 110, cell: (s) => topicLabel(s.topic) },
  {
    id: "evidence",
    header: "Evidence",
    width: 180,
    mono: true,
    cell: (s) => <span className="af-muted">{s.evidence ?? "-"}</span>,
  },
  {
    id: "origin",
    header: "Source",
    cell: (s) =>
      s.origin ? (
        <span className={namedByPeople(s.origin.type) ? "af-muted" : "af-mono af-muted"}>
          {s.origin.name}
        </span>
      ) : (
        dash
      ),
  },
  {
    id: "added",
    header: "Added, UTC",
    width: 120,
    align: "end",
    mono: true,
    cell: (s) => stamp(s.created_at).slice(0, 11),
  },
  {
    id: "expires",
    header: "Expires",
    width: 100,
    align: "end",
    mono: true,
    cell: (s) => (s.expires_at ? stamp(s.expires_at).slice(0, 5) : dash),
  },
];

export interface SuppressionsProps {
  search: SuppressionsSearch;
  onSearchChange: (next: SuppressionsSearch) => void;
}

/** The addresses mail does not go to, why, and since when. */
export function Suppressions({ search, onSearchChange }: SuppressionsProps) {
  const wanted = search.page ?? 1;
  const go = (changes: Partial<SuppressionsSearch>) =>
    onSearchChange(changeSuppressionsSearch(search, changes));
  const list = useInfiniteQuery(suppressionsQuery({ q: search.q, reason: search.reason }));
  const { data, hasNextPage, isFetchingNextPage, isPlaceholderData, fetchNextPage } = list;
  const loaded = data?.pages.length ?? 0;

  useEffect(() => {
    if (data && !isPlaceholderData && loaded < wanted && hasNextPage && !isFetchingNextPage)
      void fetchNextPage();
  }, [data, isPlaceholderData, loaded, wanted, hasNextPage, isFetchingNextPage, fetchNextPage]);

  useEffect(() => {
    document.title = "Suppressions - afluem";
  }, []);

  const rows = data?.pages.flatMap((p) => p.data).slice(0, wanted * PAGE) ?? [];
  const total = data?.pages[0]?.total ?? 0;
  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="Suppressions"
      count={data ? formatCount(total) : undefined}
      actions={<AddSuppression />}
    />
  );

  if (list.isError && !data) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Suppressions did not load."
          description={failure(list.error)}
        />
      </>
    );
  }

  return (
    <>
      {header}
      <Toolbar>
        <ListSearch value={search.q ?? ""} onSearch={(q) => go({ q })} label="Search address" />
        {search.reason ? (
          <FilterChip
            label="Reason"
            value={search.reason.map((r) => REASON_WORD[r]).join(" or ")}
            onRemove={() => go({ reason: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Reason" />} />
            <Menu.Popup align="start">
              {REASONS.map((r) => (
                <Menu.Item key={r} onClick={() => go({ reason: [r] })}>
                  {REASON_WORD[r]}
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
      </Toolbar>
      <DataTable
        label="Suppressions"
        columns={COLUMNS}
        rows={rows}
        rowKey={(s) => `${s.recipient}|${s.topic}`}
        rowHref={(s) => suppressionPath(s.recipient)}
        rowNavigation
        pending={isPlaceholderData}
        {...(data ? {} : placeholder(COLUMNS, PAGE))}
        empty={
          data ? (
            search.q || search.reason ? (
              <EmptyState
                icon={<Search size={16} aria-hidden />}
                title={
                  search.q
                    ? `No suppressed address matches "${search.q}".`
                    : "No suppressed address matches this reason."
                }
              />
            ) : (
              <EmptyState icon={<Ban size={16} aria-hidden />} title="No address is suppressed." />
            )
          ) : undefined
        }
        footer={
          data && total > 0 ? (
            <LoadMore
              shown={rows.length}
              total={total}
              step={PAGE}
              loading={isFetchingNextPage || (loaded < wanted && hasNextPage)}
              onLoadMore={() => go({ page: wanted + 1 })}
            />
          ) : undefined
        }
      />
    </>
  );
}
