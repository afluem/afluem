import {
  Button,
  Card,
  CodeBlock,
  EmptyState,
  KeyValue,
  PageHeader,
  Panel,
  PanelSection,
  Status,
  Timeline,
  type TimelineItem,
  useToast,
} from "@afluem/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CloudOff, RefreshCw } from "lucide-react";
import {
  ApiError,
  api,
  type HttpExchange,
  type WebhookAttempt,
  type WebhookDeliveryDetail,
} from "../api/index.ts";
import { useAdmin, webhookDeliveryQuery, webhookQuery } from "../queries.ts";
import { useTitle } from "../title.ts";
import { ApiRequestButton } from "./api-request.tsx";
import { read, segment, write } from "./api-requests.ts";
import { errorText, failure } from "./copy.ts";
import { MESSAGES_PATH, stamp } from "./messages-model.ts";
import { DELIVERY_STATUS, duration, hostOf, webhookPath } from "./webhooks-model.ts";
import { when } from "./when.tsx";

/** What a delivery's page reads, then what Redeliver now writes. */
export const deliveryRequests = (id: string, deliveryId: string) => {
  const at = `/v1/webhooks/${segment(id)}`;
  return [
    read(`${at}/deliveries/${segment(deliveryId)}`),
    read(at),
    write("POST", `${at}/deliveries/${segment(deliveryId)}/redeliver`),
  ];
};

const ERROR_WORD: Record<NonNullable<WebhookAttempt["error"]>, string> = {
  timeout: "no response",
  connection_refused: "connection refused",
  tls: "TLS failed",
};

const time = (iso?: string) => (iso ? iso.slice(11, 23) : "-");

function attemptItem(a: WebhookAttempt, next?: string): TimelineItem {
  const code = a.response_code;
  const status: TimelineItem["status"] =
    code === undefined ? "fail" : code < 300 ? "ok" : code >= 500 ? "warn" : "fail";
  const what = a.error
    ? `${a.error === "timeout" ? "Timed out" : ERROR_WORD[a.error]} after ${duration(a.duration_ms)}.`
    : `${duration(a.duration_ms)}.${a.retry_after_seconds ? ` Retry-After ${a.retry_after_seconds}.` : ""}`;
  return {
    id: String(a.number),
    status,
    title: `Attempt ${a.number}: ${code ?? (a.error ? ERROR_WORD[a.error] : "-")}`,
    detail: `${a.redelivered ? "Redelivered. " : ""}${what}${next ? ` Next try at ${stamp(next)}.` : ""}`,
    time: when(a.started_at, time(a.started_at)),
  };
}

function timeline(d: WebhookDeliveryDetail): TimelineItem[] {
  const items = d.attempt_log.map((a, k) =>
    attemptItem(
      a,
      k === d.attempt_log.length - 1 ? d.next_attempt_at : d.attempt_log[k + 1]?.started_at,
    ),
  );
  if (d.status === "retrying" && d.next_attempt_at) {
    items.push({
      id: "next",
      status: "pending",
      title: `Attempt ${d.attempts + 1}`,
      detail: `Failed if not delivered by ${stamp(d.expires_at)}`,
      time: when(d.next_attempt_at, time(d.next_attempt_at).slice(0, 8)),
    });
  }
  return items;
}

const text = (x: HttpExchange) =>
  [x.start_line, ...x.headers.map((h) => `${h.name}: ${h.value}`), "", x.body ?? ""]
    .join("\n")
    .trimEnd();

export interface WebhookDeliveryPageProps {
  id: string;
  deliveryId: string;
}

/** One delivery of an event: each try, then the request as sent and the response as received. */
export function WebhookDeliveryPage({ id, deliveryId }: WebhookDeliveryPageProps) {
  const admin = useAdmin();
  const delivery = useQuery(webhookDeliveryQuery(id, deliveryId));
  const hook = useQuery(webhookQuery(id));
  const queryClient = useQueryClient();
  const toast = useToast();
  const redeliver = useMutation({
    mutationFn: () => api.redeliverWebhook(id, deliveryId),
    onSuccess: (next) => {
      queryClient.setQueryData(webhookDeliveryQuery(id, deliveryId).queryKey, next);
      const last = next.attempt_log[next.attempt_log.length - 1];
      toast.add({
        kind: next.status === "delivered" ? "ok" : "fail",
        title: `Redelivered, ${last?.response_code ?? "no response"}`,
      });
      return queryClient.invalidateQueries({ queryKey: ["webhooks"] });
    },
    onError: (error: Error) =>
      toast.add({
        kind: "fail",
        title: "The event was not redelivered.",
        description: errorText(error),
      }),
  });
  const off = hook.data?.status === "disabled";
  const d = delivery.data;

  useTitle(`${d?.event_type ?? "Delivery"}`);

  if (delivery.isError && !d) {
    const notFound = delivery.error instanceof ApiError && delivery.error.status === 404;
    return (
      <>
        <PageHeader
          back={{ label: "Endpoint", href: webhookPath(id) }}
          title={deliveryId}
          mono
          actions={<ApiRequestButton requests={deliveryRequests(id, deliveryId)} />}
        />
        <EmptyState
          icon={<CloudOff size={16} aria-hidden />}
          title={
            notFound ? "This delivery is not in the last 24 hours." : "The delivery did not load."
          }
          description={notFound ? undefined : failure(delivery.error)}
          action={
            <Button size="sm" render={<a href={webhookPath(id)} />}>
              All deliveries
            </Button>
          }
        />
      </>
    );
  }

  const last = d?.attempt_log[d.attempt_log.length - 1];
  return (
    <>
      <PageHeader
        back={{ label: d ? hostOf(d.endpoint) : "Endpoint", href: webhookPath(id) }}
        title={d?.event_type ?? "-"}
        mono
        sticky
        stickyAction={
          <Button
            size="sm"
            variant="primary"
            onClick={() => redeliver.mutate()}
            loading={redeliver.isPending}
            disabled={!admin || !d || !hook.data || off}
          >
            Redeliver now
          </Button>
        }
        actions={
          <>
            <ApiRequestButton requests={deliveryRequests(id, deliveryId)} />
            <Button
              variant="primary"
              onClick={() => redeliver.mutate()}
              loading={redeliver.isPending}
              disabled={!admin || !d || !hook.data || off}
            >
              <RefreshCw size={16} aria-hidden />
              Redeliver now
            </Button>
          </>
        }
      />
      {!d ? (
        <div aria-busy="true" className="af-split af-split--narrow">
          <Card title="Attempts" className="af-paper">
            <div className="h-64" />
          </Card>
        </div>
      ) : (
        <div className="af-split af-split--narrow">
          <div className="af-stack af-stack--loose">
            <Card
              className="af-paper"
              title="Attempts"
              aside={
                <Status
                  status={DELIVERY_STATUS[d.status].kind}
                  icon={d.status === "retrying" ? <RefreshCw size={14} aria-hidden /> : undefined}
                >
                  {DELIVERY_STATUS[d.status].word}
                </Status>
              }
            >
              <Timeline items={timeline(d)} />
            </Card>
            <CodeBlock title={`Request, attempt ${d.attempts}`} code={text(d.request)} copy />
            {d.response ? (
              <CodeBlock
                title={`Response, ${d.response_code ?? "-"} in ${duration(last?.duration_ms)}`}
                code={text(d.response)}
                copy
              />
            ) : (
              <Card title="Response">
                <p className="af-muted">{`No response, ${last?.error ? ERROR_WORD[last.error] : "-"}.`}</p>
              </Card>
            )}
          </div>
          <Panel label="Delivery facts">
            <PanelSection title="Delivery">
              <KeyValue
                wide
                items={[
                  { label: "Id", value: d.id, mono: true, copy: true },
                  { label: "Event", value: d.event_id, mono: true, copy: true },
                  ...(d.message_id
                    ? [
                        {
                          label: "Message",
                          value: (
                            <a
                              className="af-link af-mono"
                              href={`${MESSAGES_PATH}/${d.message_id}`}
                            >
                              {d.message_id}
                            </a>
                          ),
                        },
                      ]
                    : []),
                  {
                    label: "Endpoint",
                    value: (
                      <a className="af-link af-mono" href={webhookPath(d.webhook_id)}>
                        {hostOf(d.endpoint)}
                      </a>
                    ),
                  },
                ]}
              />
            </PanelSection>
            <PanelSection title="Retries">
              <KeyValue
                wide
                items={[
                  { label: "Attempt", value: `${d.attempts} of ${d.max_attempts}`, mono: true },
                  { label: "Next try", value: when(d.next_attempt_at), mono: true },
                  { label: "Gives up", value: when(d.expires_at), mono: true },
                ]}
              />
            </PanelSection>
          </Panel>
        </div>
      )}
    </>
  );
}
