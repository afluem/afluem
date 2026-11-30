import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { sendTest, testMessage } from "./test-sends.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const request = { from: "postmaster@mail.example.com", ip_pool: "transactional" };

test("a test to a mailbox that exists is delivered and its message can be opened", () => {
  const sent = sendTest({ ...request, to: "ops@example.org" }, NOW);
  expect(sent.status).toBe("delivered");
  expect(sent.session).toMatchObject({
    mx: "mx.example.org:25",
    ip: "203.0.113.24",
    reply: { code: 250 },
  });
  expect(sent.session.transcript.at(-1)?.text).toBe("QUIT");
  expect(testMessage(sent.message_id)).toMatchObject({
    to: "ops@example.org",
    source: { type: "test" },
  });
});

test("an unknown mailbox returns and a throttled provider defers", () => {
  expect(sendTest({ ...request, to: "nobody@example.net" }, NOW)).toMatchObject({
    status: "returned",
    session: { reply: { code: 550, enhanced_code: "5.1.1" } },
  });
  const deferred = sendTest({ ...request, to: "ops@acme.onmicrosoft.com" }, NOW);
  expect(deferred.status).toBe("deferred");
  expect(deferred.session.next_attempt_at).toBeDefined();
});

test("a pool that does not exist or an address that is not one answers 400", () => {
  expect(() => sendTest({ ...request, ip_pool: "nowhere", to: "ops@example.org" }, NOW)).toThrow(
    ApiError,
  );
  expect(() => sendTest({ ...request, to: "ops" }, NOW)).toThrow(ApiError);
});
