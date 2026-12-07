import type { StatusKind } from "@afluem/react";
import type { WebhookDeliveryStatus } from "../api/index.ts";
import { many } from "../search.ts";

export const WEBHOOKS_PATH = "/infrastructure/webhooks";

export const webhookPath = (id: string) => `${WEBHOOKS_PATH}/${id}`;

export const deliveryPath = (id: string, deliveryId: string) =>
  `${WEBHOOKS_PATH}/${id}/deliveries/${deliveryId}`;

export const DELIVERY_STATUSES: WebhookDeliveryStatus[] = ["delivered", "retrying", "failed"];

export const DELIVERY_STATUS: Record<WebhookDeliveryStatus, { kind: StatusKind; word: string }> = {
  delivered: { kind: "ok", word: "Delivered" },
  retrying: { kind: "warn", word: "Retrying" },
  failed: { kind: "fail", word: "Failed" },
};

export interface DeliveriesSearch {
  status?: WebhookDeliveryStatus[];
  page?: number;
}

export function parseDeliveriesSearch(raw: Record<string, unknown>): DeliveriesSearch {
  const search: DeliveriesSearch = {};
  const status = many(raw.status).filter((s): s is WebhookDeliveryStatus =>
    DELIVERY_STATUSES.includes(s as WebhookDeliveryStatus),
  );
  if (status.length > 0) search.status = [...new Set(status)];
  const page = Number(raw.page);
  if (Number.isInteger(page) && page > 1) search.page = page;
  return search;
}

export function changeDeliveriesSearch(
  current: DeliveriesSearch,
  changes: Partial<DeliveriesSearch>,
) {
  const next: DeliveriesSearch = { ...current, ...changes };
  if (!("page" in changes)) delete next.page;
  if (!next.status?.length) delete next.status;
  return next;
}

export const hostOf = (url: string) => {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
};

export const duration = (ms?: number) =>
  ms === undefined ? "-" : `${ms.toLocaleString("en-US")} ms`;

export const retryWindow = (tries: number, seconds: number) =>
  `${tries} tries over ${Math.round(seconds / 3600)}h`;

/** The header that carries the signature of each request, as the server sends it. */
export const SIGNATURE_HEADER = "webhook-signature";

/** Each format's label and signature header: resend signs as Resend does, with svix-* headers. */
export const FORMATS = {
  afluem: { label: "Afluem", signature: SIGNATURE_HEADER },
  resend: { label: "Resend", signature: "svix-signature" },
  postmark: { label: "Postmark", signature: "authorization" },
  sendgrid: { label: "SendGrid", signature: "x-twilio-email-event-webhook-signature" },
  mailgun: { label: "Mailgun", signature: "signature.signature" },
} as const;

const clock = (iso: string) => `${iso.slice(11, 16)} UTC`;

/** The events an endpoint receives, in a few words. */
export const eventsLine = (events: string[]) =>
  events.includes("message.*") ? "Every message event" : events.join(", ");

/** The line under an endpoint in the list: how it delivered in 24 hours, or why it stopped. */
export function webhookLine(w: {
  status: "enabled" | "disabled";
  events: string[];
  disabled_at?: string;
  disabled_reason?: "failing" | "operator";
  retry: { tries: number };
  deliveries_24h: number;
  success_rate_24h?: number;
}) {
  const events = eventsLine(w.events);
  if (w.status === "disabled") {
    const when = w.disabled_at ? ` ${clock(w.disabled_at)}` : "";
    return w.disabled_reason === "operator"
      ? `${events}, disabled by hand${when}`
      : `${events}, disabled${when} after ${w.retry.tries} failed tries`;
  }
  const count = `${w.deliveries_24h.toLocaleString("en-US")} ${w.deliveries_24h === 1 ? "delivery" : "deliveries"}, 24h`;
  return w.success_rate_24h === undefined
    ? `${events}, ${count}`
    : `${events}, ${count}, ${(w.success_rate_24h * 100).toFixed(1)}% succeeded`;
}

/** The line under the title of the list: how many endpoints, and how many are off. */
export function webhooksSummary(statuses: ("enabled" | "disabled")[]) {
  const off = statuses.filter((s) => s === "disabled").length;
  const n = `${statuses.length} ${statuses.length === 1 ? "endpoint receives" : "endpoints receive"} this instance's events`;
  return off > 0 ? `${n}, ${off} disabled` : n;
}

/** The line under a delivery: when, what the endpoint answered and how long it took, and which try. */
export function deliveryLine(
  d: { response_code?: number; duration_ms?: number; attempts: number; created_at: string },
  tries: number,
) {
  const answer =
    d.response_code === undefined
      ? "no answer"
      : `${d.response_code}${d.duration_ms === undefined ? "" : ` in ${d.duration_ms.toLocaleString("en-US")} ms`}`;
  return `${d.created_at.slice(11, 19)} UTC, ${answer}, attempt ${d.attempts} of ${tries}`;
}
