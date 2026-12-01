import { expect, test } from "vitest";
import type { Brand, NewsletterCheckGroup } from "../api/index.ts";
import {
  authorLine,
  authorParts,
  blockSummary,
  defaultSendAt,
  emailProps,
  footerText,
  newsletterPath,
  openPath,
  parseNewslettersSearch,
  parseSendAt,
  parseTemplatePickSearch,
  points,
  templateForPrompt,
  toImprove,
  topicFor,
  when,
} from "./messaging-model.ts";

test("names who wrote and approved a newsletter", () => {
  expect(authorLine({ drafted_by: "agent", approved_by: "Tiago Ferraz" })).toBe(
    "Drafted by the agent, approved by Tiago Ferraz",
  );
  expect(authorLine({ drafted_by: "agent", edited_by: "Ana Souza" })).toBe(
    "Drafted by the agent, edited by Ana Souza",
  );
  expect(authorLine({ drafted_by: "agent" })).toBe("Drafted by the agent");
  expect(authorLine({ drafted_by: "Ana Souza", approved_by: "Tiago Ferraz" })).toBe("Ana Souza");
});

test("paths: content is the newsletter itself, a sent one opens its report", () => {
  expect(newsletterPath("nl_01")).toBe("/messaging/newsletters/nl_01");
  expect(newsletterPath("nl_01", "checks")).toBe("/messaging/newsletters/nl_01/checks");
  expect(openPath({ id: "nl_04", status: "sent" })).toBe("/messaging/newsletters/nl_04/report");
  expect(openPath({ id: "nl_02", status: "scheduled" })).toBe("/messaging/newsletters/nl_02");
});

test("reads the status and template tab from the URL, ignoring unknown values", () => {
  expect(parseNewslettersSearch({ status: "in_review" })).toEqual({ status: "in_review" });
  expect(parseNewslettersSearch({ status: "archived" })).toEqual({});
  expect(parseTemplatePickSearch({ tab: "yours" })).toEqual({ tab: "yours" });
  expect(parseTemplatePickSearch({ tab: "other" })).toEqual({});
});

test("writes times and changes as the list shows them", () => {
  expect(when("2026-12-02T09:00:00Z")).toBe("12-02 09:00");
  expect(when(undefined)).toBe("-");
  expect(points(0.491, 0.449)).toBe("+4.2 pt");
  expect(points(0.069, 0.072)).toBe("-0.3 pt");
  expect(points(0.5, 0.5)).toBe("0.0 pt");
});

test("puts failures, then warnings, under To improve, and keeps the rest in their groups", () => {
  const groups: NewsletterCheckGroup[] = [
    {
      id: "content",
      title: "Content",
      checks: [
        { id: "a", status: "ok", title: "A" },
        { id: "b", status: "warn", title: "B" },
      ],
    },
    {
      id: "law",
      title: "Law",
      checks: [
        { id: "c", status: "fail", title: "C" },
        { id: "d", status: "ok", title: "D" },
      ],
    },
  ];
  expect(toImprove(groups).map((g) => [g.title, g.checks.map((c) => c.id)])).toEqual([
    ["To improve", ["c", "b"]],
    ["Content", ["a"]],
    ["Law", ["d"]],
  ]);
  expect(toImprove([groups[0] as NewsletterCheckGroup]).map((g) => g.title)).toEqual([
    "To improve",
    "Content",
  ]);
});

test("counts repeated blocks once, and the share of each author", () => {
  expect(
    blockSummary(["logo", "heading", "item", "item", "item", "button"]).map((b) => b.label),
  ).toEqual(["Logo", "Heading", "Item x 3", "Button"]);
  expect(authorParts([{ by: "agent" }, { by: "Ana Souza" }, { by: "agent" }])).toEqual([
    { by: "agent", blocks: 2 },
    { by: "Ana Souza", blocks: 1 },
  ]);
});

test("guesses the template and topic of a request to the agent", () => {
  expect(templateForPrompt("Write the November product update from the changelog")).toBe(
    "product-update",
  );
  expect(templateForPrompt("A 20% discount until Friday")).toBe("offer");
  expect(templateForPrompt("Invite them to the webinar")).toBe("event-invite");
  expect(templateForPrompt("Anything")).toBe("product-update");
  expect(topicFor("offer")).toBe("Offers");
  expect(topicFor("letter")).toBe("Tips");
});

test("a send time is two days ahead at 09:00 UTC, and only a full date and time is read", () => {
  expect(defaultSendAt(new Date("2026-11-30T14:37:12Z"))).toBe("2026-12-02 09:00");
  expect(parseSendAt("2026-12-02 09:00")).toBe("2026-12-02T09:00:00Z");
  expect(parseSendAt("tomorrow")).toBeNull();
  expect(parseSendAt("2026-13-40 09:00")).toBeNull();
});

test("the email props map the brand and fill the footer links per reader", () => {
  const brand: Brand = {
    name: "Acme",
    logo: "acme-logo.png",
    primary_color: "#2451b3",
    font: "georgia",
    postal_address: "100 Example Street, Springfield",
  };
  const n = {
    subject: "Hi <there>",
    preview_text: "",
    topic: "Product updates",
    blocks: [{ id: "b1", kind: "heading" as const, by: "agent", text: "What changed" }],
  };
  expect(emailProps(n, brand)).toEqual({
    subject: "Hi <there>",
    brand: {
      name: "Acme",
      color: "#2451b3",
      font: "georgia",
      postalAddress: "100 Example Street, Springfield",
    },
    blocks: n.blocks,
    topic: "Product updates",
    unsubscribeHref: "{unsubscribe_url}",
    preferencesHref: "{topics_url}",
  });
  expect(footerText(brand, "Product updates")).toBe(
    "Acme, 100 Example Street, Springfield. You get this because you subscribed to Product updates. Unsubscribe or choose topics.",
  );
});
