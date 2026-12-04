import {
  Button,
  EmptyState,
  FilterChip,
  LinkList,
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
import { useRef } from "react";
import { MESSAGE_STATUSES, type Message, STATS_WINDOWS, type StatsWindow } from "../api/index.ts";
import {
  journeyQuery,
  messagesQuery,
  metricsQuery,
  newsletterQuery,
  sourceStatsQuery,
  useWantedPages,
} from "../queries.ts";
import { useTitle } from "../title.ts";
import { failure } from "./copy.ts";
import { useListKeys } from "./list-keys.ts";
import {
  changeMessagesSearch,
  fullTime,
  listQuery,
  type MessagesSearch,
  messageHref,
  messagesCount,
  messageTime,
  STATUS_KIND,
  STATUS_WORD,
} from "./messages-model.ts";
import { replyCode } from "./overview-model.ts";

function MessageEnd({ m, window }: { m: Message; window: StatsWindow }) {
  return (
    <span className="inline-flex items-center gap-4">
      <Status
        status={STATUS_KIND[m.status]}
        icon={m.status === "deferred" ? <Clock size={14} aria-hidden /> : undefined}
      >
        {STATUS_WORD[m.status]}
      </Status>
      <time
        dateTime={m.created_at}
        title={fullTime(m.created_at)}
        className={`af-mono hidden text-right text-ink-muted sm:inline-block ${window === "7d" ? "w-[104px]" : "w-[72px]"}`}
      >
        {messageTime(m.created_at, window)}
      </time>
    </span>
  );
}

function MessageLine({ m, window }: { m: Message; window: StatsWindow }) {
  const code = m.status !== "delivered" && m.last_reply ? replyCode(m.last_reply) : undefined;
  return (
    <>
      <span className="af-mono mr-2 sm:hidden">{messageTime(m.created_at, window)}</span>
      {m.subject || "(no subject)"}
      {code ? <span className="af-mono ml-2 text-ink">{code}</span> : null}
    </>
  );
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

  const list = useInfiniteQuery(messagesQuery(listQuery(search)));
  const sentBy = useQuery({ ...newsletterQuery(newsletter ?? ""), enabled: Boolean(newsletter) });
  const sentFrom = useQuery({ ...journeyQuery(journey ?? ""), enabled: Boolean(journey) });
  const whole = Boolean(newsletter || journey);
  const sources = useQuery(sourceStatsQuery(window));
  const providers = useQuery(
    metricsQuery({ ...range, metrics: ["sent"], group_by: "provider", limit: 20 }, false),
  );
  const providerName = (id: string) =>
    providers.data?.rows.find((r) => r.key?.id === id)?.key?.label ?? id;
  const { data, isPlaceholderData } = list;
  const { rows, total, more } = useWantedPages(list, wanted);

  const box = useRef<HTMLDivElement>(null);
  useListKeys(box);

  useTitle("Messages");

  const filtered = Boolean(
    q || status || source || provider || sending_domain || ip_pool || ip || newsletter || journey,
  );
  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="Messages"
      description={
        data
          ? messagesCount(total, more.totalCapped ?? false, {
              filtered,
              window,
              range: Boolean(start && end),
              whole,
            })
          : "\u00a0"
      }
    />
  );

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

  const sourceName = (id: string) =>
    sources.data?.data.find((s) => s.source.id === id)?.source.name ?? id;
  const extra = [
    { key: "provider", label: "Provider", values: provider },
    { key: "sending_domain", label: "Sending domain", values: sending_domain },
    { key: "ip_pool", label: "IP pool", values: ip_pool },
    { key: "ip", label: "IP", values: ip },
  ] as const;
  const span = start && end ? Date.parse(end) - Date.parse(start) : 0;
  const shown: StatsWindow = whole
    ? "7d"
    : start && end
      ? span > 86_400_000
        ? "7d"
        : "24h"
      : window;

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
      {data && rows.length === 0 ? (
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
      ) : (
        <div ref={box}>
          <LinkList
            label="Messages"
            aria-busy={!data || isPlaceholderData}
            rows={rows.map((m) => ({
              id: m.id,
              href: messageHref(m.id, search),
              title: m.to,
              detail: <MessageLine m={m} window={shown} />,
              end: <MessageEnd m={m} window={shown} />,
            }))}
            footer={
              data && total > 0 ? (
                <LoadMore {...more} onLoadMore={() => go({ page: wanted + 1 })} keysHint />
              ) : undefined
            }
          />
        </div>
      )}
    </>
  );
}
