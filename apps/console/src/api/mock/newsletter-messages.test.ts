import { beforeEach, expect, test } from "vitest";
import { resetContacts } from "./contacts.ts";
import { logAt } from "./engine.ts";
import {
  isNewsletterMessage,
  listNewsletterMessages,
  newsletterMessageDetail,
  newsletterSourceStats,
} from "./newsletter-messages.ts";
import { getNewsletterReport, listNewsletterRecipients, resetNewsletters } from "./newsletters.ts";

const log = logAt(new Date("2026-11-30T14:37:12Z"));

beforeEach(() => {
  resetNewsletters();
  resetContacts();
});

test("a newsletter's messages are its whole send, whatever the window", () => {
  const report = getNewsletterReport(log, "nl_04");
  const list = listNewsletterMessages(log, { newsletter: "nl_04", window: "1h" });
  expect(report.sent).toBeGreaterThan(10_000);
  expect(list.total).toBe(10_000);
  expect(list.total_capped).toBe(true);
  expect(list.from).toBe("2026-11-03T09:00:00Z");
  expect(list.data[0]).toMatchObject({
    source: { type: "newsletter", id: "nl_04", name: "October product update" },
    ip_pool: "bulk",
    attempts: 1,
  });
  expect(list.data[0]?.subject).toMatch(/^What changed in October, /);
  const returned = listNewsletterMessages(log, { newsletter: "nl_04", status: ["returned"] });
  expect(returned.total).toBe(report.bounced);
  expect(returned.data.every((m) => m.last_reply?.code === 550)).toBe(true);
  expect(() => listNewsletterMessages(log, { newsletter: "nl_01" })).toThrow(/No sent newsletter/);
});

test("a recipient's message opens with its session and its place in the send", () => {
  const recipient = listNewsletterRecipients(log, "nl_04", {}).data[0];
  const id = recipient?.message_id ?? "";
  expect(isNewsletterMessage(id)).toBe(true);
  const message = newsletterMessageDetail(log, id, { newsletter: "nl_04" });
  expect(message).toMatchObject({ id, to: recipient?.email, dkim_domain: "example.net" });
  expect(message.sessions).toHaveLength(1);
  expect(message.neighbors).toMatchObject({ total: 10_000, capped: true });
  expect(() => newsletterMessageDetail(log, "msg_NL04XZZZZZ", {})).toThrow(/No message/);
});

test("a newsletter that sent in a range is a source of its messages there", () => {
  const now = log.now;
  const week = newsletterSourceStats(log, now - 7 * 86_400, now);
  expect(week.map((s) => s.source)).toEqual([
    { type: "newsletter", id: "nl_09", name: "Black Friday: 30% off monthly plans" },
  ]);
  const report = getNewsletterReport(log, "nl_09");
  expect(week[0]).toMatchObject({ sent: report.sent, returned: report.bounced, deferred: 0 });
  expect(newsletterSourceStats(log, now - 86_400, now)).toEqual([]);
});
