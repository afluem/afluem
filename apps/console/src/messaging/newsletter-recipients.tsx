import {
  type Column,
  DataTable,
  EmptyState,
  FilterChip,
  ListSearch,
  LoadMore,
  Menu,
  Status,
  Toolbar,
} from "@afluem/react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Ban, CloudOff, Search } from "lucide-react";
import { useEffect } from "react";
import type { NewsletterRecipient } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import { newsletterRecipientsQuery } from "../queries.ts";
import { contactPath, OUTCOME } from "./contacts-model.ts";
import {
  changeRecipientsSearch,
  OUTCOMES,
  type RecipientsSearch,
  when,
} from "./messaging-model.ts";

const PAGE = 25;

const COLUMNS: Column<NewsletterRecipient>[] = [
  { id: "person", header: "Person", cell: (r) => r.name ?? r.email },
  { id: "email", header: "Email", width: 250, cell: (r) => r.email },
  { id: "inbox", header: "Inbox", width: 150, cell: (r) => r.provider.label },
  {
    id: "outcome",
    header: "Outcome",
    width: 160,
    cell: (r) => {
      const o = OUTCOME[r.outcome];
      return (
        <Status status={o.kind} icon={o.ban ? <Ban size={14} aria-hidden /> : undefined}>
          {o.word}
        </Status>
      );
    },
  },
  {
    id: "at",
    header: "When, UTC",
    width: 130,
    align: "end",
    mono: true,
    cell: (r) => <time dateTime={r.at}>{when(r.at)}</time>,
  },
];

export interface RecipientsProps {
  id: string;
  search: RecipientsSearch;
  onSearchChange: (next: RecipientsSearch) => void;
}

export function Recipients({ id, search, onSearchChange }: RecipientsProps) {
  const wanted = search.page ?? 1;
  const go = (changes: Partial<RecipientsSearch>) =>
    onSearchChange(changeRecipientsSearch(search, changes));
  const list = useInfiniteQuery(
    newsletterRecipientsQuery(id, { q: search.q, outcome: search.outcome }),
  );
  const { data, hasNextPage, isFetchingNextPage, isPlaceholderData, fetchNextPage } = list;
  const loaded = data?.pages.length ?? 0;

  useEffect(() => {
    if (data && !isPlaceholderData && loaded < wanted && hasNextPage && !isFetchingNextPage)
      void fetchNextPage();
  }, [data, isPlaceholderData, loaded, wanted, hasNextPage, isFetchingNextPage, fetchNextPage]);

  if (list.isError && !data) {
    return (
      <EmptyState
        icon={<CloudOff size={16} aria-hidden />}
        title="The recipients did not load."
        description={failure(list.error)}
      />
    );
  }

  const rows = data?.pages.flatMap((p) => p.data).slice(0, wanted * PAGE) ?? [];
  const first = data?.pages[0];
  const counts = first?.counts;
  const total = first?.total ?? 0;
  return (
    <>
      <Toolbar>
        <ListSearch
          value={search.q ?? ""}
          onSearch={(q) => go({ q })}
          label="Search name or email"
        />
        {search.outcome ? (
          <FilterChip
            label="Outcome"
            value={OUTCOME[search.outcome].word}
            onRemove={() => go({ outcome: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Outcome" />} />
            <Menu.Popup align="start">
              {OUTCOMES.map((o) => (
                <Menu.Item key={o} onClick={() => go({ outcome: o })}>
                  {OUTCOME[o].word}
                  <span className="af-mono">{counts ? formatCount(counts[o]) : "-"}</span>
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
      </Toolbar>
      <DataTable
        label="Recipients"
        columns={COLUMNS}
        rows={rows}
        rowKey={(r) => r.contact_id}
        rowHref={(r) => contactPath(r.contact_id)}
        rowNavigation
        pending={isPlaceholderData}
        {...(data ? {} : placeholder(COLUMNS, PAGE))}
        empty={
          data ? (
            <EmptyState
              icon={<Search size={16} aria-hidden />}
              title={
                search.q
                  ? `No recipient matches "${search.q}".`
                  : "No recipient matches this outcome."
              }
            />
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
              keysHint
            />
          ) : undefined
        }
      />
    </>
  );
}
