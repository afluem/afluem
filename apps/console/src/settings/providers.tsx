import {
  Button,
  Card,
  type Column,
  DataTable,
  EmptyState,
  LoadMore,
  PageHeader,
  ShareBar,
  Status,
  useShortcut,
} from "@afluem/react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { CloudOff, Plus, Server } from "lucide-react";
import type { ProviderRegion } from "../api/index.ts";
import { failure } from "../infrastructure/copy.ts";
import { dash, placeholder } from "../infrastructure/placeholder.tsx";
import { PAGE_SIZE, providerConnectionsQuery, useAdmin, useWantedPages } from "../queries.ts";
import { useTitle } from "../title.ts";
import {
  BOUNCE_PAUSE,
  BOUNCE_REVIEW,
  COMPLAINT_PAUSE,
  COMPLAINT_REVIEW,
  CONNECT_PROVIDER_PATH,
  clock,
  count,
  MODE_LABEL,
  PROVIDER_LABEL,
  type ProvidersSearch,
  percentOf,
  providerPath,
} from "./providers-model.ts";

export const accountAccess = (r: ProviderRegion) =>
  r.production ? <Status status="ok">Production</Status> : <Status status="warn">Sandbox</Status>;

const QUOTA: Column<ProviderRegion> = {
  id: "quota",
  header: "Sent, 24h",
  cell: (r) => {
    const share = r.max_24h_send > 0 ? r.sent_last_24h / r.max_24h_send : 0;
    return (
      <ShareBar value={Math.min(1, share)} tone={share > 0.85 ? "warn" : "neutral"}>
        {`${Math.round(share * 100)}%`}
      </ShareBar>
    );
  },
  detail: (r) => (
    <span className="af-mono">{`${count(r.sent_last_24h)} of ${count(r.max_24h_send)}, ${r.max_send_rate}/s`}</span>
  ),
};

const BOUNCE: Column<ProviderRegion> = {
  id: "bounce",
  header: `Bounce, ${percentOf(BOUNCE_REVIEW, 0)}`,
  width: 125,
  cell: (r) =>
    r.bounce_rate === undefined ? (
      dash
    ) : (
      <ShareBar
        value={Math.min(1, r.bounce_rate / BOUNCE_PAUSE)}
        threshold={BOUNCE_REVIEW / BOUNCE_PAUSE}
        tone={r.bounce_rate >= BOUNCE_REVIEW ? "warn" : "neutral"}
      >
        {percentOf(r.bounce_rate, 1)}
      </ShareBar>
    ),
};

const COMPLAINT: Column<ProviderRegion> = {
  id: "complaint",
  header: `Complaint, ${percentOf(COMPLAINT_REVIEW, 1)}`,
  width: 135,
  cell: (r) =>
    r.complaint_rate === undefined ? (
      dash
    ) : (
      <ShareBar
        value={Math.min(1, r.complaint_rate / COMPLAINT_PAUSE)}
        threshold={COMPLAINT_REVIEW / COMPLAINT_PAUSE}
        tone={r.complaint_rate >= COMPLAINT_REVIEW ? "warn" : "neutral"}
      >
        {percentOf(r.complaint_rate, 2)}
      </ShareBar>
    ),
};

export const REGION_HEALTH: Column<ProviderRegion>[] = [
  {
    id: "region",
    header: "Region",
    width: 120,
    mono: true,
    cell: (r) => r.region,
    detail: accountAccess,
  },
  QUOTA,
  BOUNCE,
  COMPLAINT,
];

const HEALTH = {
  ok: { kind: "ok", word: "Ok" },
  warn: { kind: "warn", word: "Warning" },
  fail: { kind: "fail", word: "Failing" },
} as const;

const CONNECTION_COLUMNS: Column<ProviderRegion>[] = [
  {
    id: "provider",
    header: "Provider",
    cell: (r) => PROVIDER_LABEL[r.provider],
    detail: (r) => <span className="af-mono">{r.account_id}</span>,
  },
  { id: "region", header: "Region", width: 110, mono: true, cell: (r) => r.region },
  { id: "mode", header: "Mode", width: 100, cell: (r) => MODE_LABEL[r.mode] },
  { id: "access", header: "Account", width: 120, cell: accountAccess },
  {
    id: "health",
    header: "Health",
    width: 100,
    cell: (r) => <Status status={HEALTH[r.health].kind}>{HEALTH[r.health].word}</Status>,
  },
  {
    id: "lag",
    header: "Queue lag",
    width: 100,
    align: "end",
    mono: true,
    cell: (r) => (r.queue_lag_seconds === undefined ? dash : `${r.queue_lag_seconds} s`),
  },
  {
    id: "last",
    header: "Last event, UTC",
    width: 140,
    align: "end",
    mono: true,
    cell: (r) => (r.last_event_at ? clock(r.last_event_at) : dash),
  },
];

const withoutDetail = <Row,>(columns: Column<Row>[]) =>
  columns.map((c) => ({ ...c, detail: undefined }));

export interface ProvidersProps {
  search: ProvidersSearch;
  onSearchChange: (next: ProvidersSearch) => void;
  onNavigate: (href: string) => void;
}

export function ProvidersPage({ search, onSearchChange, onNavigate }: ProvidersProps) {
  const admin = useAdmin();
  const wanted = search.page ?? 1;
  const list = useInfiniteQuery(providerConnectionsQuery());
  const { data, isPlaceholderData } = list;
  const { rows, total, more } = useWantedPages(list, wanted);

  useTitle("Providers");
  useShortcut({
    keys: "c",
    description: "Connect a provider",
    group: "Providers",
    run: () => onNavigate(CONNECT_PROVIDER_PATH),
  });

  const header = (
    <PageHeader
      crumbs="Settings"
      title="Providers"
      actions={
        admin ? (
          <Button variant="primary" render={<a href={CONNECT_PROVIDER_PATH} />}>
            <Plus size={16} aria-hidden />
            Connect a provider
          </Button>
        ) : undefined
      }
    />
  );

  if (list.isError && !data) {
    return (
      <>
        {header}
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title="The providers did not load."
          description={failure(list.error)}
        />
      </>
    );
  }

  const key = (r: ProviderRegion) => `${r.connection_id}:${r.region}`;
  return (
    <>
      {header}
      <DataTable
        label="Provider connections"
        columns={CONNECTION_COLUMNS}
        rows={rows}
        rowKey={key}
        rowHref={(r) => providerPath(r.connection_id)}
        rowNavigation
        pending={isPlaceholderData}
        {...(data ? {} : placeholder(withoutDetail(CONNECTION_COLUMNS), 2))}
        empty={
          data ? (
            <EmptyState
              icon={<Server size={16} aria-hidden />}
              title="No provider connected yet."
              action={
                <Button variant="primary" size="sm" render={<a href={CONNECT_PROVIDER_PATH} />}>
                  Connect a provider
                </Button>
              }
            />
          ) : undefined
        }
        footer={
          data && total > PAGE_SIZE ? (
            <LoadMore {...more} onLoadMore={() => onSearchChange({ page: wanted + 1 })} />
          ) : undefined
        }
      />
      {rows.length > 0 || !data ? (
        <Card title="Account health" aside={<p>Amazon SES, now</p>}>
          <DataTable
            bare
            label="Account health by region"
            columns={REGION_HEALTH}
            rows={rows}
            rowKey={key}
            {...(data ? {} : placeholder(withoutDetail(REGION_HEALTH), 2))}
          />
        </Card>
      ) : null}
    </>
  );
}
