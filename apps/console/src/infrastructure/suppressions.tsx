import {
  Button,
  EmptyState,
  Highlight,
  LinkList,
  ListSearch,
  LoadMore,
  Menu,
  PageHeader,
  Status,
  type StatusKind,
  Toolbar,
} from "@afluem/react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Ban, ChevronDown, CloudOff, Search } from "lucide-react";
import type { Suppression, SuppressionReason } from "../api/index.ts";
import { PAGE_SIZE, suppressionsQuery, useAdmin, useWantedPages } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, write } from "./api-requests.ts";
import { failure } from "./copy.ts";
import { stamp } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { AddSuppression } from "./suppression-actions.tsx";
import {
  changeSuppressionsSearch,
  REASON_WORD,
  REASONS,
  type SuppressionsSearch,
  suppressionPath,
  topicLabel,
} from "./suppressions-model.ts";

export const KIND: Record<SuppressionReason, StatusKind> = {
  hard_bounce: "fail",
  complaint: "warn",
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

export interface SuppressionsProps {
  search: SuppressionsSearch;
  onSearchChange: (next: SuppressionsSearch) => void;
}

const addedLine = (s: Suppression) => {
  const added = `${stamp(s.created_at).slice(0, 11)} UTC`;
  return s.topic === "*" ? `Added ${added}` : `${topicLabel(s.topic)}, added ${added}`;
};

const recordsLine = (n: number) =>
  n === 0
    ? "\u00a0"
    : `${formatCount(n)} ${n === 1 ? "record stops" : "records stop"} mail to an address`;

/** What the list reads with the search and reason of the URL, then what Add address writes. */
export const suppressionsRequests = (search: SuppressionsSearch) => [
  read("/v1/suppressions", { q: search.q, reason: search.reason, limit: PAGE_SIZE }),
  write("POST", "/v1/suppressions"),
];

/** The addresses mail does not go to, why, and since when; each opens to its records. */
export function Suppressions({ search, onSearchChange }: SuppressionsProps) {
  const admin = useAdmin();
  const wanted = search.page ?? 1;
  const go = (changes: Partial<SuppressionsSearch>) =>
    onSearchChange(changeSuppressionsSearch(search, changes));
  const list = useInfiniteQuery(suppressionsQuery({ q: search.q, reason: search.reason }));
  const { data, isPlaceholderData } = list;
  const { rows, total, more } = useWantedPages(list, wanted);
  const counts = data?.pages[0]?.counts;
  const chosen = search.reason?.length === 1 ? search.reason[0] : undefined;

  useTitle("Suppressions");

  const header = (
    <PageHeader
      crumbs="Infrastructure"
      title="Suppressions"
      description={counts ? recordsLine(counts.all) : "\u00a0"}
      actions={
        <>
          <ApiRequestButton requests={suppressionsRequests(search)} />
          {admin ? <AddSuppression /> : null}
        </>
      }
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

  const empty = data && rows.length === 0;
  return (
    <>
      {header}
      <Toolbar>
        <ListSearch value={search.q ?? ""} onSearch={(q) => go({ q })} label="Search address" />
        <Menu.Root>
          <Menu.Trigger render={<Button />}>
            {chosen ? REASON_WORD[chosen] : "All reasons"}
            <ChevronDown size={16} aria-hidden />
          </Menu.Trigger>
          <Menu.Popup align="start">
            <Menu.RadioGroup
              value={chosen ?? ""}
              onValueChange={(value: string) =>
                go({ reason: value ? [value as SuppressionReason] : undefined })
              }
            >
              <Menu.RadioItem value="">
                <Menu.ItemText
                  label="All reasons"
                  description={counts ? formatCount(counts.all) : undefined}
                />
              </Menu.RadioItem>
              {REASONS.map((r) => (
                <Menu.RadioItem key={r} value={r}>
                  <Menu.ItemText
                    label={REASON_WORD[r]}
                    description={counts ? formatCount(counts[r]) : undefined}
                  />
                </Menu.RadioItem>
              ))}
            </Menu.RadioGroup>
          </Menu.Popup>
        </Menu.Root>
      </Toolbar>
      {empty ? (
        search.q || search.reason ? (
          <EmptyState
            icon={<Search size={16} aria-hidden />}
            title={
              search.q
                ? `No suppressed address matches "${search.q}".`
                : "No suppressed address matches this reason."
            }
            action={
              <Button size="sm" onClick={() => go({ q: undefined, reason: undefined })}>
                Show every address
              </Button>
            }
          />
        ) : (
          <EmptyState icon={<Ban size={16} aria-hidden />} title="No address is suppressed." />
        )
      ) : (
        <LinkList
          label="Suppressions"
          aria-busy={!data || isPlaceholderData}
          navigation
          rows={rows.map((s) => ({
            id: `${s.recipient}|${s.topic}`,
            href: suppressionPath(s.recipient),
            title: <Highlight text={s.recipient} query={search.q} />,
            detail: addedLine(s),
            end: <ReasonStatus reason={s.reason} />,
          }))}
          footer={
            data && total > 0 ? (
              <LoadMore {...more} onLoadMore={() => go({ page: wanted + 1 })} />
            ) : undefined
          }
        />
      )}
    </>
  );
}
