import { expect, test } from "vitest";
import type { MessageDetail, Session } from "../api/index.ts";
import {
  changeMessagesSearch,
  engagementLine,
  messageIssue,
  messagesCount,
  messageTime,
  parseMessagesSearch,
} from "./messages-model.ts";

test("reads the Messages URL and drops what the contract does not accept", () => {
  expect(parseMessagesSearch({})).toEqual({ window: "24h" });
  expect(
    parseMessagesSearch({
      window: "7d",
      q: "  invoice ",
      status: ["returned", "bogus", "returned"],
      source: "00000001-0000-7000-8000-0000000000a1",
      sort: "created_at",
      page: "3",
    }),
  ).toEqual({
    window: "7d",
    q: "invoice",
    status: ["returned"],
    source: ["00000001-0000-7000-8000-0000000000a1"],
    sort: "created_at",
    page: 3,
  });
  expect(parseMessagesSearch({ status: "bogus", page: "1", sort: "subject" })).toEqual({
    window: "24h",
  });
  expect(parseMessagesSearch({ page: "abc" })).toEqual({ window: "24h" });
});

test("a new search, filter, sort or range goes back to the first page", () => {
  const current = { window: "24h" as const, status: ["returned" as const], page: 3 };
  expect(changeMessagesSearch(current, { q: "lena" })).toEqual({
    window: "24h",
    status: ["returned"],
    q: "lena",
  });
  expect(changeMessagesSearch(current, { page: 4 })).toEqual({ ...current, page: 4 });
  expect(changeMessagesSearch(current, { status: undefined, q: "" })).toEqual({ window: "24h" });
});

test("times read in UTC, with the day for 7d", () => {
  expect(messageTime("2026-11-30T14:31:07Z", "24h")).toBe("14:31:07");
  expect(messageTime("2026-11-28T06:05:00Z", "7d")).toBe("11-28 06:05");
});

test("the count says how many messages and over what", () => {
  const over = { filtered: false, window: "24h" as const, range: false };
  expect(messagesCount(10_000, true, over)).toBe("10,000+ messages in the last 24h");
  expect(messagesCount(1, false, { ...over, filtered: true })).toBe(
    "1 message match in the last 24h",
  );
  expect(messagesCount(312, false, { ...over, range: true })).toBe("312 messages in this range");
});

const session = (n: number, code: number, text: string): Session => ({
  number: n,
  started_at: "2026-12-04T17:16:48Z",
  mx: "mx1.example.org:25",
  ip: "203.0.113.26",
  reply: { code, enhanced_code: "4.7.28" },
  reply_text: text,
  duration_ms: 200,
  transcript: [],
});

const detail = (over: Partial<MessageDetail>): MessageDetail => ({
  id: "msg_01",
  created_at: "2026-12-04T17:16:47Z",
  from: "billing@example.org",
  to: "marta@example.org",
  subject: "Your receipt",
  mailbox: { id: "outlook", label: "Outlook.com" },
  status: "delivered",
  header_message_id: "<msg_01@example.org>",
  headers: [],
  sessions: [],
  ...over,
});

test("a delivered message has no issue", () => {
  expect(messageIssue(detail({}))).toBeUndefined();
});

test("a deferred message names the mailbox, the reply and when it tries next and gives up", () => {
  const issue = messageIssue(
    detail({
      status: "deferred",
      next_attempt_at: "2026-12-04T18:01:48Z",
      expires_at: "2026-12-09T17:16:47Z",
      sessions: [1, 2, 3].map((n) => session(n, 421, "421 4.7.28 Rate limited")),
    }),
  );
  expect(issue).toEqual({
    tone: "warn",
    title: "Outlook.com has deferred this message 3 times.",
    text: "The last attempt got: 421 4.7.28 Rate limited. The next try is at 12-04 18:01:48 UTC; if it is not delivered by 12-09 17:16:47 UTC, it is returned to the sender.",
  });
});

test("a message not tried yet says when its first try is", () => {
  expect(
    messageIssue(detail({ status: "deferred", next_attempt_at: "2026-12-04T17:17:00Z" }))?.title,
  ).toBe("This message waits for its first attempt.");
});

test("a returned message names the domain and the cause, or the queue lifetime", () => {
  const refused = detail({
    status: "returned",
    last_reply: { code: 550, enhanced_code: "5.1.1", category: "recipient_unknown" },
    sessions: [session(1, 550, "550 5.1.1 User unknown")],
  });
  expect(messageIssue(refused)).toMatchObject({
    tone: "fail",
    title: "example.org refused this message: mailbox does not exist.",
  });
  expect(messageIssue({ ...refused, last_reply: { code: 421, category: "expired" } })?.title).toBe(
    "Outlook.com did not take this message before its queue lifetime ran out.",
  );
});

test("reads the engagement filter and counts opens and clicks in words", () => {
  expect(parseMessagesSearch({ engagement: ["clicked", "seen", "clicked"] })).toEqual({
    window: "24h",
    engagement: ["clicked"],
  });
  expect(engagementLine(undefined)).toBeUndefined();
  expect(engagementLine({ opens: 1, clicks: 0 })).toBe("1 open");
  expect(engagementLine({ opens: 3, clicks: 2 })).toBe("3 opens, 2 clicks");
});
