import {
  Button,
  type Column,
  DataTable,
  EmptyState,
  FilterChip,
  ListSearch,
  LoadMore,
  Menu,
  PageHeader,
  Segmented,
  Status,
  Toolbar,
} from "@afluem/react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Clock, CloudOff, Inbox, RefreshCw, Search } from "lucide-react";
import { useEffect } from "react";
import { MESSAGE_STATUSES, type Message, STATS_WINDOWS, type StatsWindow } from "../api/index.ts";
import {
  journeyQuery,
  messagesQuery,
  metricsQuery,
  newsletterQuery,
  sourceStatsQuery,
} from "../queries.ts";
import { failure, namedByPeople } from "./copy.ts";
import {
  changeMessagesSearch,
  fullTime,
  type MessagesSearch,
  messageHref,
  messageTime,
  PAGE_SIZE,
  STATUS_KIND,
  STATUS_WORD,
} from "./messages-model.ts";
import { replyCode } from "./overview-model.ts";
import { placeholder } from "./placeholder.tsx";

const dash = <span className="af-muted">-</span>;

function columns(window: StatsWindow): Column<Message>[] {
  return [
    { id: "to", header: "Recipient", width: 230, cell: (m) => m.to },
    { id: "subject", header: "Subject", cell: (m) => m.subject || dash },
    {
      id: "source",
      header: "Source",
      width: 150,
      cell: (m) => (
        <span className={namedByPeople(m.source.type) ? "af-muted" : "af-mono af-muted"}>
          {m.source.name}
        </span>
      ),
    },
    {
      id: "status",
      header: "Status",
      width: 120,
      cell: (m) => (
        <Status
          status={STATUS_KIND[m.status]}
          icon={m.status === "deferred" ? <Clock size={14} aria-hidden /> : undefined}
        >
          {STATUS_WORD[m.status]}
        </Status>
      ),
    },
    {
      id: "reply",
      header: "Reply",
      width: 110,
      mono: true,
      cell: (m) => (m.last_reply ? replyCode(m.last_reply) : dash),
    },
    {
      id: "created_at",
      header: "Time, UTC",
      width: window === "7d" ? 120 : 100,
      align: "end",
      mono: true,
      sortable: true,
      firstSort: "descending",
      cell: (m) => (
        <time dateTime={m.created_at} title={fullTime(m.created_at)}>
          {messageTime(m.created_at, window)}
        </time>
      ),
    },
    {
      id: "attempts",
      header: "Tries",
      width: 80,
      align: "end",
      mono: true,
      cell: (m) => m.attempts,
    },
  ];
}

export interface MessagesProps {
  search: MessagesSearch;
  onSearchChange: (next: MessagesSearch) => void;
}

export function Messages({ search, onSearchChange }: MessagesProps) {
  const {
    window,
    q,
    status,
    source,
    sort,
    provider,
    sending_domain,
    ip_pool,
    ip,
    newsletter,
    journey,
    start,
    end,
  } = search;
  const range = start && end ? { start, end } : { window };
  const wanted = search.page ?? 1;
  const go = (changes: Partial<MessagesSearch>) =>
    onSearchChange(changeMessagesSearch(search, changes));

  const list = useInfiniteQuery(
    messagesQuery(
      {
        ...range,
        q,
        status,
        source,
        provider,
        sending_domain,
        ip_pool,
        ip,
        newsletter,
        journey,
        sort: sort ?? "-created_at",
      },
      PAGE_SIZE,
    ),
  );
  const sentBy = useQuery({ ...newsletterQuery(newsletter ?? ""), enabled: Boolean(newsletter) });
  const sentFrom = useQuery({ ...journeyQuery(journey ?? ""), enabled: Boolean(journey) });
  const whole = Boolean(newsletter || journey);
  const sources = useQuery(sourceStatsQuery(window));
  const providers = useQuery(
    metricsQuery({ ...range, metrics: ["sent"], group_by: "provider", limit: 20 }, false),
  );
  const providerName = (id: string) =>
    providers.data?.rows.find((r) => r.key?.id === id)?.key?.label ?? id;
  const { data, hasNextPage, isFetchingNextPage, isPlaceholderData, fetchNextPage } = list;
  const loaded = data?.pages.length ?? 0;

  useEffect(() => {
    if (data && !isPlaceholderData && loaded < wanted && hasNextPage && !isFetchingNextPage) {
      void fetchNextPage();
    }
  }, [data, isPlaceholderData, loaded, wanted, hasNextPage, isFetchingNextPage, fetchNextPage]);

  useEffect(() => {
    document.title = "Messages - afluem";
  }, []);

  const header = <PageHeader crumbs="Infrastructure" title="Messages" />;

  if (list.isError && !data) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="Messages did not load."
          description={failure(list.error)}
          action={
            <Button size="sm" onClick={() => void list.refetch()}>
              <RefreshCw size={16} aria-hidden />
              Retry
            </Button>
          }
        />
      </>
    );
  }

  const rows = data?.pages.flatMap((page) => page.data).slice(0, wanted * PAGE_SIZE) ?? [];
  const total = data?.pages[0]?.total ?? 0;
  const sourceName = (id: string) =>
    sources.data?.data.find((s) => s.source.id === id)?.source.name ?? id;
  const filtered = Boolean(
    q || status || source || provider || sending_domain || ip_pool || ip || newsletter || journey,
  );
  const extra = [
    { key: "provider", label: "Provider", values: provider },
    { key: "sending_domain", label: "Sending domain", values: sending_domain },
    { key: "ip_pool", label: "IP pool", values: ip_pool },
    { key: "ip", label: "IP", values: ip },
  ] as const;
  const span = start && end ? Date.parse(end) - Date.parse(start) : 0;
  const cols = columns(whole ? "7d" : start && end ? (span > 86_400_000 ? "7d" : "24h") : window);

  return (
    <>
      {header}
      <Toolbar
        end={
          whole ? undefined : (
            <Segmented
              label="Range"
              value={window}
              onValueChange={(next) => go({ window: next })}
              options={STATS_WINDOWS.map((value) => ({ value, label: value }))}
            />
          )
        }
      >
        <ListSearch
          value={q ?? ""}
          onSearch={(next) => go({ q: next })}
          label="Search recipient, subject or message id"
        />
        {newsletter ? (
          <FilterChip
            label="Newsletter"
            value={sentBy.data?.name ?? newsletter}
            onRemove={() => go({ newsletter: undefined })}
          />
        ) : null}
        {journey ? (
          <FilterChip
            label="Journey"
            value={sentFrom.data?.name ?? journey}
            onRemove={() => go({ journey: undefined })}
          />
        ) : null}
        {status ? (
          <FilterChip
            label="Status"
            value={status.map((s) => STATUS_WORD[s]).join(" or ")}
            onRemove={() => go({ status: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Status" />} />
            <Menu.Popup align="start">
              {MESSAGE_STATUSES.map((s) => (
                <Menu.Item key={s} onClick={() => go({ status: [s] })}>
                  {STATUS_WORD[s]}
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
        {source ? (
          <FilterChip
            label="Source"
            value={source.map(sourceName).join(" or ")}
            onRemove={() => go({ source: undefined })}
          />
        ) : (
          <Menu.Root>
            <Menu.Trigger render={<FilterChip label="Source" />} />
            <Menu.Popup align="start">
              {(sources.data?.data ?? []).map((s) => (
                <Menu.Item
                  key={s.source.id}
                  onClick={() =>
                    go(
                      s.source.type === "newsletter"
                        ? { newsletter: s.source.id }
                        : s.source.type === "journey"
                          ? { journey: s.source.id }
                          : { source: [s.source.id] },
                    )
                  }
                >
                  {s.source.name}
                </Menu.Item>
              ))}
            </Menu.Popup>
          </Menu.Root>
        )}
        {extra.map((f) =>
          f.values ? (
            <FilterChip
              key={f.key}
              label={f.label}
              value={(f.key === "provider" ? f.values.map(providerName) : f.values).join(" or ")}
              onRemove={() => go({ [f.key]: undefined })}
            />
          ) : null,
        )}
        {start && end && !whole ? (
          <FilterChip
            label="Range"
            value={`${start.slice(5, 16).replace("T", " ")} to ${end.slice(5, 16).replace("T", " ")}`}
            onRemove={() => go({ start: undefined, end: undefined })}
          />
        ) : null}
      </Toolbar>
      <DataTable
        label="Messages"
        columns={cols}
        rows={rows}
        rowKey={(m) => m.id}
        rowHref={(m) => messageHref(m.id, search)}
        rowNavigation
        sort={sort ?? "-created_at"}
        onSortChange={(next) => go({ sort: next === "created_at" ? "created_at" : undefined })}
        pending={isPlaceholderData}
        {...(data ? {} : placeholder(cols, PAGE_SIZE))}
        empty={
          data ? (
            filtered ? (
              <EmptyState
                icon={<Search size={16} aria-hidden />}
                title={q ? `No message matches "${q}".` : "No message matches these filters."}
                action={
                  <Button
                    size="sm"
                    onClick={() =>
                      go({
                        q: undefined,
                        status: undefined,
                        source: undefined,
                        provider: undefined,
                        sending_domain: undefined,
                        ip_pool: undefined,
                        ip: undefined,
                        newsletter: undefined,
                        journey: undefined,
                      })
                    }
                  >
                    Clear filters
                  </Button>
                }
              />
            ) : (
              <EmptyState icon={<Inbox size={16} aria-hidden />} title="No mail in this window." />
            )
          ) : undefined
        }
        footer={
          data && total > 0 ? (
            <LoadMore
              shown={rows.length}
              total={total}
              step={PAGE_SIZE}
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
