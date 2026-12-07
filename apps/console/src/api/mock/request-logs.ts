import { ApiError } from "../errors.ts";
import type {
  ListRequestLogsQuery,
  RequestLog,
  RequestLogDetail,
  RequestLogList,
  RequestLogStatusClass,
} from "../types.ts";
import { SOURCES } from "./catalog.ts";
import type { Log } from "./engine.ts";
import { findMessage, words } from "./messages.ts";
import { noise } from "./random.ts";
import { resolveRange } from "./stats.ts";
import { checkLimit, iso, messagePage, numbersOf, uuidOf } from "./wire.ts";

const HOUR = 3600;
const REDACTED = "[redacted]";
const JSON_TYPE = { "Content-Type": "application/json" };

type Detail = Omit<RequestLogDetail, keyof RequestLog>;
type Synthetic = RequestLog & Detail;

/** A row of the log: a message a key queued (by its position) or a request that queued none. */
interface Entry {
  at: number;
  message?: number;
  synthetic?: Synthetic;
}

const ANA = {
  type: "user" as const,
  id: "00000001-0000-7000-8000-0000000000e1",
  name: "ana@example.com",
};
const TIAGO = {
  type: "user" as const,
  id: "00000002-0000-7000-8000-0000000000e1",
  name: "tiago.ferraz@example.com",
};
const CLAUDE_CODE = {
  type: "mcp_client" as const,
  id: "cli_7Kq2mXo9TbR4vWc1nZy8aD",
  name: "Claude Code",
  on_behalf_of: "ana@example.com",
  grant_id: "4f1c9a2e-8b3d-4e6f-9a1b-2c3d4e5f6a7b",
};
const CURSOR = {
  type: "mcp_client" as const,
  id: "cli_3Fh8sLp2QwE6yUa0rTn5bG",
  name: "Cursor",
  on_behalf_of: "tiago.ferraz@example.com",
  grant_id: "9e8d7c6b-5a4f-4e3d-8c2b-1a0f9e8d7c6b",
};
const keyActor = (id: string) => {
  const source = SOURCES.find((s) => s.id === id);
  return { type: "api_key" as const, id, name: source?.name ?? id };
};

const BROWSER =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_6) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36";

interface Call {
  method: string;
  path: string;
  operation: string;
  status: number;
  query?: string;
  body?: string;
  answer?: string;
}

const CONSOLE_CALLS: Call[] = [
  {
    method: "GET",
    path: "/v1/stats/delivery",
    operation: "getDeliveryStats",
    status: 200,
    query: "window=24h",
  },
  { method: "GET", path: "/v1/stats/queue", operation: "getStatsQueue", status: 200 },
  { method: "GET", path: "/v1/findings", operation: "listFindings", status: 200 },
  {
    method: "GET",
    path: "/v1/messages",
    operation: "listMessages",
    status: 200,
    query: "window=24h&status=returned",
  },
  { method: "GET", path: "/v1/domains", operation: "listDomains", status: 200 },
  { method: "GET", path: "/v1/me", operation: "getMe", status: 200 },
  {
    method: "POST",
    path: "/v1/suppressions",
    operation: "addSuppression",
    status: 201,
    body: '{\n  "recipient": "noreply@example.net",\n  "topic": "*"\n}',
  },
  {
    method: "GET",
    path: "/v1/messages/0193f2c4-7d1e-7a40-8000-00000000dead",
    operation: "getMessage",
    status: 404,
    answer:
      '{\n  "title": "Not Found",\n  "status": 404,\n  "code": "not_found",\n  "detail": "no message 0193f2c4-7d1e-7a40-8000-00000000dead"\n}',
  },
];

const MCP_TOOLS = [
  "list_domains",
  "get_delivery_stats",
  "list_messages",
  "get_queue",
  "list_findings",
  "list_reply_stats",
];

const UNAUTHORIZED =
  '{\n  "title": "Unauthorized",\n  "status": 401,\n  "code": "unauthenticated",\n  "detail": "send an active API key as a bearer token"\n}';

function synthetic(
  at: number,
  id: string,
  source: RequestLog["source"],
  call: Call,
  extra: Partial<RequestLog>,
): Synthetic {
  const json = call.method !== "SMTP";
  const r = noise(at * 13 + id.length);
  return {
    id,
    received_at: iso(at),
    source,
    method: call.method,
    path: call.path,
    operation: call.operation,
    status: call.status,
    duration_ms: Math.round((json ? 18 : 140) + r * (json ? 160 : 260)),
    ...extra,
    ...(call.query ? { query: call.query } : {}),
    request: {
      headers: json
        ? {
            ...(call.body ? JSON_TYPE : {}),
            ...(source === "console" ? { Cookie: REDACTED } : { Authorization: REDACTED }),
            ...(extra.user_agent ? { "User-Agent": extra.user_agent } : {}),
          }
        : {},
      ...(call.body ? { body: call.body } : {}),
      body_truncated: false,
    },
    response: {
      headers: json ? JSON_TYPE : {},
      ...(call.answer ? { body: call.answer } : {}),
      body_truncated: false,
    },
  };
}

/** The requests of each hour that queued no message: the console, MCP and the failures. */
function synthetics(now: number, first: number): Synthetic[] {
  const out: Synthetic[] = [];
  for (let h = Math.floor(first / HOUR) * HOUR; h < now; h += HOUR) {
    const date = new Date(h * 1000);
    const hour = date.getUTCHours();
    const weekday = date.getUTCDay() % 6 !== 0;
    const at = (k: number, salt: number) => h + Math.floor(noise(h * 31 + k * 7 + salt) * HOUR);
    const add = (row: Synthetic) => {
      const t = Date.parse(row.received_at) / 1000;
      if (t >= first && t < now) out.push(row);
    };
    if (weekday && hour >= 8 && hour < 20) {
      const n = Math.floor(noise(h + 1) * 6);
      for (let k = 0; k < n; k += 1) {
        const t = at(k, 1);
        const call = CONSOLE_CALLS[Math.floor(noise(t + 3) * CONSOLE_CALLS.length)] as Call;
        const actor = noise(t + 5) < 0.65 ? ANA : TIAGO;
        add(
          synthetic(t, uuidOf(t, 100 + k, "b"), "console", call, {
            actor,
            ip: actor === ANA ? "203.0.113.41" : "203.0.113.77",
            user_agent: BROWSER,
          }),
        );
      }
    }
    const mcp = (client: typeof CLAUDE_CODE, from: number, to: number, salt: number) => {
      if (h < from || h >= to) return;
      const n = Math.floor(noise(h + salt) * 4);
      for (let k = 0; k < n; k += 1) {
        const t = at(k, salt);
        const tool = MCP_TOOLS[Math.floor(noise(t + salt) * MCP_TOOLS.length)] as string;
        add(
          synthetic(
            t,
            uuidOf(t, 200 + k, "b"),
            "mcp",
            {
              method: "POST",
              path: "/mcp",
              operation: tool,
              status: 200,
              body: `{\n  "jsonrpc": "2.0",\n  "id": ${k + 1},\n  "method": "tools/call",\n  "params": { "name": "${tool}", "arguments": {} }\n}`,
              answer: `{\n  "jsonrpc": "2.0",\n  "id": ${k + 1},\n  "result": {\n    "content": [{ "type": "text", "text": "..." }],\n    "isError": false\n  }\n}`,
            },
            { actor: client, ip: "203.0.113.41", user_agent: `${client.name}/mcp` },
          ),
        );
      }
    };
    mcp(CLAUDE_CODE, now - 26 * HOUR, now, 11);
    mcp(CURSOR, now - 72 * HOUR, now - 20 * HOUR, 13);
    if (noise(h * 7 + 3) < 0.15) {
      const t = at(0, 3);
      add(
        synthetic(
          t,
          uuidOf(t, 300, "b"),
          "api_key",
          {
            method: "POST",
            path: "/v1/emails",
            operation: "sendEmail",
            status: 401,
            body: '{\n  "from": "billing@example.com",\n  "to": ["ana@example.org"],\n  "subject": "Test"\n}',
            answer: UNAUTHORIZED,
          },
          { ip: "198.51.100.77", user_agent: "python-requests/2.32.3" },
        ),
      );
    }
    if (noise(h * 7 + 5) < 0.08) {
      const t = at(0, 5);
      add(
        synthetic(
          t,
          uuidOf(t, 400, "b"),
          "api_key",
          {
            method: "POST",
            path: "/v1/emails",
            operation: "sendEmail",
            status: 422,
            body: '{\n  "from": "login@unknown.example",\n  "to": ["ana@example.org"],\n  "subject": "Your sign-in code"\n}',
            answer:
              '{\n  "title": "Unprocessable Entity",\n  "status": 422,\n  "code": "unprocessable",\n  "detail": "unknown.example is not a sending domain of this instance"\n}',
          },
          {
            actor: keyActor("00000002-0000-7000-8000-0000000000a1"),
            ip: "198.51.100.12",
            user_agent: "Go-http-client/1.1",
          },
        ),
      );
    }
    if (hour >= 9 && hour < 12 && noise(h * 7 + 7) < 0.3) {
      const t = at(0, 7);
      add(
        synthetic(
          t,
          uuidOf(t, 500, "b"),
          "api_key",
          {
            method: "POST",
            path: "/v1/emails",
            operation: "sendEmail",
            status: 429,
            body: '{\n  "from": "hello@example.com",\n  "to": ["bruna@example.net"],\n  "subject": "Your plan renews soon"\n}',
            answer:
              '{\n  "title": "Too Many Requests",\n  "status": 429,\n  "code": "rate_limited",\n  "detail": "prod-renewals sent 20,000 messages in the last hour"\n}',
          },
          {
            actor: keyActor("00000005-0000-7000-8000-0000000000a1"),
            ip: "198.51.100.15",
            user_agent: "Go-http-client/1.1",
          },
        ),
      );
    }
    if (noise(h * 7 + 9) < 0.1) {
      const t = at(0, 9);
      add(
        synthetic(
          t,
          uuidOf(t, 600, "b"),
          "smtp",
          {
            method: "SMTP",
            path: "submission",
            operation: "AUTH",
            status: 535,
            body: "EHLO scanner.example.net\nSTARTTLS\nAUTH PLAIN [redacted]",
            answer: "535 5.7.8 authentication failed",
          },
          { ip: "192.0.2.50" },
        ),
      );
    }
  }
  return out;
}

const SMTP_RELAY = "00000006-0000-7000-8000-0000000000a1";

/** The request that queued a message: its id carries the message's numbers. */
function requestIdOf(messageId: string) {
  const [a = 0, b = 0] = numbersOf(messageId) ?? [];
  return uuidOf(a, b, "9");
}

function messageRow(log: Log, i: number): RequestLog {
  const source = SOURCES[log.source[i] ?? 0];
  const smtp = source?.id === SMTP_RELAY;
  const { id } = words(log, i);
  const at = log.created[i] ?? 0;
  const r = noise(at * 7 + (log.cellIndex[i] ?? 0));
  return {
    id: requestIdOf(id),
    received_at: iso(at),
    source: smtp ? "smtp" : "api_key",
    method: smtp ? "SMTP" : "POST",
    path: smtp ? "submission" : "/v1/emails",
    operation: smtp ? "DATA" : "sendEmail",
    status: smtp ? 250 : 202,
    duration_ms: Math.round(smtp ? 120 + r * 280 : 30 + r * 150),
    actor: keyActor(source?.id ?? ""),
    ip: `198.51.100.${10 + (log.source[i] ?? 0)}`,
    ...(smtp ? {} : { user_agent: "Go-http-client/1.1" }),
    message_ids: [id],
  };
}

function messageDetail(log: Log, i: number): RequestLogDetail {
  const row = messageRow(log, i);
  const source = SOURCES[log.source[i] ?? 0];
  const { to, subject, id } = words(log, i);
  if (row.source === "smtp") {
    return {
      ...row,
      request: {
        headers: {},
        body: `EHLO relay-01.example.org\nSTARTTLS\nAUTH PLAIN [redacted]\nMAIL FROM:<${source?.from}>\nRCPT TO:<${to}>\nDATA\nSubject: ${subject}`,
        body_truncated: false,
      },
      response: { headers: {}, body: `250 2.0.0 queued as ${id}`, body_truncated: false },
    };
  }
  return {
    ...row,
    request: {
      headers: { ...JSON_TYPE, Authorization: REDACTED, "User-Agent": "Go-http-client/1.1" },
      body: JSON.stringify(
        { from: source?.from, to: [to], subject, html: `<p>${subject}</p>` },
        null,
        2,
      ),
      body_truncated: false,
    },
    response: {
      headers: JSON_TYPE,
      body: JSON.stringify({ data: [{ id, to }], suppressed: [] }, null, 2),
      body_truncated: false,
    },
  };
}

let cache: { log: Log; entries: Entry[]; byId: Map<string, Synthetic> } | undefined;

/** Every request the log holds, newest first; rebuilt with the message log, once a minute. */
function entriesOf(log: Log) {
  if (cache?.log === log) return cache;
  const first = log.now - 14 * 24 * HOUR;
  const extra = log.size === 0 ? [] : synthetics(log.now, first);
  const entries: Entry[] = extra.map((s) => ({
    at: Date.parse(s.received_at) / 1000,
    synthetic: s,
  }));
  for (let i = 0; i < log.size; i += 1) entries.push({ at: log.created[i] ?? 0, message: i });
  entries.sort((a, b) => b.at - a.at);
  cache = { log, entries, byId: new Map(extra.map((s) => [s.id, s])) };
  return cache;
}

const rowOf = (log: Log, e: Entry): RequestLog => {
  if (e.synthetic) {
    const { request: _request, response: _response, query: _query, ...row } = e.synthetic;
    return row;
  }
  return messageRow(log, e.message ?? 0);
};

const classOf = (status: number) => `${String(status).charAt(0)}xx` as RequestLogStatusClass;

export function listRequestLogs(log: Log, query: ListRequestLogsQuery): RequestLogList {
  checkLimit(query.limit);
  if ((query.start === undefined) !== (query.end === undefined))
    throw new ApiError(400, "start and end go together");
  if (query.start && query.end && Date.parse(query.start) >= Date.parse(query.end))
    throw new ApiError(400, "start must be before end");
  const bucket = query.start
    ? 60
    : query.window === "7d"
      ? 6 * 3600
      : query.window === "1h"
        ? 300
        : 3600;
  const { from: start, to: end } = resolveRange(log, query, bucket);
  const sources = query.source?.length ? new Set(query.source) : null;
  const statuses = query.status?.length ? new Set(query.status) : null;
  const words = (query.q ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  const rows: RequestLog[] = [];
  for (const e of entriesOf(log).entries) {
    if (e.at < start || e.at >= end) continue;
    const row = rowOf(log, e);
    if (sources && !sources.has(row.source)) continue;
    if (statuses && !statuses.has(classOf(row.status))) continue;
    if (query.actor && row.actor?.id !== query.actor) continue;
    if (words.length) {
      const text = [row.id, row.path, row.operation, row.actor?.name, row.actor?.on_behalf_of]
        .join(" ")
        .toLowerCase();
      if (!words.every((w) => text.includes(w))) continue;
    }
    rows.push(row);
  }
  return messagePage(rows, query, (r) => r);
}

export function getRequestLog(log: Log, id: string): RequestLogDetail {
  const found = entriesOf(log).byId.get(id);
  if (found) return found;
  const numbers = numbersOf(id, "9");
  const i = numbers ? findMessage(log, uuidOf(numbers[0], numbers[1])) : -1;
  if (i < 0) throw new ApiError(404, `no request ${id}`);
  return messageDetail(log, i);
}
