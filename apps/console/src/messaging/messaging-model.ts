import type { EmailBrand, NewsletterProps } from "@afluem/email";
import type { StatusKind } from "@afluem/react";
import type {
  BlockKind,
  Brand,
  ContactOutcome,
  Newsletter,
  NewsletterCheck,
  NewsletterDetail,
  NewsletterStatus,
} from "../api/index.ts";
import { stringifySearch } from "../search.ts";
import { localSends } from "../time-zones.ts";

export const MESSAGING_PATH = "/messaging";
export const HOME_PATH = `${MESSAGING_PATH}/home`;
export const REVIEW_PATH = `${MESSAGING_PATH}/review`;
export const NEWSLETTERS_PATH = `${MESSAGING_PATH}/newsletters`;
export const NEW_NEWSLETTER_PATH = `${NEWSLETTERS_PATH}/new`;
export const JOURNEYS_PATH = `${MESSAGING_PATH}/journeys`;
export const TEMPLATES_PATH = `${MESSAGING_PATH}/templates`;
export const CONTACTS_PATH = `${MESSAGING_PATH}/contacts`;
export const TOPICS_PATH = `${MESSAGING_PATH}/topics`;

export const NEWSLETTER_TABS = [
  "content",
  "checks",
  "preview",
  "plain-text",
  "html",
  "report",
  "recipients",
] as const;

export type NewsletterTab = (typeof NEWSLETTER_TABS)[number];

export const newsletterPath = (id: string, tab: NewsletterTab = "content") =>
  tab === "content" ? `${NEWSLETTERS_PATH}/${id}` : `${NEWSLETTERS_PATH}/${id}/${tab}`;

export const openPath = (n: Pick<Newsletter, "id" | "status">) =>
  newsletterPath(n.id, n.status === "sent" ? "report" : "content");

export const NEWSLETTER_STATUSES: NewsletterStatus[] = ["draft", "in_review", "scheduled", "sent"];

export const NEWSLETTER_STATUS: Record<NewsletterStatus, { kind: StatusKind; word: string }> = {
  draft: { kind: "unknown", word: "Draft" },
  in_review: { kind: "info", word: "In review" },
  scheduled: { kind: "info", word: "Scheduled" },
  sent: { kind: "ok", word: "Sent" },
};

export const STATUS_TAB: Record<NewsletterStatus, string> = {
  draft: "Drafts",
  in_review: "In review",
  scheduled: "Scheduled",
  sent: "Sent",
};

export interface NewslettersSearch {
  status?: NewsletterStatus;
}

export function parseNewslettersSearch(raw: Record<string, unknown>): NewslettersSearch {
  const status = NEWSLETTER_STATUSES.find((s) => s === raw.status);
  return status ? { status } : {};
}

export const newslettersHref = (search: NewslettersSearch) =>
  `${NEWSLETTERS_PATH}${stringifySearch({ ...search })}`;

export type TemplateTab = "ready" | "yours";

export interface TemplatePickSearch {
  tab?: "yours";
}

export const parseTemplatePickSearch = (raw: Record<string, unknown>): TemplatePickSearch =>
  raw.tab === "yours" ? { tab: "yours" } : {};

export const templatePickHref = (tab: TemplateTab) =>
  `${NEW_NEWSLETTER_PATH}${tab === "yours" ? "?tab=yours" : ""}`;

const AGENT = "agent";

export function authorLine(n: Pick<Newsletter, "drafted_by" | "edited_by" | "approved_by">) {
  if (n.drafted_by !== AGENT) return n.drafted_by;
  if (n.approved_by) return `Drafted by the agent, approved by ${n.approved_by}`;
  if (n.edited_by) return `Drafted by the agent, edited by ${n.edited_by}`;
  return "Drafted by the agent";
}

export const authorName = (by: string) => (by === AGENT ? "Agent" : by);

export const when = (iso?: string) => (iso ? `${iso.slice(5, 10)} ${iso.slice(11, 16)}` : "-");

export const hhmm = (iso: string) => iso.slice(11, 16);

export const rate = (value: number | undefined, digits = 1) =>
  value === undefined ? "-" : (value * 100).toFixed(digits);

export function points(current: number, previous: number) {
  const diff = Math.round((current - previous) * 1000) / 10;
  return `${diff > 0 ? "+" : diff < 0 ? "-" : ""}${Math.abs(diff).toFixed(1)} pt`;
}

/** The first and last send of a time in each person's time zone, for who gets it. */
export const localSendsOf = (
  n: Pick<NewsletterDetail, "time_zones" | "without_time_zone">,
  sendAt: string,
) =>
  localSends(
    sendAt,
    n.time_zones.map((z) => z.time_zone),
    n.without_time_zone > 0,
  );

export const whenMs = (ms: number) => when(new Date(ms).toISOString());

export const OUTCOMES: ContactOutcome[] = [
  "delivered",
  "opened",
  "clicked",
  "returned",
  "complained",
  "unsubscribed",
];

export interface RecipientsSearch {
  q?: string;
  outcome?: ContactOutcome;
  page?: number;
}

export function parseRecipientsSearch(raw: Record<string, unknown>): RecipientsSearch {
  const search: RecipientsSearch = {};
  const q = typeof raw.q === "string" ? raw.q.trim() : "";
  if (q) search.q = q;
  const outcome = OUTCOMES.find((o) => o === raw.outcome);
  if (outcome) search.outcome = outcome;
  const page = Number(raw.page);
  if (Number.isInteger(page) && page > 1) search.page = page;
  return search;
}

/** A change to the search or the outcome starts again from the first page. */
export function changeRecipientsSearch(
  current: RecipientsSearch,
  changes: Partial<RecipientsSearch>,
): RecipientsSearch {
  const next: RecipientsSearch = { ...current, ...changes };
  if (!("page" in changes)) delete next.page;
  if (!next.q) delete next.q;
  if (!next.outcome) delete next.outcome;
  return next;
}

export const recipientsHref = (id: string, search: RecipientsSearch) =>
  `${newsletterPath(id, "recipients")}${stringifySearch({ ...search })}`;

export function toImprove<C extends NewsletterCheck = NewsletterCheck>(
  groups: { id: string; title: string; checks: C[] }[],
): ImproveGroup<C>[] {
  const all = groups.flatMap((g) => g.checks);
  const problems = [
    ...all.filter((c) => c.status === "fail"),
    ...all.filter((c) => c.status === "warn"),
  ];
  const rest = groups
    .map((g) => ({ id: g.id, title: g.title, checks: g.checks.filter((c) => c.status === "ok") }))
    .filter((g) => g.checks.length > 0);
  return problems.length > 0
    ? [{ id: "improve", title: "To improve", checks: problems }, ...rest]
    : rest;
}

export interface ImproveGroup<C extends NewsletterCheck = NewsletterCheck> {
  id: string;
  title: string;
  checks: C[];
}

export const BLOCK_LABEL: Record<BlockKind, string> = {
  logo: "Logo",
  bar: "Color bar",
  heading: "Heading",
  text: "Text",
  image: "Image",
  button: "Button",
  columns: "Two columns",
  item: "Item",
  date: "Date",
};

export function blockSummary(kinds: BlockKind[]) {
  const out: { id: string; kind: BlockKind; count: number }[] = [];
  kinds.forEach((kind, k) => {
    const last = out[out.length - 1];
    if (last && last.kind === kind) last.count += 1;
    else out.push({ id: `${kind}-${k}`, kind, count: 1 });
  });
  return out.map((b) => ({
    id: b.id,
    label: b.count > 1 ? `${BLOCK_LABEL[b.kind]} x ${b.count}` : BLOCK_LABEL[b.kind],
  }));
}

export function topicFor(template: string) {
  if (template === "offer") return "Offers";
  if (template === "event-invite") return "Events";
  if (["product-update", "changelog", "announcement"].includes(template)) return "Product updates";
  return "Tips";
}

export function templateForPrompt(prompt: string) {
  const p = prompt.toLowerCase();
  if (p.includes("product update")) return "product-update";
  if (/changelog|release notes/.test(p)) return "changelog";
  if (/offer|discount|% off|sale/.test(p)) return "offer";
  if (/event|webinar|meetup|invite/.test(p)) return "event-invite";
  if (/welcome/.test(p)) return "welcome";
  if (/roundup|digest/.test(p)) return "digest";
  return "product-update";
}

export const FONT_LABEL: Record<Brand["font"], string> = {
  system: "System default",
  helvetica: "Helvetica",
  georgia: "Georgia",
  ibm_plex_sans: "IBM Plex Sans",
};

export const emailBrand = (b: Brand): EmailBrand => ({
  name: b.name,
  color: b.primary_color,
  font: b.font,
  postalAddress: b.postal_address,
});

export const UNSUBSCRIBE_FIELD = "{unsubscribe_url}";
export const TOPICS_FIELD = "{topics_url}";

export const emailProps = (
  n: Pick<NewsletterDetail, "subject" | "preview_text" | "blocks" | "topic">,
  brand: Brand,
): NewsletterProps => ({
  subject: n.subject,
  ...(n.preview_text ? { preview: n.preview_text } : {}),
  brand: emailBrand(brand),
  blocks: n.blocks,
  topic: n.topic,
  unsubscribeHref: UNSUBSCRIBE_FIELD,
  preferencesHref: TOPICS_FIELD,
});

export const footerText = (brand: Pick<Brand, "name" | "postal_address">, topic: string) =>
  `${brand.name}, ${brand.postal_address}. You get this because you subscribed to ${topic}. Unsubscribe or choose topics.`;

export function defaultSendAt(now: Date) {
  const day = new Date(now.getTime() + 2 * 86_400_000).toISOString().slice(0, 10);
  return `${day} 09:00`;
}

export function parseSendAt(text: string) {
  const m = /^(\d{4}-\d{2}-\d{2})[ T](\d{2}):(\d{2})$/.exec(text.trim());
  if (!m) return null;
  const iso = `${m[1]}T${m[2]}:${m[3]}:00Z`;
  return Number.isNaN(Date.parse(iso)) ? null : iso;
}

export function authorParts(blocks: { by: string }[]) {
  const counts = new Map<string, number>();
  for (const b of blocks) counts.set(b.by, (counts.get(b.by) ?? 0) + 1);
  return [...counts].map(([by, n]) => ({ by, blocks: n })).sort((a, b) => b.blocks - a.blocks);
}
