import { ApiError } from "../errors.ts";
import type { BlockKind, NewsletterTemplate, NewsletterTemplateList } from "../types.ts";

const CHECKS = 22;

const t = (
  id: string,
  name: string,
  hint: string,
  kind: NewsletterTemplate["kind"],
  blocks: BlockKind[],
  passed = 8,
): NewsletterTemplate => ({
  id,
  name,
  hint,
  kind,
  blocks,
  checks_passed: passed,
  checks_total: CHECKS,
});

const TEMPLATES: NewsletterTemplate[] = [
  t("product-update", "Product update", "What shipped, one block per change", "starter", [
    "logo",
    "heading",
    "text",
    "item",
    "item",
    "item",
    "button",
  ]),
  t("announcement", "Announcement", "One big piece of news and one button", "starter", [
    "bar",
    "image",
    "heading",
    "text",
    "button",
  ]),
  t("digest", "Digest", "A roundup of links or posts in two columns", "starter", [
    "logo",
    "heading",
    "columns",
    "columns",
  ]),
  t("offer", "Offer", "A discount with an end date and a code", "starter", [
    "logo",
    "heading",
    "text",
    "image",
    "button",
  ]),
  t("event-invite", "Event invite", "Date, place or link, and a calendar file", "starter", [
    "logo",
    "date",
    "heading",
    "text",
    "image",
    "button",
  ]),
  t("letter", "Letter", "Plain text from a person, reads like a reply", "starter", ["text"], 9),
  t("welcome", "Welcome", "For new contacts on a topic, sent once", "starter", [
    "logo",
    "heading",
    "text",
    "image",
    "text",
    "button",
  ]),
  t("changelog", "Changelog", "Dated entries, written from your release notes", "starter", [
    "logo",
    "heading",
    "date",
    "text",
    "date",
    "text",
  ]),
  t("blank", "Blank", "Your logo and footer, nothing else", "blank", ["logo"], 6),
  t("tpl_01", "Acme monthly", "Saved from the October product update", "saved", [
    "logo",
    "heading",
    "text",
    "item",
    "item",
    "button",
  ]),
  t("tpl_02", "Webinar follow-up", "The recording, the slides and one question", "saved", [
    "logo",
    "heading",
    "text",
    "button",
    "text",
  ]),
  t("tpl_03", "Short release notes", "Three lines and a link", "saved", [
    "logo",
    "heading",
    "text",
    "button",
  ]),
];

export const listNewsletterTemplates = (): NewsletterTemplateList => ({ data: TEMPLATES });

export function findTemplate(id: string) {
  const template = TEMPLATES.find((x) => x.id === id);
  if (!template) throw new ApiError(404, `No template ${id}.`);
  return template;
}
