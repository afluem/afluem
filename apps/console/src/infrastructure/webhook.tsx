import {
  Alert,
  Button,
  Dialog,
  EmptyState,
  KeyValue,
  LinkList,
  LoadMore,
  Metric,
  Metrics,
  PageHeader,
  Section,
  Segmented,
  Status,
  useToast,
} from "@afluem/react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, Pause, Play, RefreshCw, Trash2, Webhook as WebhookIcon } from "lucide-react";
import { ApiError, api, type WebhookDeliveryStatus } from "../api/index.ts";
import {
  PAGE_SIZE,
  useAdmin,
  useWantedPages,
  webhookDeliveriesQuery,
  webhookQuery,
} from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, segment, write } from "./api-requests.ts";
import { errorText, failure } from "./copy.ts";
import { stamp } from "./messages-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";
import {
  changeDeliveriesSearch,
  DELIVERY_STATUS,
  DELIVERY_STATUSES,
  type DeliveriesSearch,
  deliveryLine,
  deliveryPath,
  eventsLine,
  FORMATS,
  hostOf,
  retryWindow,
  WEBHOOKS_PATH,
} from "./webhooks-model.ts";
import { when } from "./when.tsx";

/** What an endpoint's page reads with the status of the URL, then what its actions write. */
export const webhookRequests = (id: string, search: DeliveriesSearch, enabled?: boolean) => {
  const at = `/v1/webhooks/${segment(id)}`;
  return [
    read(at),
    read(`${at}/deliveries`, { status: search.status, limit: PAGE_SIZE }),
    ...(enabled === undefined ? [] : [write("POST", `${at}/${enabled ? "disable" : "enable"}`)]),
    write("DELETE", at),
  ];
};

export interface WebhookPageProps {
  id: string;
  search: DeliveriesSearch;
  onSearchChange: (next: DeliveriesSearch) => void;
  /** Called once the endpoint is removed, to leave its page. */
  onRemoved: () => void;
}

function DeleteWebhook({ id, url, onRemoved }: { id: string; url: string; onRemoved: () => void }) {
  const queryClient = useQueryClient();
  const toast = useToast();
  const remove = useMutation({
    mutationFn: () => api.deleteWebhook(id),
    onSuccess: () => {
      toast.add({ kind: "ok", title: `Removed ${hostOf(url)}` });
      onRemoved();
      return queryClient.invalidateQueries({ queryKey: ["webhooks"] });
    },
    onError: (error: Error) =>
      toast.add({
        kind: "fail",
        title: "The webhook was not removed.",
        description: errorText(error),
      }),
  });
  return (
    <Dialog.Root>
      <Dialog.Trigger render={<Button variant="ghost" loading={remove.isPending} />}>
        <Trash2 size={16} aria-hidden />
        Remove
      </Dialog.Trigger>
      <Dialog.Popup>
        <Dialog.Body>
          <Dialog.Title>{`Remove ${hostOf(url)}?`}</Dialog.Title>
          <Dialog.Description>
            The endpoint receives no more events and its deliveries are deleted. A removed endpoint
            cannot be restored; add it again for a new signing secret.
          </Dialog.Description>
        </Dialog.Body>
        <Dialog.Footer>
          <Dialog.Close render={<Button />}>Cancel</Dialog.Close>
          <Dialog.Close render={<Button variant="danger" onClick={() => remove.mutate()} />}>
            Remove endpoint
          </Dialog.Close>
        </Dialog.Footer>
      </Dialog.Popup>
    </Dialog.Root>
  );
}

/** One endpoint: its deliveries over the last 24 hours and how it is set up. */
export function WebhookPage({ id, search, onSearchChange, onRemoved }: WebhookPageProps) {
  const admin = useAdmin();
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
        description: errorText(error),
      }),
  });
  const w = hook.data;
  const wanted = search.page ?? 1;
  const go = (changes: Partial<DeliveriesSearch>) =>
    onSearchChange(changeDeliveriesSearch(search, changes));
  const list = useInfiniteQuery(webhookDeliveriesQuery(id, { status: search.status }));
  const { data, isPlaceholderData } = list;
  const { rows, total, more } = useWantedPages(list, wanted);

  useTitle(`${w?.url ?? "Webhook"}`);

  if (hook.isError && !w) {
    const notFound = hook.error instanceof ApiError && hook.error.status === 404;
    return (
      <>
        <PageHeader
          back={{ label: "Webhooks", href: WEBHOOKS_PATH }}
          title={id}
          mono
          actions={<ApiRequestButton requests={webhookRequests(id, search)} />}
        />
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

  const statusOf = (status: WebhookDeliveryStatus) => (
    <Status
      status={DELIVERY_STATUS[status].kind}
      icon={status === "retrying" ? <RefreshCw size={14} aria-hidden /> : undefined}
    >
      {DELIVERY_STATUS[status].word}
    </Status>
  );
  const filter: string = search.status?.length === 1 ? (search.status[0] ?? "all") : "all";
  const stamped = (iso?: string) => (iso ? `${stamp(iso)} UTC` : "-");

  return (
    <>
      <PageHeader
        back={{ label: "Webhooks", href: WEBHOOKS_PATH }}
        title={w?.url ?? id}
        mono
        sticky
        stickyAction={
          w && admin ? (
            <Button
              size="sm"
              variant={w.status === "enabled" ? undefined : "primary"}
              onClick={() => toggle.mutate(w.status === "enabled")}
              loading={toggle.isPending}
            >
              {w.status === "enabled" ? "Disable" : "Enable"}
            </Button>
          ) : undefined
        }
        status={
          w ? (
            w.status === "enabled" ? (
              <Status status="ok">Enabled</Status>
            ) : (
              <Status status="fail">Disabled</Status>
            )
          ) : null
        }
        description={w ? <>Added {when(w.created_at, stamped(w.created_at))}</> : "\u00a0"}
        actions={
          w ? (
            <>
              <ApiRequestButton requests={webhookRequests(id, search, w.status === "enabled")} />
              {admin ? <DeleteWebhook id={id} url={w.url} onRemoved={onRemoved} /> : null}
              <Button
                variant={w.status === "enabled" ? undefined : "primary"}
                onClick={() => toggle.mutate(w.status === "enabled")}
                loading={toggle.isPending}
                disabled={!admin}
              >
                {w.status === "enabled" ? (
                  <Pause size={16} aria-hidden />
                ) : (
                  <Play size={16} aria-hidden />
                )}
                {w.status === "enabled" ? "Disable" : "Enable"}
              </Button>
            </>
          ) : undefined
        }
      />
      {w?.status === "disabled" ? (
        <Alert
          tone={w.disabled_reason === "operator" ? "info" : "fail"}
          title={
            w.disabled_reason === "operator"
              ? `${hostOf(w.url)} was disabled by hand at ${stamped(w.disabled_at)}.`
              : `Deliveries to ${hostOf(w.url)} stopped at ${stamped(w.disabled_at)} after ${w.retry.tries} failed tries.`
          }
        >
          {w.disabled_reason === "operator"
            ? "It receives no events until it is enabled."
            : "Fix the endpoint so it answers 2xx, then enable it."}
        </Alert>
      ) : null}
      <Metrics aria-busy={!w}>
        <Metric label="Deliveries, 24h" value={w ? formatCount(w.deliveries_24h) : "-"} />
        <Metric
          label="Succeeded, 24h"
          value={formatPercent(w?.success_rate_24h ?? null)}
          unit={w?.success_rate_24h === undefined ? undefined : "%"}
        />
        <Metric
          label="Last delivery"
          value={
            w?.last_delivery_at
              ? when(w.last_delivery_at, stamp(w.last_delivery_at).slice(0, 11))
              : "-"
          }
          unit={w?.last_delivery_at ? "UTC" : undefined}
        />
      </Metrics>
      <Section
        title="Deliveries"
        description="Each event sent to this endpoint in the last 24 hours, the newest first."
        aside={
          <Segmented
            label="Delivery status"
            value={filter}
            onValueChange={(value) =>
              go({ status: value === "all" ? undefined : [value as WebhookDeliveryStatus] })
            }
            options={[
              { value: "all", label: "All" },
              ...DELIVERY_STATUSES.map((st) => ({ value: st, label: DELIVERY_STATUS[st].word })),
            ]}
          />
        }
      >
        {data && rows.length === 0 ? (
          <EmptyState
            icon={<WebhookIcon size={16} aria-hidden />}
            title={
              search.status ? "No delivery has this status." : "No delivery in the last 24 hours."
            }
          />
        ) : (
          <LinkList
            label="Deliveries"
            aria-busy={!data || isPlaceholderData}
            navigation
            rows={rows.map((d) => ({
              id: d.id,
              href: deliveryPath(id, d.id),
              title: d.event_type,
              mono: true,
              detail: deliveryLine(d, w?.retry.tries ?? d.attempts),
              end: statusOf(d.status),
            }))}
            footer={
              data && total > 0 ? (
                <LoadMore {...more} onLoadMore={() => go({ page: wanted + 1 })} />
              ) : undefined
            }
          />
        )}
      </Section>
      <Section
        title="Settings"
        description="What this endpoint receives and how each request is signed."
      >
        <KeyValue
          wide
          items={[
            { label: "Id", value: id, mono: true, copy: true },
            { label: "URL", value: w?.url ?? "-", mono: true, copy: Boolean(w) },
            { label: "Events", value: w ? eventsLine(w.events) : "-" },
            { label: "Secret", value: w?.secret_hint ?? "-", mono: true },
            { label: "Format", value: w ? FORMATS[w.format].label : "-" },
            {
              label: "Signature",
              value: FORMATS[w?.format ?? "afluem"].signature,
              mono: true,
              copy: true,
            },
            {
              label: "Retries",
              value: w
                ? `${retryWindow(w.retry.tries, w.retry.window_seconds)}, then the endpoint is disabled`
                : "-",
            },
          ]}
        />
      </Section>
    </>
  );
}
