import type { StatusKind } from "@afluem/react";
import type { MessageStatus, StatsWindow } from "../api/index.ts";
import { MESSAGE_STATUSES } from "../api/index.ts";
import { many, stringifySearch } from "../search.ts";
import { parseWindow } from "../windows.ts";

export const MESSAGES_PATH = "/infrastructure/messages";

/** What the Messages URL holds; defaults stay out of it. */
export interface MessagesSearch {
  window: StatsWindow;
  q?: string;
  status?: MessageStatus[];
  source?: string[];
  provider?: string[];
  sending_domain?: string[];
  ip_pool?: string[];
  ip?: string[];
  newsletter?: string;
  journey?: string;
  start?: string;
  end?: string;
  sort?: "created_at";
  page?: number;
}

export function parseMessagesSearch(raw: Record<string, unknown>): MessagesSearch {
  const search: MessagesSearch = { window: parseWindow(raw.window) };
  const q = typeof raw.q === "string" ? raw.q.trim() : "";
  if (q) search.q = q;
  const status = many(raw.status).filter((s): s is MessageStatus =>
    MESSAGE_STATUSES.includes(s as MessageStatus),
  );
  if (status.length > 0) search.status = [...new Set(status)];
  const source = many(raw.source);
  if (source.length > 0) search.source = [...new Set(source)];
  for (const key of ["provider", "sending_domain", "ip_pool", "ip"] as const) {
    const values = [...new Set(many(raw[key]))];
    if (values.length > 0) search[key] = values;
  }
  const newsletter = typeof raw.newsletter === "string" ? raw.newsletter.trim() : "";
  if (newsletter) search.newsletter = newsletter.slice(0, 100);
  const journey = typeof raw.journey === "string" ? raw.journey.trim() : "";
  if (journey && !newsletter) search.journey = journey.slice(0, 100);
  const stamp = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?Z$/;
  if (
    typeof raw.start === "string" &&
    typeof raw.end === "string" &&
    stamp.test(raw.start) &&
    stamp.test(raw.end)
  ) {
    search.start = raw.start;
    search.end = raw.end;
  }
  if (raw.sort === "created_at") search.sort = "created_at";
  const page = Number(raw.page);
  if (Number.isInteger(page) && page > 1) search.page = page;
  return search;
}

/** A change to the search, filters, sort or range starts again from the first page. */
export function changeMessagesSearch(
  current: MessagesSearch,
  changes: Partial<MessagesSearch>,
): MessagesSearch {
  const next = { ...current, ...changes };
  if (!("page" in changes)) delete next.page;
  if ("window" in changes) {
    delete next.start;
    delete next.end;
  }
  for (const key of Object.keys(next) as (keyof MessagesSearch)[]) {
    const value = next[key];
    if (value === undefined || value === "" || (Array.isArray(value) && value.length === 0)) {
      delete next[key];
    }
  }
  return next;
}

export const STATUS_WORD: Record<MessageStatus, string> = {
  sent: "Sent",
  delivered: "Delivered",
  deferred: "Deferred",
  returned: "Returned",
};

export const STATUS_KIND: Record<MessageStatus, StatusKind> = {
  sent: "info",
  delivered: "ok",
  deferred: "warn",
  returned: "fail",
};

const pad = (n: number) => String(n).padStart(2, "0");

/** The time a message was accepted, in UTC: the time of day for 1h and 24h, with the day for 7d. */
export function messageTime(iso: string, window: StatsWindow) {
  const d = new Date(iso);
  const time = `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`;
  if (window === "7d") return `${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ${time}`;
  return `${time}:${pad(d.getUTCSeconds())}`;
}

/** "2026-11-30 14:31:07 UTC", for the title of a time cell. */
export const fullTime = (iso: string) => `${iso.slice(0, 10)} ${iso.slice(11, 19)} UTC`;

/** The list a message was opened from, as the message operation takes it. */
export function listQuery(search: MessagesSearch) {
  const {
    window,
    start,
    end,
    q,
    status,
    source,
    provider,
    sending_domain,
    ip_pool,
    ip,
    newsletter,
    journey,
    sort,
  } = search;
  return {
    ...(start && end ? { start, end } : { window }),
    q,
    status,
    source,
    provider,
    sending_domain,
    ip_pool,
    ip,
    newsletter,
    journey,
    sort: sort ?? ("-created_at" as const),
  };
}

/** A message, opened from a list: the list stays in the URL, without its page. */
export function messageHref(id: string, search: MessagesSearch, tab?: "headers") {
  const { page: _page, ...list } = search;
  return `${MESSAGES_PATH}/${id}${tab ? `/${tab}` : ""}${stringifySearch({ ...list })}`;
}

export function listHref(search: MessagesSearch) {
  return `${MESSAGES_PATH}${stringifySearch({ ...search })}`;
}

/** "11-30 14:28:40", in UTC. */
export const stamp = (iso?: string) => (iso ? `${iso.slice(5, 10)} ${iso.slice(11, 19)}` : "-");
