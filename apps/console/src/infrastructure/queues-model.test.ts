import { expect, test } from "vitest";
import type { Message, QueueProviderRow } from "../api/index.ts";
import {
  nextTry,
  oldestFloor,
  providerLine,
  queueState,
  queueSummary,
  rateLine,
  waitingLine,
} from "./queues-model.ts";

const BUCKETS = [
  { label: "5m", min_seconds: 0, max_seconds: 300 },
  { label: "20m", min_seconds: 300, max_seconds: 1200 },
  { label: "640m+", min_seconds: 38_400 },
];

const row = (over: Partial<QueueProviderRow>): QueueProviderRow => ({
  provider: { id: "microsoft_365", label: "Microsoft 365" },
  total: 45,
  counts: [3, 40, 2],
  rate_per_minute: 2.1,
  limit_per_minute: 4,
  ...over,
});

test("a provider is paused, waiting or clear", () => {
  expect(queueState(row({ paused_at: "2026-12-04T16:40:00Z" })).word).toBe("Paused");
  expect(queueState(row({})).word).toBe("Waiting");
  expect(queueState(row({ total: 0, counts: [0, 0, 0] })).word).toBe("Clear");
});

test("the oldest message is at least the floor of the oldest bucket that holds one", () => {
  expect(oldestFloor(row({}), BUCKETS)).toBe(38_400);
  expect(oldestFloor(row({ counts: [3, 0, 0] }), BUCKETS)).toBe(0);
  expect(providerLine(row({}), BUCKETS)).toBe("45 waiting, oldest over 10h 40m");
  expect(providerLine(row({ counts: [45, 0, 0] }), BUCKETS)).toBe("45 waiting, oldest under 5m");
  expect(providerLine(row({ total: 0, counts: [0, 0, 0] }), BUCKETS)).toBe("Nothing waiting");
});

test("the rate reads against the limit, or says there is none", () => {
  expect(rateLine(row({}))).toBe("2.1 of 4/min");
  expect(rateLine(row({ limit_per_minute: undefined }))).toBe("2.1/min, no limit");
});

const message = (over: Partial<Message>): Message => ({
  id: "msg_01",
  created_at: "2026-12-04T17:16:47Z",
  from: "billing@example.org",
  to: "marta@example.org",
  subject: "Receipt",
  provider: { id: "microsoft_365", label: "Microsoft 365" },
  status: "deferred",
  ...over,
});

test("a waiting message says its tries and last reply, and when it goes next", () => {
  expect(
    waitingLine(message({ attempts: 3, last_reply: { code: 421, enhanced_code: "4.7.28" } })),
  ).toBe("3 attempts, last 421 4.7.28");
  expect(waitingLine(message({ attempts: 0 }))).toBe("Not attempted yet");
  expect(nextTry(message({ next_attempt_at: "2026-12-04T18:01:48Z" }))).toBe("Next 18:01");
  expect(nextTry(message({}))).toBe("Paused");
});

test("the summary counts messages and providers", () => {
  expect(queueSummary(53, 3)).toBe("53 messages wait for 3 providers");
  expect(queueSummary(1, 1)).toBe("1 message waits for 1 provider");
  expect(queueSummary(0, 0)).toBe("Nothing is waiting");
});
