import type { StatusKind } from "@afluem/react";
import type {
  RequestLog,
  RequestLogDetail,
  RequestLogSource,
  RequestLogStatusClass,
  StatsWindow,
} from "../api/index.ts";
import { many, stringifySearch } from "../search.ts";
import { parseWindow } from "../windows.ts";

export const DEVELOPERS_PATH = "/infrastructure/developers";
export const REQUEST_LOGS_PATH = `${DEVELOPERS_PATH}/logs`;

export const REQUEST_SOURCES: RequestLogSource[] = ["api_key", "smtp", "console", "mcp"];
export const STATUS_CLASSES: RequestLogStatusClass[] = ["2xx", "4xx", "5xx"];

export const SOURCE_LABEL: Record<RequestLogSource, string> = {
  api_key: "API key",
  smtp: "SMTP",
  console: "Console",
  mcp: "MCP",
};

export const ACTOR_LABEL: Record<NonNullable<RequestLog["actor"]>["type"], string> = {
  api_key: "API key",
  user: "User",
  mcp_client: "MCP client",
};

/** What the request log's URL holds; defaults stay out of it. */
export interface RequestLogsSearch {
  window: StatsWindow;
  q?: string;
  source?: RequestLogSource[];
  status?: RequestLogStatusClass[];
  actor?: string;
  start?: string;
  end?: string;
  page?: number;
}

const STAMP = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?Z$/;

export function parseRequestLogsSearch(raw: Record<string, unknown>): RequestLogsSearch {
  const search: RequestLogsSearch = { window: parseWindow(raw.window) };
  const q = typeof raw.q === "string" ? raw.q.trim() : "";
  if (q) search.q = q;
  const source = many(raw.source).filter((s): s is RequestLogSource =>
    REQUEST_SOURCES.includes(s as RequestLogSource),
  );
  if (source.length > 0) search.source = [...new Set(source)];
  const status = many(raw.status).filter((s): s is RequestLogStatusClass =>
    STATUS_CLASSES.includes(s as RequestLogStatusClass),
  );
  if (status.length > 0) search.status = [...new Set(status)];
  if (typeof raw.actor === "string" && raw.actor.trim()) search.actor = raw.actor.trim();
  if (
    typeof raw.start === "string" &&
    typeof raw.end === "string" &&
    STAMP.test(raw.start) &&
    STAMP.test(raw.end)
  ) {
    search.start = raw.start;
    search.end = raw.end;
  }
  const page = Number(raw.page);
  if (Number.isInteger(page) && page > 1) search.page = page;
  return search;
}

/** A change to the search, filters or range starts again from the first page. */
export function changeRequestLogsSearch(
  current: RequestLogsSearch,
  changes: Partial<RequestLogsSearch>,
): RequestLogsSearch {
  const next = { ...current, ...changes };
  if (!("page" in changes)) delete next.page;
  if ("window" in changes) {
    delete next.start;
    delete next.end;
  }
  for (const key of Object.keys(next) as (keyof RequestLogsSearch)[]) {
    const value = next[key];
    if (value === undefined || value === "" || (Array.isArray(value) && value.length === 0)) {
      delete next[key];
    }
  }
  return next;
}

/** The list as the request log operation takes it. */
export function requestLogsQuery(search: RequestLogsSearch) {
  const { window, start, end, q, source, status, actor } = search;
  return { ...(start && end ? { start, end } : { window }), q, source, status, actor };
}

export const requestLogsHref = (search?: RequestLogsSearch) =>
  `${REQUEST_LOGS_PATH}${search ? stringifySearch({ ...search }) : ""}`;

/** A request, opened from the log: the list stays in the URL, without its page. */
export function requestLogHref(id: string, search?: RequestLogsSearch) {
  if (!search) return `${REQUEST_LOGS_PATH}/${encodeURIComponent(id)}`;
  const { page: _page, ...list } = search;
  return `${REQUEST_LOGS_PATH}/${encodeURIComponent(id)}${stringifySearch({ ...list })}`;
}

/** 2xx is ok, 4xx a refusal the caller can fix, 5xx a failure of the instance; SMTP by its first digit. */
export function statusKind(status: number): StatusKind {
  if (status < 400) return "ok";
  if (status < 500) return "warn";
  return "fail";
}

/** "POST /v1/emails"; "SMTP DATA" for a submission and "MCP list_domains" for a tool call. */
export const requestLine = (r: RequestLog) => {
  if (r.source === "smtp") return `SMTP ${r.operation ?? ""}`.trim();
  if (r.source === "mcp" && r.operation) return `MCP ${r.operation}`;
  return `${r.method} ${r.path}`;
};

/** Who made the request as the list prints it: the key, the user, or the client for its person. */
export function actorText(r: RequestLog) {
  if (!r.actor) return "Not signed in";
  if (r.actor.on_behalf_of) return `${r.actor.name} for ${r.actor.on_behalf_of}`;
  return r.actor.name;
}

/** "84 ms", "1.2 s". */
export const durationText = (ms: number) =>
  ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)} s`;

const formatCount = (n: number) => n.toLocaleString("en-US");

/** The line under the title: how many requests the list holds and over what. */
export function requestLogsCount(
  total: number,
  capped: boolean,
  over: { filtered: boolean; window: StatsWindow; range: boolean },
) {
  const n = `${formatCount(total)}${capped ? "+" : ""}`;
  const noun = `${total === 1 && !capped ? "request" : "requests"}${over.filtered ? " match" : ""}`;
  if (over.range) return `${n} ${noun} in this range`;
  return `${n} ${noun} in the last ${over.window}`;
}

const headerLines = (headers: Record<string, string>) =>
  Object.entries(headers).map(([name, value]) => `${name}: ${value}`);

/** The request as it arrived: the request line and headers over HTTP, the session for SMTP. */
export function requestText(r: RequestLogDetail) {
  if (r.source === "smtp") return r.request.body ?? "";
  const line = `${r.method} ${r.path}${r.query ? `?${r.query}` : ""}`;
  return [line, ...headerLines(r.request.headers), "", r.request.body ?? ""].join("\n").trimEnd();
}

/** The answer as it left: the status line and headers over HTTP, the reply for SMTP. */
export function responseText(r: RequestLogDetail) {
  if (r.source === "smtp") return r.response.body ?? String(r.status);
  return [`HTTP/1.1 ${r.status}`, ...headerLines(r.response.headers), "", r.response.body ?? ""]
    .join("\n")
    .trimEnd();
}

/** ", body cut" after the title of a cut body; ", body not kept" when the instance keeps none. */
export function cutText(part: { body?: string | null; body_truncated: boolean }) {
  if (!part.body_truncated) return "";
  return part.body ? ", body cut" : ", body not kept";
}
