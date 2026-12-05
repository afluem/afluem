import { expect, test } from "vitest";
import { DOCS, docsLabel, docsOf, PAGE_DOCS } from "./docs.ts";
import { CONSOLE_PAGES } from "./router.tsx";

const SOURCES = import.meta.glob<string>("../../../docs/src/content/docs/**/*.mdx", {
  query: "?raw",
  import: "default",
  eager: true,
});

const slug = (heading: string) =>
  heading
    .toLowerCase()
    .replace(/[^\p{L}\p{N} _-]/gu, "")
    .replace(/ /g, "-");

const PAGES = new Map(
  Object.entries(SOURCES).map(([file, text]) => {
    const page = file
      .replace(/^.*\/content\/docs\//, "")
      .replace(/\.mdx$/, "")
      .replace(/(^|\/)index$/, "");
    const prose = text.replace(/```[\s\S]*?```/g, "");
    const anchors = [...prose.matchAll(/^#{2,6}\s+(.+?)\s*$/gm)].map((m) => slug(m[1] ?? ""));
    return [page, new Set(anchors)];
  }),
);

const LINKS = [...Object.values(DOCS), ...Object.values(PAGE_DOCS)].filter(
  (href) => href !== DOCS.apiReference,
);

test("every console page has its own docs page", () => {
  const missing = CONSOLE_PAGES.filter((p) => !(p.id in PAGE_DOCS)).map((p) => p.href);
  expect(missing).toEqual([]);
});

test.each(LINKS)("%s is a docs page, and its anchor a heading of it", (href) => {
  const url = new URL(href, "http://instance.local");
  const page = url.pathname.replace(/^\/docs\//, "").replace(/\/$/, "");
  const anchors = PAGES.get(page);
  expect(anchors, `no docs page ${page}`).toBeDefined();
  if (url.hash) expect([...(anchors ?? [])]).toContain(url.hash.slice(1));
});

test("the footer prints the page's docs path, and a page without one the console's", () => {
  expect(docsLabel(docsOf("webhooks"))).toBe("/docs/console/webhooks");
  expect(docsLabel(docsOf("sending-limits"))).toBe("/docs/console/settings/sending-limits");
  expect(docsOf("newsletters")).toBe(DOCS.console);
  expect(docsLabel(DOCS.setupToFix)).toBe("/docs/console/overview");
});
