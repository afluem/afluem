import { expect, test } from "vitest";
import {
  actorText,
  changeRequestLogsSearch,
  cutText,
  durationText,
  parseRequestLogsSearch,
  requestLine,
  requestLogHref,
  requestLogsCount,
  requestText,
  responseText,
  statusKind,
} from "./developers-model.ts";

test("the URL keeps known sources and status classes and drops the rest", () => {
  expect(
    parseRequestLogsSearch({
      window: "7d",
      q: " emails ",
      source: ["mcp", "cron", "mcp"],
      status: "4xx",
      actor: "00000001-0000-7000-8000-0000000000e1",
      start: "2026-11-30T10:00Z",
      page: "1",
    }),
  ).toEqual({
    window: "7d",
    q: "emails",
    source: ["mcp"],
    status: ["4xx"],
    actor: "00000001-0000-7000-8000-0000000000e1",
  });
});

test("a change starts from the first page, and a window drops the fixed range", () => {
  const search = {
    window: "24h" as const,
    start: "2026-11-30T10:00Z",
    end: "2026-11-30T11:00Z",
    page: 3,
  };
  expect(changeRequestLogsSearch(search, { status: ["5xx"] })).toEqual({
    window: "24h",
    start: "2026-11-30T10:00Z",
    end: "2026-11-30T11:00Z",
    status: ["5xx"],
  });
  expect(changeRequestLogsSearch(search, { window: "1h" })).toEqual({ window: "1h" });
  expect(requestLogHref("req_1", { window: "24h", source: ["smtp"], page: 2 })).toBe(
    "/infrastructure/developers/logs/req_1?window=24h&source=smtp",
  );
});

test("a row reads as its request, its actor and its status", () => {
  const base = { id: "req_1", received_at: "2026-11-30T10:00:00Z", duration_ms: 84 };
  const api = {
    ...base,
    source: "api_key" as const,
    method: "POST",
    path: "/v1/emails",
    status: 202,
    actor: {
      type: "api_key" as const,
      id: "00000001-0000-7000-8000-0000000000a1",
      name: "prod-billing",
    },
  };
  expect(requestLine(api)).toBe("POST /v1/emails");
  expect(actorText(api)).toBe("prod-billing");
  const smtp = {
    ...base,
    source: "smtp" as const,
    method: "SMTP",
    path: "submission",
    operation: "AUTH",
    status: 535,
  };
  expect(requestLine(smtp)).toBe("SMTP AUTH");
  expect(actorText(smtp)).toBe("Not signed in");
  const mcp = {
    ...api,
    actor: {
      type: "mcp_client" as const,
      id: "00000003-0000-7000-8000-0000000000c1",
      name: "Claude Code",
      on_behalf_of: "ana@example.com",
    },
  };
  expect(actorText(mcp)).toBe("Claude Code for ana@example.com");
  expect(requestLine({ ...mcp, source: "mcp", path: "/mcp", operation: "list_domains" })).toBe(
    "MCP list_domains",
  );
  expect([202, 250, 401, 429, 500, 535].map(statusKind)).toEqual([
    "ok",
    "ok",
    "warn",
    "warn",
    "fail",
    "fail",
  ]);
  expect([84, 1234, 12_345].map(durationText)).toEqual(["84 ms", "1.2 s", "12 s"]);
  expect(requestLogsCount(10_000, true, { filtered: true, window: "24h", range: false })).toBe(
    "10,000+ requests match in the last 24h",
  );
  expect(requestLogsCount(1, false, { filtered: false, window: "1h", range: true })).toBe(
    "1 request in this range",
  );
});

test("the exchange prints as HTTP, or as the SMTP session", () => {
  const http = {
    id: "req_1",
    received_at: "2026-11-30T10:00:00Z",
    duration_ms: 84,
    source: "console" as const,
    method: "GET",
    path: "/v1/messages",
    query: "window=24h",
    status: 200,
    request: { headers: { Cookie: "[redacted]" }, body_truncated: false },
    response: {
      headers: { "Content-Type": "application/json" },
      body: "{}",
      body_truncated: false,
    },
  };
  expect(requestText(http)).toBe("GET /v1/messages?window=24h\nCookie: [redacted]");
  expect(responseText(http)).toBe("HTTP/1.1 200\nContent-Type: application/json\n\n{}");
  const smtp = {
    ...http,
    source: "smtp" as const,
    request: { headers: {}, body: "EHLO a.example", body_truncated: false },
    response: { headers: {}, body: "250 2.0.0 queued", body_truncated: false },
  };
  expect(requestText(smtp)).toBe("EHLO a.example");
  expect(responseText(smtp)).toBe("250 2.0.0 queued");
});

test("a cut body says so, and a body the instance does not keep says that", () => {
  expect(cutText({ body: "{}", body_truncated: false })).toBe("");
  expect(cutText({ body: '{"to":', body_truncated: true })).toBe(", body cut");
  expect(cutText({ body_truncated: true })).toBe(", body not kept");
});
