import { beforeEach, expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { getBrand, putBrand, resetBrand } from "./brand.ts";
import { listNewsletterTemplates } from "./newsletter-templates.ts";
import {
  approvedContent,
  approveNewsletter,
  createNewsletter,
  getNewsletter,
  getNewsletterChecks,
  getNewsletterReport,
  listNewsletters,
  listTopics,
  resetNewsletters,
  sendNewsletterTest,
  updateNewsletter,
} from "./newsletters.ts";

const NOW = new Date("2026-11-30T14:37:12Z");

beforeEach(() => {
  resetNewsletters();
  resetBrand();
});

test("lists 14 newsletters, the ones not sent first, with a count for each status", () => {
  const list = listNewsletters(NOW);
  expect(list.data).toHaveLength(14);
  expect(list.counts).toEqual({ all: 14, draft: 3, in_review: 1, scheduled: 1, sent: 9 });
  expect(list.data.slice(0, 3).map((n) => n.name)).toEqual([
    "November product update",
    "30% off annual plans until Dec 5",
    "December roadmap",
  ]);
  expect(list.data[0]).not.toHaveProperty("blocks");
  expect(listNewsletters(NOW, "sent").data.every((n) => n.status === "sent")).toBe(true);
  expect(listNewsletters(NOW, "sent").counts.all).toBe(14);
});

test("the totals count the newsletters sent in the last 30 days", () => {
  const { totals } = listNewsletters(NOW);
  expect(totals.newsletters).toBe(4);
  expect(totals.sent).toBe(15_448 + 9_105 + 4_020 + 12_650);
  expect(totals.opened_rate).toBeGreaterThan(0.4);
  expect(totals.previous.opened_rate).not.toBe(totals.opened_rate);
  expect(listNewsletters(NOW, undefined, true).data).toEqual([]);
});

test("the November update has 22 checks: two to improve, none failed", () => {
  const checks = getNewsletterChecks("nl_01");
  const all = checks.groups.flatMap((g) => g.checks);
  expect(checks.groups.map((g) => [g.title, g.checks.length])).toEqual([
    ["Content", 6],
    ["Links and images", 7],
    ["Law", 2],
    ["Deliverability", 7],
  ]);
  const warn = all.filter((c) => c.status === "warn");
  expect(warn.map((c) => c.title)).toEqual([
    "{first_name} is empty for 1,912 people",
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
  const next = updateNewsletter("nl_01", { fallbacks: { first_name: "there" } }, NOW);
  expect(next.version).toBe(3);
  const merge = getNewsletterChecks("nl_01")
    .groups.flatMap((g) => g.checks)
    .find((c) => c.id === "merge");
  expect(merge).toMatchObject({ status: "ok", value: "there" });
});

const reviewed = (id: string) => ({
  version: getNewsletter(id).version,
  html: "<p>Hi</p>",
  text: "Hi",
});

test("approving with a time schedules it; without one sends it now", () => {
  const scheduled = approveNewsletter(
    "nl_01",
    { ...reviewed("nl_01"), send_at: "2026-12-02T09:00:00Z" },
    NOW,
  );
  expect(scheduled).toMatchObject({
    status: "scheduled",
    send_at: "2026-12-02T09:00:00Z",
    approved_by: "Tiago Ferraz",
  });
  expect(() => updateNewsletter("nl_01", { subject: "x" }, NOW)).toThrow(/cannot change/);
  resetNewsletters();
  const sent = approveNewsletter("nl_01", reviewed("nl_01"), NOW);
  expect(sent).toMatchObject({ status: "sent", send_at: "2026-11-30T14:37:12Z" });
  expect(getNewsletterReport("nl_01").sent).toBe(12_203);
});

test("a failed check or a newsletter not in review blocks approval", () => {
  expect(() => approveNewsletter("nl_03", reviewed("nl_03"), NOW)).toThrow(/in review/);
  updateNewsletter("nl_08", { status: "in_review" }, NOW);
  expect(getNewsletter("nl_08").review).toMatchObject({
    reviewer: "Tiago Ferraz",
    requested_by: "Ana Souza",
    state: "waiting",
  });
  expect(() => approveNewsletter("nl_08", reviewed("nl_08"), NOW)).toThrow(/Subject is empty/);
  expect(() =>
    approveNewsletter("nl_01", { ...reviewed("nl_01"), send_at: "2026-11-29T09:00:00Z" }, NOW),
  ).toThrow(ApiError);
});

test("the approval keeps the reviewed HTML and text, and only for the current version", () => {
  const stale = { ...reviewed("nl_01"), version: getNewsletter("nl_01").version - 1 };
  expect(() => approveNewsletter("nl_01", stale, NOW)).toThrow(/changed since you reviewed/);
  expect(approvedContent("nl_01")).toBeUndefined();
  approveNewsletter("nl_01", reviewed("nl_01"), NOW);
  expect(approvedContent("nl_01")).toEqual({
    version: getNewsletter("nl_01").version,
    html: "<p>Hi</p>",
    text: "Hi",
  });
});

test("requesting changes sends it back to draft", () => {
  const back = updateNewsletter("nl_01", { status: "draft" }, NOW);
  expect(back.status).toBe("draft");
  expect(back.review?.state).toBe("changes_requested");
});

test("a test send is kept as the last test", () => {
  const sent = sendNewsletterTest("nl_03", { to: ["tiago@example.com"] }, NOW);
  expect(sent).toEqual({ to: ["tiago@example.com"], sent_at: "2026-11-30T14:37:12Z" });
  expect(getNewsletter("nl_03").last_test).toEqual(sent);
  expect(() => sendNewsletterTest("nl_03", { to: ["not an address"] }, NOW)).toThrow(ApiError);
});

test("the October report matches its rates, by hour, link and provider", () => {
  const r = getNewsletterReport("nl_04");
  expect(r).toMatchObject({ sent: 15_448, delivered: 15_402, bounced: 46, unsubscribed: 28 });
  expect(r.opens_by_hour).toHaveLength(24);
  expect(r.opens_by_hour[0]?.start).toBe("2026-11-03T09:00:00Z");
  expect(r.opens_by_hour.reduce((s, h) => s + h.opened, 0)).toBe(Math.round(15_402 * 0.491));
  expect(r.links[0]?.url).toBe("example.net/changelog");
  expect(r.providers[0]?.provider.label).toBe("Gmail");
  expect(r.providers.reduce((s, p) => s + p.sent, 0)).toBe(15_448);
  expect(() => getNewsletterReport("nl_01")).toThrow(/not been sent/);
});

test("a draft from a template is the person's; with a prompt the agent writes it", () => {
  const plain = createNewsletter({ template: "offer", topic: "Offers" }, NOW);
  expect(plain).toMatchObject({ status: "draft", drafted_by: "Ana Souza", subject: "" });
  expect(plain.blocks.map((b) => b.kind)).toEqual(["logo", "heading", "text", "image", "button"]);
  const agent = createNewsletter(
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
  expect(listNewsletters(NOW).counts.draft).toBe(5);
  expect(() => createNewsletter({ template: "nope", topic: "Offers" }, NOW)).toThrow(ApiError);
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
