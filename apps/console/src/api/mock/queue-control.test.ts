import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { logAt } from "./engine.ts";
import { listMessages } from "./messages.ts";
import { pauseQueue, resumeQueue, retryQueue } from "./queue-control.ts";
import { queueSnapshot } from "./stats.ts";

const log = logAt(new Date("2026-11-30T14:37:12Z"));
const waiting = () =>
  listMessages(log, { window: "7d", status: ["deferred"], provider: ["microsoft_365"], limit: 25 })
    .data;

test("a paused provider has no next try, refuses Retry now, and sends again once resumed", () => {
  pauseQueue("microsoft_365", log.now);
  expect(waiting().every((m) => m.next_attempt_at === undefined)).toBe(true);
  expect(queueSnapshot(log, { provider: ["microsoft_365"] }).providers[0]?.paused_at).toBeDefined();
  expect(() => retryQueue("microsoft_365", log.now, 1)).toThrow(ApiError);
  resumeQueue("microsoft_365");
  expect(waiting().every((m) => m.next_attempt_at !== undefined)).toBe(true);
});

test("Retry now moves every next try of the provider to now", () => {
  const r = retryQueue("microsoft_365", log.now, waiting().length);
  expect(r.retried).toBeGreaterThan(0);
  const soon = new Date((log.now + 2) * 1000).toISOString().replace(".000Z", "Z");
  expect(waiting().every((m) => m.next_attempt_at === soon)).toBe(true);
});

test("a provider with nothing waiting still has a queue", () => {
  expect(
    queueSnapshot(log, { provider: ["proton"] }).providers.map((p) => p.provider.id),
  ).toContain("proton");
});
