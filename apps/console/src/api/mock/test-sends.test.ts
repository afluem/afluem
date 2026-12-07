import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { sendTest, testMessage } from "./test-sends.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const request = { from: "postmaster@mail.example.com", ip_pool: "transactional" };

test("a test to a mailbox that exists is delivered and its message can be opened", () => {
  const sent = sendTest({ ...request, to: "ops@example.org" }, NOW);
  expect(sent.message_id).toMatch(
    /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-a[0-9a-f]{3}-[0-9a-f]{12}$/,
  );
  const message = testMessage(sent.message_id);
  expect(message).toMatchObject({
    to: "ops@example.org",
    source: { type: "test" },
    status: "delivered",
  });
  expect(message?.sessions[0]).toMatchObject({
    mx: "mx.example.org:25",
    ip: "203.0.113.24",
    reply: { code: 250 },
  });
  expect(message?.sessions[0]?.transcript.at(-1)?.text).toBe("QUIT");
});

test("an unknown mailbox returns and a throttled provider defers", () => {
  const returned = testMessage(sendTest({ ...request, to: "nobody@example.net" }, NOW).message_id);
  expect(returned).toMatchObject({
    status: "returned",
    sessions: [{ reply: { code: 550, enhanced_code: "5.1.1" } }],
  });
  const deferred = testMessage(sendTest({ ...request, to: "ops@hotmail.com" }, NOW).message_id);
  expect(deferred?.status).toBe("deferred");
  expect(deferred?.sessions[0]?.next_attempt_at).toBeDefined();
});

test("a pool that does not exist or an address that is not one answers 400", () => {
  expect(() => sendTest({ ...request, ip_pool: "nowhere", to: "ops@example.org" }, NOW)).toThrow(
    ApiError,
  );
  expect(() => sendTest({ ...request, to: "ops" }, NOW)).toThrow(ApiError);
});
