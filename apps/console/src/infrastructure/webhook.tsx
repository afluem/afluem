import {
  Button,
  type Column,
  DataTable,
  EmptyState,
  FilterChip,
  KeyValue,
  LoadMore,
  Menu,
  PageHeader,
  Panel,
  PanelSection,
  Status,
  Toolbar,
  useToast,
} from "@afluem/react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, Pause, Play, RefreshCw, Webhook as WebhookIcon } from "lucide-react";
import { useEffect } from "react";
import { ApiError, api, type WebhookDelivery } from "../api/index.ts";
import { webhookDeliveriesQuery, webhookQuery } from "../queries.ts";
import { failure } from "./copy.ts";
import { stamp } from "./messages-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import { placeholder } from "./placeholder.tsx";
import {
  changeDeliveriesSearch,
  DELIVERY_STATUS,
  DELIVERY_STATUSES,
  type DeliveriesSearch,
  deliveryPath,
  duration,
  hostOf,
  retryWindow,
  WEBHOOKS_PATH,
} from "./webhooks-model.ts";

const PAGE = 25;
const dash = <span className="af-muted">-</span>;

const COLUMNS: Column<WebhookDelivery>[] = [
  {
    id: "event",
    header: "Event",
    width: 200,
    mono: true,
    cell: (d) => d.event_type,
  },
  {
    id: "status",
    header: "Status",
    width: 120,
    cell: (d) => (
      <Status
        status={DELIVERY_STATUS[d.status].kind}
        icon={d.status === "retrying" ? <RefreshCw size={14} aria-hidden /> : undefined}
      >
        {DELIVERY_STATUS[d.status].word}
      </Status>
    ),
  },
  { id: "code", header: "Code", width: 70, mono: true, cell: (d) => d.response_code ?? dash },
  {
    id: "attempt",
    header: "Attempt",
    width: 80,
    align: "end",
    mono: true,
    cell: (d) => d.attempts,
  },
  {
    id: "duration",
    header: "Duration",
    width: 110,
    align: "end",
    mono: true,
    cell: (d) => duration(d.duration_ms),
  },
  {
    id: "time",
    header: "Time, UTC",
    width: 140,
    align: "end",
    mono: true,
    cell: (d) => stamp(d.created_at),
  },
];

export interface WebhookPageProps {
  id: string;
  search: DeliveriesSearch;
  onSearchChange: (next: DeliveriesSearch) => void;
}

/** One endpoint: its deliveries over the last 24 hours and how it is set up. */
export function WebhookPage({ id, search, onSearchChange }: WebhookPageProps) {
  const hook = useQuery(webhookQuery(id));
  const queryClient = useQueryClient();
  const toast = useToast();
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["webhooks"] });
  const toggle = useMutation({
    mutationFn: (disable: boolean) => (disable ? api.disableWebhook(id) : api.enableWebhook(id)),
    onSuccess: (next, disable) => {
      toast.add({
        kind: "ok",
        title: `${disable ? "Disabled" : "Enabled"} ${hostOf(next.url)}`,
        undo: () => toggle.mutate(!disable),
      });
      return refresh();
    },
    onError: (error: Error, disable) =>
      toast.add({
        kind: "fail",
        title: disable ? "The webhook was not disabled." : "The webhook was not enabled.",
        description: error.message,
      }),
  });
  const w = hook.data;
  const wanted = search.page ?? 1;
  const go = (changes: Partial<DeliveriesSearch>) =>
    onSearchChange(changeDeliveriesSearch(search, changes));
  const list = useInfiniteQuery(webhookDeliveriesQuery(id, { status: search.status }));
  const { data, hasNextPage, isFetchingNextPage, isPlaceholderData, fetchNextPage } = list;
  const loaded = data?.pages.length ?? 0;

  useEffect(() => {
    if (data && !isPlaceholderData && loaded < wanted && hasNextPage && !isFetchingNextPage)
      void fetchNextPage();
  }, [data, isPlaceholderData, loaded, wanted, hasNextPage, isFetchingNextPage, fetchNextPage]);

  useEffect(() => {
    document.title = `${w?.url ?? "Webhook"} - afluem`;
  }, [w?.url]);

  if (hook.isError && !w) {
    const notFound = hook.error instanceof ApiError && hook.error.status === 404;
    return (
      <>
        <PageHeader crumbs="Webhooks" title={id} mono />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={notFound ? "This webhook is not on this instance." : "The webhook did not load."}
          description={notFound ? undefined : failure(hook.error)}
          action={
            <Button size="sm" render={<a href={WEBHOOKS_PATH} />}>
              All webhooks
            </Button>
          }
        />
      </>
    );
  }

  const cols = COLUMNS;
  const rows = data?.pages.flatMap((p) => p.data).slice(0, wanted * PAGE) ?? [];
  const total = data?.pages[0]?.total ?? 0;

  return (
    <>
      <PageHeader
        crumbs="Webhooks"
        title={w?.url ?? "-"}
        mono
        actions={
          w ? (
            <Button
              onClick={() => toggle.mutate(w.status === "enabled")}
              loading={toggle.isPending}
            >
              {w.status === "enabled" ? (
                <Pause size={16} aria-hidden />
              ) : (
                <Play size={16} aria-hidden />
              )}
              {w.status === "enabled" ? "Disable" : "Enable"}
            </Button>
          ) : undefined
        }
      />
      <div className="af-split">
        <div className="af-stack">
          <Toolbar
            end={
              search.status ? (
                <FilterChip
                  label="Status"
                  value={search.status.map((s) => DELIVERY_STATUS[s].word).join(" or ")}
                  onRemove={() => go({ status: undefined })}
                />
              ) : (
                <Menu.Root>
                  <Menu.Trigger render={<FilterChip label="Status" />} />
                  <Menu.Popup align="end">
                    {DELIVERY_STATUSES.map((s) => (
                      <Menu.Item key={s} onClick={() => go({ status: [s] })}>
                        {DELIVERY_STATUS[s].word}
                      </Menu.Item>
                    ))}
                  </Menu.Popup>
                </Menu.Root>
              )
            }
          >
            <h2>Deliveries</h2>
          </Toolbar>
          <DataTable
            label="Deliveries"
            columns={cols}
            rows={rows}
            rowKey={(d) => d.id}
            rowHref={(d) => deliveryPath(id, d.id)}
            rowNavigation
            pending={isPlaceholderData}
            {...(data ? {} : placeholder(cols, 10))}
            empty={
              data ? (
                <EmptyState
                  icon={<WebhookIcon size={16} aria-hidden />}
                  title={
                    search.status
                      ? "No delivery has this status."
                      : "No delivery in the last 24 hours."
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
                />
              ) : undefined
            }
          />
        </div>
        <Panel label="Webhook settings">
          <PanelSection title="Endpoint">
            <KeyValue
              wide
              items={[
                {
                  label: "Status",
                  value: !w ? (
                    "-"
                  ) : w.status === "enabled" ? (
                    <Status status="ok">Enabled</Status>
                  ) : (
                    <Status status="fail">Disabled</Status>
                  ),
                },
                ...(w?.disabled_at
                  ? [
                      { label: "Disabled", value: stamp(w.disabled_at), mono: true },
                      {
                        label: "Reason",
                        value:
                          w.disabled_reason === "operator"
                            ? "Disabled by hand"
                            : `${w.retry.tries} failed tries`,
                      },
                    ]
                  : []),
                { label: "Events", value: w?.events.join(", ") ?? "-", mono: true },
                {
                  label: "Success, 24h",
                  value:
                    w?.success_rate_24h === undefined
                      ? "-"
                      : `${formatPercent(w.success_rate_24h)}%`,
                  mono: true,
                },
                {
                  label: "Deliveries, 24h",
                  value: w ? formatCount(w.deliveries_24h) : "-",
                  mono: true,
                },
              ]}
            />
          </PanelSection>
          <PanelSection title="Signing">
            <KeyValue
              wide
              items={[
                { label: "Secret", value: w?.secret_hint ?? "-", mono: true },
                { label: "Header", value: "Afluem-Signature", mono: true },
              ]}
            />
          </PanelSection>
          <PanelSection title="Retries">
            <KeyValue
              wide
              items={[
                {
                  label: "Schedule",
                  value: w ? retryWindow(w.retry.tries, w.retry.window_seconds) : "-",
                  mono: true,
                },
                { label: "Then", value: "Disabled" },
              ]}
            />
          </PanelSection>
        </Panel>
      </div>
    </>
  );
}
