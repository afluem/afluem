import { beforeEach, expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { getBrand, putBrand, resetBrand } from "./brand.ts";
import { getContact, listContacts, resetContacts } from "./contacts.ts";
import { logAt } from "./engine.ts";
import { listNewsletterTemplates } from "./newsletter-templates.ts";
import {
  approvedContent,
  approveNewsletter,
  createNewsletter,
  getNewsletter,
  getNewsletterChecks,
  getNewsletterReport,
  listNewsletterRecipients,
  listNewsletters,
  listTopics,
  resetNewsletters,
  sendNewsletterTest,
  updateNewsletter,
} from "./newsletters.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const log = logAt(NOW);

beforeEach(() => {
  resetNewsletters();
  resetContacts();
  resetBrand();
});

test("lists 14 newsletters, the ones not sent first, with a count for each status", () => {
  const list = listNewsletters(log);
  expect(list.data).toHaveLength(14);
  expect(list.counts).toEqual({ all: 14, draft: 3, in_review: 1, scheduled: 1, sent: 9 });
  expect(list.data.slice(0, 3).map((n) => n.name)).toEqual([
    "November product update",
    "30% off annual plans until Dec 5",
    "December roadmap",
  ]);
  expect(list.data[0]).not.toHaveProperty("blocks");
  expect(listNewsletters(log, "sent").data.every((n) => n.status === "sent")).toBe(true);
  expect(listNewsletters(log, "sent").counts.all).toBe(14);
});

test("the totals count the newsletters sent in the last 30 days, as their reports do", () => {
  const { totals } = listNewsletters(log);
  expect(totals.newsletters).toBe(4);
  const sent = ["nl_09", "nl_10", "nl_11", "nl_04"].map((id) => getNewsletterReport(log, id));
  expect(totals.sent).toBe(sent.reduce((sum, r) => sum + r.sent, 0));
  expect(totals.unsubscribed).toBe(sent.reduce((sum, r) => sum + r.unsubscribed, 0));
  expect(totals.opened_rate).toBeGreaterThan(0.4);
  expect(totals.previous.opened_rate).not.toBe(totals.opened_rate);
  expect(listNewsletters(log, undefined, true).data).toEqual([]);
});

test("who gets it is the topic's contacts less the suppressed and those outside the segment", () => {
  const n = getNewsletter(log, "nl_01");
  const contacts = listContacts(log, { topic: n.topic, limit: 1 }).counts;
  expect(n.subscribers).toBe(contacts.all);
  expect(n.suppressed).toBe(contacts.suppressed);
  expect(n.outside_segment).toBeGreaterThan(0);
  expect(n.gets).toBe(n.subscribers - n.suppressed - n.outside_segment);
  expect(n.time_zones.reduce((sum, z) => sum + z.count, 0) + n.without_time_zone).toBe(n.gets);
  const row = listNewsletters(log).data.find((x) => x.id === "nl_01");
  expect(row?.recipients).toBe(n.gets);
  const sent = listNewsletters(log).data.find((x) => x.id === "nl_04");
  expect(sent?.recipients).toBe(getNewsletterReport(log, "nl_04").sent);
});

test("the scheduled offer goes out at 09:00 in each person's time zone", () => {
  const offer = getNewsletter(log, "nl_02");
  expect(offer).toMatchObject({
    status: "scheduled",
    local_time: true,
    send_at: "2026-12-02T09:00:00Z",
    first_send_at: "2026-12-01T22:00:00Z",
    last_send_at: "2026-12-02T17:00:00Z",
  });
  expect(listNewsletters(log).data.find((x) => x.id === "nl_02")).toMatchObject({
    first_send_at: "2026-12-01T22:00:00Z",
    last_send_at: "2026-12-02T17:00:00Z",
  });
});

test("the November update has 22 checks: two to improve, none failed", () => {
  const checks = getNewsletterChecks(log, "nl_01");
  const all = checks.groups.flatMap((g) => g.checks);
  expect(checks.groups.map((g) => [g.title, g.checks.length])).toEqual([
    ["Content", 6],
    ["Links and images", 7],
    ["Law", 2],
    ["Deliverability", 7],
  ]);
  const warn = all.filter((c) => c.status === "warn");
  expect(warn.map((c) => c.title)).toEqual([
    "{first_name} is empty for 947 people",
    "Send from a subdomain",
  ]);
  expect(warn[0]?.detail).toBe(
    'They would read "Hi , three things shipped". Set a fallback such as "there".',
  );
  expect(warn[1]?.action).toEqual({
    kind: "add_domain",
    label: "Add news.example.net",
    value: "news.example.net",
  });
  expect(all.filter((c) => c.status === "fail")).toEqual([]);
});

test("a fallback clears the merge warning and makes a new version", () => {
  const next = updateNewsletter(log, "nl_01", { fallbacks: { first_name: "there" } }, NOW);
  expect(next.version).toBe(3);
  const merge = getNewsletterChecks(log, "nl_01")
    .groups.flatMap((g) => g.checks)
    .find((c) => c.id === "merge");
  expect(merge).toMatchObject({ status: "ok", value: "there" });
});

const reviewed = (id: string) => ({
  version: getNewsletter(log, id).version,
  html: "<p>Hi</p>",
  text: "Hi",
});

test("approving with a time schedules it; without one sends it now", () => {
  const scheduled = approveNewsletter(
    log,
    "nl_01",
    { ...reviewed("nl_01"), send_at: "2026-12-02T09:00:00Z" },
    NOW,
  );
  expect(scheduled).toMatchObject({
    status: "scheduled",
    send_at: "2026-12-02T09:00:00Z",
    approved_by: "Tiago Ferraz",
  });
  expect(() => updateNewsletter(log, "nl_01", { subject: "x" }, NOW)).toThrow(/cannot change/);
  resetNewsletters();
  const gets = getNewsletter(log, "nl_01").gets;
  const sent = approveNewsletter(log, "nl_01", reviewed("nl_01"), NOW);
  expect(sent).toMatchObject({ status: "sent", send_at: "2026-11-30T14:37:12Z", recipients: gets });
  const report = getNewsletterReport(log, "nl_01");
  expect(report.sent).toBe(gets);
  expect(report.opened).toBeLessThan(gets * 0.01);
});

test("in each person's time zone needs a time whose first local send is still ahead", () => {
  const at = { ...reviewed("nl_01"), local_time: true };
  expect(() => approveNewsletter(log, "nl_01", at, NOW)).toThrow(/needs send_at/);
  expect(() =>
    approveNewsletter(log, "nl_01", { ...at, send_at: "2026-11-30T20:00:00Z" }, NOW),
  ).toThrow(/first local send, 2026-11-30 09:00 UTC in Australia\/Sydney, has passed/);
  const scheduled = approveNewsletter(
    log,
    "nl_01",
    { ...at, send_at: "2026-12-02T09:00:00Z" },
    NOW,
  );
  expect(scheduled).toMatchObject({
    status: "scheduled",
    local_time: true,
    first_send_at: "2026-12-01T22:00:00Z",
    last_send_at: "2026-12-02T17:00:00Z",
  });
});

test("a failed check or a newsletter not in review blocks approval", () => {
  expect(() => approveNewsletter(log, "nl_03", reviewed("nl_03"), NOW)).toThrow(/in review/);
  updateNewsletter(log, "nl_08", { status: "in_review" }, NOW);
  expect(getNewsletter(log, "nl_08").review).toMatchObject({
    reviewer: "Tiago Ferraz",
    requested_by: "Ana Souza",
    state: "waiting",
  });
  expect(() => approveNewsletter(log, "nl_08", reviewed("nl_08"), NOW)).toThrow(/Subject is empty/);
  expect(() =>
    approveNewsletter(log, "nl_01", { ...reviewed("nl_01"), send_at: "2026-11-29T09:00:00Z" }, NOW),
  ).toThrow(ApiError);
});

test("the approval keeps the reviewed HTML and text, and only for the current version", () => {
  const stale = { ...reviewed("nl_01"), version: getNewsletter(log, "nl_01").version - 1 };
  expect(() => approveNewsletter(log, "nl_01", stale, NOW)).toThrow(/changed since you reviewed/);
  expect(approvedContent("nl_01")).toBeUndefined();
  approveNewsletter(log, "nl_01", reviewed("nl_01"), NOW);
  expect(approvedContent("nl_01")).toEqual({
    version: getNewsletter(log, "nl_01").version,
    html: "<p>Hi</p>",
    text: "Hi",
  });
});

test("requesting changes sends it back to draft", () => {
  const back = updateNewsletter(log, "nl_01", { status: "draft" }, NOW);
  expect(back.status).toBe("draft");
  expect(back.review?.state).toBe("changes_requested");
});

test("a test send is kept as the last test", () => {
  const sent = sendNewsletterTest("nl_03", { to: ["tiago@example.com"] }, NOW);
  expect(sent).toEqual({ to: ["tiago@example.com"], sent_at: "2026-11-30T14:37:12Z" });
  expect(getNewsletter(log, "nl_03").last_test).toEqual(sent);
  expect(() => sendNewsletterTest("nl_03", { to: ["not an address"] }, NOW)).toThrow(ApiError);
});

test("the October report counts what its recipients did, by hour, link and provider", () => {
  const r = getNewsletterReport(log, "nl_04");
  const { counts } = listNewsletterRecipients(log, "nl_04", {});
  expect(r).toMatchObject({
    sent: counts.all,
    delivered: counts.delivered,
    bounced: counts.returned,
    opened: counts.opened,
    clicked: counts.clicked,
    complained: counts.complained,
    unsubscribed: counts.unsubscribed,
  });
  expect(r.opened_rate).toBeCloseTo(counts.opened / counts.delivered, 10);
  expect(r.opens_by_hour).toHaveLength(24);
  expect(r.opens_by_hour[0]?.start).toBe("2026-11-03T09:00:00Z");
  const first24 = r.opens_by_hour.reduce((s, h) => s + h.opened, 0);
  expect(first24).toBeGreaterThan(r.opened * 0.7);
  expect(first24).toBeLessThan(r.opened);
  expect(r.opens_by_hour.every((h) => h.clicked <= h.opened)).toBe(true);
  expect(r.links[0]?.url).toBe("example.net/changelog");
  expect(r.providers[0]?.provider.label).toBe("Gmail");
  expect(r.providers.reduce((s, p) => s + p.sent, 0)).toBe(r.sent);
  expect(() => getNewsletterReport(log, "nl_01")).toThrow(/not been sent/);
});

test("recipients filter by the outcome reached and search, and agree with each contact", () => {
  const all = listNewsletterRecipients(log, "nl_04", {});
  expect(all.total).toBe(all.counts.all);
  const opened = listNewsletterRecipients(log, "nl_04", { outcome: "opened", limit: 100 });
  expect(opened.total).toBe(all.counts.opened);
  expect(opened.data.every((r) => r.outcome === "opened" || r.outcome === "clicked")).toBe(true);
  const delivered = listNewsletterRecipients(log, "nl_04", { outcome: "delivered" });
  expect(delivered.total).toBe(all.counts.all - all.counts.returned);
  const marta = listNewsletterRecipients(log, "nl_04", { q: "marta@" });
  expect(marta.data).toEqual([
    expect.objectContaining({ contact_id: "con_000005", outcome: "unsubscribed" }),
  ]);
  for (const r of all.data) {
    const mine = getContact(log, r.contact_id).received.find((x) => x.id === "nl_04");
    expect(mine?.outcome).toBe(r.outcome);
  }
  const next = listNewsletterRecipients(log, "nl_04", { cursor: all.next_cursor });
  expect(next.data[0]?.contact_id).not.toBe(all.data[0]?.contact_id);
  expect(() => listNewsletterRecipients(log, "nl_01", {})).toThrow(/not been sent/);
});

test("a draft from a template is the person's; with a prompt the agent writes it", () => {
  const plain = createNewsletter(log, { template: "offer", topic: "Offers" }, NOW);
  expect(plain).toMatchObject({ status: "draft", drafted_by: "Ana Souza", subject: "" });
  expect(plain.blocks.map((b) => b.kind)).toEqual(["logo", "heading", "text", "image", "button"]);
  const agent = createNewsletter(
    log,
    {
      template: "product-update",
      topic: "Product updates",
      prompt: "Three changes from the changelog since Nov 3",
    },
    NOW,
  );
  expect(agent.drafted_by).toBe("agent");
  expect(agent.drafted_from).toBe("the changelog");
  expect(agent.blocks.every((b) => b.by === "agent")).toBe(true);
  expect(agent.blocks[2]?.text).toBe(
    "Hi {first_name}, Three changes from the changelog since Nov 3.",
  );
  expect(listNewsletters(log).counts.draft).toBe(5);
  expect(() => createNewsletter(log, { template: "nope", topic: "Offers" }, NOW)).toThrow(ApiError);
});

test("templates: 8 ready to use, a blank one and 3 saved", () => {
  const { data } = listNewsletterTemplates();
  expect(data.filter((t) => t.kind === "starter")).toHaveLength(8);
  expect(data.filter((t) => t.kind === "saved")).toHaveLength(3);
  expect(data.find((t) => t.id === "blank")?.blocks).toEqual(["logo"]);
});

test("topics count the newsletters sent to each", () => {
  const { data } = listTopics();
  expect(data.map((t) => [t.name, t.subscribers, t.newsletters_sent])).toEqual([
    ["Product updates", 15_541, 3],
    ["Offers", 12_880, 2],
    ["Tips", 9_212, 2],
    ["Events", 4_120, 2],
  ]);
  expect(data[0]?.last_sent_at).toBe("2026-11-03T09:00:00Z");
});

test("the brand saves whole and refuses an empty address", () => {
  expect(getBrand().postal_address).toBe("100 Example Street, Springfield");
  const saved = putBrand({ ...getBrand(), primary_color: "#0f766e", font: "georgia" });
  expect(saved).toMatchObject({ primary_color: "#0f766e", font: "georgia" });
  expect(() => putBrand({ ...getBrand(), postal_address: " " })).toThrow(ApiError);
  expect(() => putBrand({ ...getBrand(), primary_color: "blue" })).toThrow(ApiError);
});
