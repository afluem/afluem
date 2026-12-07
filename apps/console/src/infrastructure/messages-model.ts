import type { StatusKind } from "@afluem/react";
import type {
  EngagementCounts,
  EngagementType,
  MessageDetail,
  MessageStatus,
  StatsWindow,
} from "../api/index.ts";
import { ENGAGEMENT_TYPES, MESSAGE_STATUSES } from "../api/index.ts";
import { many, stringifySearch } from "../search.ts";
import { parseWindow } from "../windows.ts";
import { REPLY_CATEGORY_LABEL } from "./copy.ts";

export const MESSAGES_PATH = "/infrastructure/messages";

/** What the Messages URL holds; defaults stay out of it. */
export interface MessagesSearch {
  window: StatsWindow;
  q?: string;
  status?: MessageStatus[];
  source?: string[];
  mailbox?: string[];
  sending_domain?: string[];
  ip_pool?: string[];
  ip?: string[];
  engagement?: EngagementType[];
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
  const engagement = many(raw.engagement).filter((e): e is EngagementType =>
    ENGAGEMENT_TYPES.includes(e as EngagementType),
  );
  if (engagement.length > 0) search.engagement = [...new Set(engagement)];
  const source = many(raw.source);
  if (source.length > 0) search.source = [...new Set(source)];
  for (const key of ["mailbox", "sending_domain", "ip_pool", "ip"] as const) {
    const values = [...new Set(many(raw[key]))];
    if (values.length > 0) search[key] = values;
  }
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

export const ENGAGEMENT_WORD: Record<EngagementType, string> = {
  opened: "Opened",
  clicked: "Clicked",
};

/** The opens and clicks of a message, or nothing before the first. */
export function engagementLine(e?: EngagementCounts): string | undefined {
  if (!e || e.opens + e.clicks === 0) return undefined;
  const opens = `${e.opens} ${e.opens === 1 ? "open" : "opens"}`;
  return e.clicks ? `${opens}, ${e.clicks} ${e.clicks === 1 ? "click" : "clicks"}` : opens;
}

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

/** The list a message was opened from, as the message operation takes it. */
export function listQuery(search: MessagesSearch) {
  const {
    window,
    start,
    end,
    q,
    status,
    source,
    mailbox,
    sending_domain,
    ip_pool,
    ip,
    engagement,
    sort,
  } = search;
  return {
    ...(start && end ? { start, end } : { window }),
    q,
    status,
    source,
    mailbox,
    sending_domain,
    ip_pool,
    ip,
    engagement,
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

const formatCount = (n: number) => n.toLocaleString("en-US");

/** The line under the page title: how many messages the list holds and over what. */
export function messagesCount(
  total: number,
  capped: boolean,
  over: { filtered: boolean; window: StatsWindow; range: boolean },
): string {
  const n = `${formatCount(total)}${capped ? "+" : ""}`;
  const noun = `${total === 1 && !capped ? "message" : "messages"}${over.filtered ? " match" : ""}`;
  if (over.range) return `${n} ${noun} in this range`;
  return `${n} ${noun} in the last ${over.window}`;
}

export interface MessageIssue {
  tone: "info" | "warn" | "fail";
  title: string;
  text: string;
}

const domainOf = (address: string) => address.split("@").at(-1) ?? address;

/** What a message that is not delivered waits on, or why it was returned. */
export function messageIssue(m: MessageDetail): MessageIssue | undefined {
  const last = m.sessions.at(-1);
  const n = m.sessions.length;
  if (m.status === "deferred" && n === 0)
    return {
      tone: "info",
      title: "This message waits for its first attempt.",
      text: `It was queued for ${m.mailbox.label} at ${stamp(m.created_at)} UTC; the first try is at ${stamp(m.next_attempt_at)} UTC.`,
    };
  if (m.status === "deferred")
    return {
      tone: "warn",
      title: `${m.mailbox.label} has deferred this message ${n === 1 ? "once" : `${n} times`}.`,
      text: `${n === 1 ? "The attempt" : "The last attempt"} got: ${last?.reply_text ?? "no reply"}. The next try is at ${stamp(m.next_attempt_at)} UTC; if it is not delivered by ${stamp(m.expires_at)} UTC, it is returned to the sender.`,
    };
  if (m.status !== "returned") return undefined;
  const cause = m.last_reply?.category;
  if (cause === "expired")
    return {
      tone: "fail",
      title: `${m.mailbox.label} did not take this message before its queue lifetime ran out.`,
      text: `${formatCount(n)} ${n === 1 ? "attempt was" : "attempts were"} deferred; the message went back to the sender at ${stamp(m.finished_at)} UTC.`,
    };
  return {
    tone: "fail",
    title: `${domainOf(m.to)} refused this message${cause ? `: ${REPLY_CATEGORY_LABEL[cause].toLowerCase()}` : ""}.`,
    text: `${last ? `Attempt ${last.number} got: ${last.reply_text}. ` : ""}A permanent refusal ends the attempts.`,
  };
}
