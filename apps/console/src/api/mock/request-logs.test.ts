import { expect, test } from "vitest";
import { logAt } from "./engine.ts";
import { listMessages } from "./messages.ts";
import { getRequestLog, listRequestLogs } from "./request-logs.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const log = logAt(NOW);
const DAY = 24 * 3600 * 1000;
const END = new Date("2026-11-30T14:37:00Z");
const range = (ms: number) => ({
  start: new Date(END.getTime() - ms).toISOString(),
  end: END.toISOString(),
});

test("lists every source newest first, with the total capped as the server counts it", () => {
  const page = listRequestLogs(log, { window: "7d", limit: 100 });
  const times = page.data.map((r) => Date.parse(r.received_at));
  expect(times).toEqual([...times].sort((a, b) => b - a));
  expect(page).toMatchObject({ total: 10_000, total_capped: true, has_more: true });
  const day = listRequestLogs(log, { ...range(DAY), limit: 100 });
  for (const source of ["api_key", "smtp", "console", "mcp"] as const) {
    expect(listRequestLogs(log, { ...range(DAY), source: [source] }).total).toBeGreaterThan(0);
  }
  expect(day.total).toBeGreaterThan(0);
});

test("each message a key queued is one request that names it, so the counts match Messages", () => {
  const hour = range(3600 * 1000);
  const sent = listMessages(log, { ...hour, limit: 100 });
  const queued = listRequestLogs(log, { ...hour, status: ["2xx"], source: ["api_key", "smtp"] });
  expect(queued.total).toBe(sent.total);
  const first = sent.data[0];
  const request = listRequestLogs(log, {
    ...hour,
    q: first?.id.replace("-8000-", "-9000-"),
    limit: 1,
  }).data[0];
  expect(request?.message_ids).toEqual([first?.id]);
  const detail = getRequestLog(log, request?.id ?? "");
  expect(detail.request.headers).toHaveProperty("Authorization", "[redacted]");
  expect(detail.response.body).toContain(first?.id);
});

test("filters by status class, actor and words, and a request that did not authenticate has no actor", () => {
  const week = range(7 * DAY);
  const failed = listRequestLogs(log, { ...week, status: ["4xx", "5xx"], limit: 100 });
  expect(failed.total).toBeGreaterThan(0);
  expect(failed.data.every((r) => r.status >= 400)).toBe(true);
  const unauthorized = failed.data.find((r) => r.status === 401 || r.status === 535);
  expect(unauthorized?.actor).toBeUndefined();
  const ana = listRequestLogs(log, {
    ...week,
    actor: "00000001-0000-7000-8000-0000000000e1",
    limit: 100,
  });
  expect(
    ana.data.every(
      (r) => r.actor?.id === "00000001-0000-7000-8000-0000000000e1" && r.source === "console",
    ),
  ).toBe(true);
  const mcp = listRequestLogs(log, { ...range(DAY), q: "claude code", limit: 100 });
  expect(mcp.total).toBeGreaterThan(0);
  expect(
    mcp.data.every((r) => r.source === "mcp" && r.actor?.on_behalf_of === "ana@example.com"),
  ).toBe(true);
});

test("a request opens with its bodies, secrets redacted, and an unknown id is 404", () => {
  const console = listRequestLogs(log, { ...range(7 * DAY), source: ["console"], limit: 1 })
    .data[0];
  const detail = getRequestLog(log, console?.id ?? "");
  expect(detail.request.headers).toHaveProperty("Cookie", "[redacted]");
  expect(detail.id).toBe(console?.id);
  expect(() => getRequestLog(log, "req_nope")).toThrow("no request req_nope");
  expect(() => listRequestLogs(log, { start: NOW.toISOString() })).toThrow(
    "start and end go together",
  );
  expect(listRequestLogs(log, {}).total).toBe(listRequestLogs(log, { window: "24h" }).total);
  expect(listRequestLogs(logAt(NOW, true), {})).toMatchObject({ data: [], total: 0 });
});
