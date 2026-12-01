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
import type { NewsletterRecipient } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { placeholder } from "../infrastructure/placeholder.tsx";
import { newsletterRecipientsQuery, PAGE_SIZE, useWantedPages } from "../queries.ts";
import { contactPath, OUTCOME } from "./contacts-model.ts";
import {
  changeRecipientsSearch,
  OUTCOMES,
  type RecipientsSearch,
  when,
} from "./messaging-model.ts";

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
  const { data, isPlaceholderData } = list;
  const { rows, total, more } = useWantedPages(list, wanted);

  if (list.isError && !data) {
    return (
      <EmptyState
        icon={<CloudOff size={16} aria-hidden />}
        title="The recipients did not load."
        description={failure(list.error)}
      />
    );
  }

  const first = data?.pages[0];
  const counts = first?.counts;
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
        {...(data ? {} : placeholder(COLUMNS, PAGE_SIZE))}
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
            <LoadMore {...more} onLoadMore={() => go({ page: wanted + 1 })} keysHint />
          ) : undefined
        }
      />
    </>
  );
}
