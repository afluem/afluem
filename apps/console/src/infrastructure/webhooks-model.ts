import type { StatusKind } from "@afluem/react";
import type { WebhookDeliveryStatus } from "../api/index.ts";
import { many, stringifySearch } from "../search.ts";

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

export const webhookHref = (id: string, search: DeliveriesSearch = {}) =>
  `${webhookPath(id)}${stringifySearch({ ...search })}`;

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
