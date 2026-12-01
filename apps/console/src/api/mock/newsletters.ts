import { localSends } from "../../time-zones.ts";
import { ApiError } from "../errors.ts";
import type {
  Author,
  ListNewsletterRecipientsQuery,
  Newsletter,
  NewsletterApproval,
  NewsletterBlock,
  NewsletterCheck,
  NewsletterCheckGroup,
  NewsletterChecks,
  NewsletterDetail,
  NewsletterList,
  NewsletterRates,
  NewsletterRecipientList,
  NewsletterReport,
  NewsletterReportRates,
  NewsletterRequest,
  NewsletterStatus,
  NewsletterTemplate,
  NewsletterTest,
  NewsletterTestRequest,
  NewsletterUpdate,
  Topic,
  TopicList,
} from "../types.ts";
import { PROVIDERS, SEGMENT, type SentNewsletter } from "./deliveries.ts";
import type { Log } from "./engine.ts";
import { findTemplate } from "./newsletter-templates.ts";
import { apportion } from "./random.ts";
import { audience, listRecipients, type Tally, tally } from "./recipients.ts";
import { isTopic, subscribersOf, TOPICS } from "./topics.ts";

export const AGENT = "agent";
export const ME = "Ana Souza";
export const REVIEWER = "Tiago Ferraz";

type Computed =
  | "recipients"
  | "subscribers"
  | "suppressed"
  | "outside_segment"
  | "gets"
  | "time_zones"
  | "without_time_zone"
  | "delivered_rate"
  | "opened_rate"
  | "clicked_rate"
  | "first_send_at"
  | "last_send_at";

/** How likely a reader is to open, click and leave; what a send does is counted per contact. */
interface Propensity {
  delivered: number;
  opened: number;
  clicked: number;
  unsubscribed: number;
}

interface MockNewsletter extends Omit<NewsletterDetail, Computed> {
  propensity?: Propensity;
  plain_chars?: number;
  size_kb?: number;
  content?: { version: number; html: string; text: string };
}

const DAY = 86_400_000;
const count = new Intl.NumberFormat("en-US");
const isoOf = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");

const HOUR = 3_600_000;

let seq = 0;
const block = (
  kind: NewsletterBlock["kind"],
  by: Author,
  fields: Omit<NewsletterBlock, "id" | "kind" | "by"> = {},
): NewsletterBlock => {
  seq += 1;
  return { id: `blk_${String(seq).padStart(3, "0")}`, kind, by, ...fields };
};

const COPY: Record<NewsletterBlock["kind"], Omit<NewsletterBlock, "id" | "kind" | "by">> = {
  logo: {},
  bar: {},
  heading: { text: "A heading" },
  text: { text: "Write the first lines here." },
  image: { title: "Image, 1200 x 600", href: "https://example.net" },
  button: { text: "Read more", href: "https://example.net" },
  columns: { title: "Two posts", text: "A title and two lines for each post." },
  item: { title: "A change", text: "What it does and who it is for." },
  date: { text: "Thursday, December 10, 16:00 UTC" },
};

function blocksFor(template: NewsletterTemplate, by: Author, prompt?: string): NewsletterBlock[] {
  let wroteIntro = false;
  return template.blocks.map((kind) => {
    if (kind === "text" && prompt && !wroteIntro) {
      wroteIntro = true;
      return block(kind, by, { text: `Hi {first_name}, ${prompt.trim().replace(/\.$/, "")}.` });
    }
    return block(kind, by, COPY[kind]);
  });
}

interface Seed {
  id: string;
  name: string;
  subject: string;
  preview?: string;
  status: NewsletterStatus;
  topic: string;
  drafted_by: Author;
  edited_by?: string;
  approved_by?: string;
  created: string;
  send_at?: string;
  local_time?: boolean;
  rates?: [number, number, number, number];
  template?: string;
}

const SEEDS: Seed[] = [
  {
    id: "nl_02",
    name: "30% off annual plans until Dec 5",
    subject: "30% off annual plans, until December 5",
    status: "scheduled",
    topic: "Offers",
    drafted_by: ME,
    approved_by: REVIEWER,
    created: "2026-11-26T10:12:00Z",
    send_at: "2026-12-02T09:00:00Z",
    local_time: true,
    template: "offer",
  },
  {
    id: "nl_03",
    name: "December roadmap",
    subject: "What we are building in December",
    status: "draft",
    topic: "Product updates",
    drafted_by: REVIEWER,
    created: "2026-11-25T16:30:00Z",
  },
  {
    id: "nl_07",
    name: "Holiday support hours",
    subject: "Our support hours over the holidays",
    status: "draft",
    topic: "Product updates",
    drafted_by: AGENT,
    created: "2026-11-20T11:05:00Z",
    template: "announcement",
  },
  {
    id: "nl_08",
    name: "Year in review",
    subject: "",
    status: "draft",
    topic: "Tips",
    drafted_by: ME,
    created: "2026-11-18T09:40:00Z",
    template: "digest",
  },
  {
    id: "nl_09",
    name: "Black Friday: 30% off monthly plans",
    subject: "30% off monthly plans, today only",
    status: "sent",
    topic: "Offers",
    drafted_by: AGENT,
    approved_by: REVIEWER,
    created: "2026-11-21T10:00:00Z",
    send_at: "2026-11-24T09:00:00Z",
    rates: [0.995, 0.412, 0.058, 0.0031],
    template: "offer",
  },
  {
    id: "nl_10",
    name: "Webinar: moving your lists",
    subject: "Live on Dec 10: moving your lists without losing a contact",
    status: "sent",
    topic: "Events",
    drafted_by: ME,
    approved_by: REVIEWER,
    created: "2026-11-12T14:00:00Z",
    send_at: "2026-11-17T15:00:00Z",
    rates: [0.996, 0.382, 0.094, 0.0012],
    template: "event-invite",
  },
  {
    id: "nl_11",
    name: "Five ways to clean a list",
    subject: "Five ways to clean a list, {first_name}",
    status: "sent",
    topic: "Tips",
    drafted_by: AGENT,
    approved_by: ME,
    created: "2026-11-06T09:00:00Z",
    send_at: "2026-11-10T14:00:00Z",
    rates: [0.996, 0.439, 0.064, 0.0019],
    template: "digest",
  },
  {
    id: "nl_04",
    name: "October product update",
    subject: "What changed in October, {first_name}",
    status: "sent",
    topic: "Product updates",
    drafted_by: AGENT,
    approved_by: REVIEWER,
    created: "2026-10-30T13:20:00Z",
    send_at: "2026-11-03T09:00:00Z",
    rates: [0.997, 0.491, 0.072, 0.0018],
  },
  {
    id: "nl_05",
    name: "What teams send in their first week",
    subject: "What teams send in their first week",
    status: "sent",
    topic: "Tips",
    drafted_by: ME,
    created: "2026-10-22T10:00:00Z",
    send_at: "2026-10-27T14:00:00Z",
    rates: [0.995, 0.44, 0.058, 0.0021],
    template: "letter",
  },
  {
    id: "nl_06",
    name: "Q3 changelog",
    subject: "Everything that shipped in Q3",
    status: "sent",
    topic: "Product updates",
    drafted_by: AGENT,
    approved_by: ME,
    created: "2026-10-02T15:00:00Z",
    send_at: "2026-10-06T09:00:00Z",
    rates: [0.998, 0.473, 0.081, 0.0015],
    template: "changelog",
  },
  {
    id: "nl_12",
    name: "September product update",
    subject: "What changed in September, {first_name}",
    status: "sent",
    topic: "Product updates",
    drafted_by: AGENT,
    approved_by: REVIEWER,
    created: "2026-09-24T12:00:00Z",
    send_at: "2026-09-29T09:00:00Z",
    rates: [0.997, 0.468, 0.069, 0.0017],
  },
  {
    id: "nl_13",
    name: "Autumn offer: two months free",
    subject: "Two months free on any annual plan",
    status: "sent",
    topic: "Offers",
    drafted_by: ME,
    approved_by: REVIEWER,
    created: "2026-09-17T09:00:00Z",
    send_at: "2026-09-22T09:00:00Z",
    rates: [0.994, 0.415, 0.051, 0.0029],
    template: "offer",
  },
  {
    id: "nl_14",
    name: "Meetup in Lisbon, Sept 24",
    subject: "Meet the team in Lisbon on September 24",
    status: "sent",
    topic: "Events",
    drafted_by: REVIEWER,
    created: "2026-09-08T11:00:00Z",
    send_at: "2026-09-14T10:00:00Z",
    rates: [0.998, 0.524, 0.113, 0.0008],
    template: "event-invite",
  },
];

function fromSeed(s: Seed): MockNewsletter {
  const template = findTemplate(s.template ?? "product-update");
  const from = blocksFor(template, s.drafted_by);
  const rates = s.rates;
  return {
    id: s.id,
    name: s.name,
    subject: s.subject,
    status: s.status,
    topic: s.topic,
    drafted_by: s.drafted_by,
    ...(s.edited_by ? { edited_by: s.edited_by } : {}),
    ...(s.approved_by ? { approved_by: s.approved_by } : {}),
    ...(s.send_at ? { send_at: s.send_at } : {}),
    ...(s.local_time ? { local_time: true } : {}),
    ...(rates
      ? {
          propensity: {
            delivered: rates[0],
            opened: rates[1],
            clicked: rates[2],
            unsubscribed: rates[3],
          },
        }
      : {}),
    created_at: s.created,
    preview_text: s.subject ? `${s.name}, in two minutes.` : "",
    from: "news@example.net",
    from_status: "verified",
    template: { id: template.id, name: template.name },
    segment: SEGMENT,
    blocks: [
      ...from.filter((b) => b.kind === "logo"),
      ...(s.subject ? [block("heading", s.drafted_by, { text: s.name })] : []),
      ...from.filter((b) => b.kind !== "logo" && b.kind !== "heading"),
    ],
    fallbacks: {},
    ...(s.drafted_by === AGENT ? { drafted_from: "the changelog" } : {}),
    ...(s.status === "scheduled" || s.status === "sent"
      ? {
          review: {
            reviewer: s.approved_by ?? REVIEWER,
            requested_by: s.drafted_by === AGENT ? ME : s.drafted_by,
            requested_at: s.created,
            state: "approved" as const,
          },
        }
      : {}),
    ip_pool: "bulk",
    version: 1,
    updated_at: s.created,
  };
}

const NOVEMBER: MockNewsletter = {
  id: "nl_01",
  name: "November product update",
  subject: "What changed in November, {first_name}",
  status: "in_review",
  topic: "Product updates",
  drafted_by: AGENT,
  edited_by: ME,
  created_at: "2026-11-28T09:12:00Z",
  preview_text: "Three changes and a faster way to import lists.",
  from: "news@example.net",
  from_status: "verified",
  template: { id: "product-update", name: "Product update" },
  segment: SEGMENT,
  blocks: [
    { id: "blk_n0", kind: "logo", by: AGENT },
    { id: "blk_n1", kind: "heading", by: AGENT, text: "What changed in November" },
    {
      id: "blk_n2",
      kind: "text",
      by: AGENT,
      text: "Hi {first_name}, three things shipped this month. Each is live on your account now.",
    },
    {
      id: "blk_n3",
      kind: "image",
      by: AGENT,
      title: "The new import screen, 1200 x 600",
      href: "https://example.net/import",
    },
    {
      id: "blk_n4",
      kind: "item",
      by: ME,
      title: "Import a list in a minute.",
      text: "Drop a CSV and we match the columns; duplicates and invalid addresses stay out.",
    },
  ],
  fallbacks: {},
  drafted_from: "the changelog",
  review: {
    reviewer: REVIEWER,
    requested_by: ME,
    requested_at: "2026-11-30T14:44:00Z",
    state: "waiting",
  },
  last_test: { to: ["ana@example.com"], sent_at: "2026-11-30T14:42:00Z" },
  ip_pool: "bulk",
  version: 2,
  updated_at: "2026-11-30T14:41:00Z",
  plain_chars: 1_204,
  size_kb: 41,
};

const initial = (): MockNewsletter[] => [structuredClone(NOVEMBER), ...SEEDS.map(fromSeed)];

let NEWSLETTERS = initial();

export function resetNewsletters() {
  NEWSLETTERS = initial();
}

function find(id: string) {
  const n = NEWSLETTERS.find((x) => x.id === id);
  if (!n) throw new ApiError(404, `No newsletter ${id}.`);
  return n;
}

const isoOf2 = (ms: number) => isoOf(Math.floor(ms / 1000) * 1000);

const DEFAULT_PROPENSITY: Propensity = {
  delivered: 0.996,
  opened: 0.47,
  clicked: 0.068,
  unsubscribed: 0.002,
};

const sentView = (n: MockNewsletter): SentNewsletter => {
  const p = n.propensity ?? DEFAULT_PROPENSITY;
  return {
    id: n.id,
    name: n.name,
    subject: n.subject,
    from: n.from,
    topic: n.topic,
    send_at: n.send_at ?? n.created_at,
    ...(n.local_time ? { local_time: true } : {}),
    segment: n.segment,
    delivered_rate: p.delivered,
    opened_rate: p.opened,
    clicked_rate: p.clicked,
    unsubscribed_rate: p.unsubscribed,
  };
};

const isSent = (n: MockNewsletter) => n.status === "sent" && n.send_at !== undefined;

const tallyOf = (log: Log, n: MockNewsletter) => tally(log, sentView(n));

function ratesOf(t: Tally) {
  const c = t.counts;
  return {
    delivered_rate: c.all ? c.delivered / c.all : 0,
    opened_rate: c.delivered ? c.opened / c.delivered : 0,
    clicked_rate: c.delivered ? c.clicked / c.delivered : 0,
    bounced_rate: c.all ? c.returned / c.all : 0,
    unsubscribed_rate: c.delivered ? c.unsubscribed / c.delivered : 0,
  };
}

function computed(log: Log, n: MockNewsletter): Pick<NewsletterDetail, Computed> {
  const a = audience(log, n.topic, n.segment);
  const who = { subscribers: a.subscribers, suppressed: a.suppressed, outside_segment: a.outside };
  if (isSent(n)) {
    const t = tallyOf(log, n);
    const { bounced_rate: _b, unsubscribed_rate: _u, ...rates } = ratesOf(t);
    return {
      ...who,
      recipients: t.counts.all,
      gets: t.counts.all,
      time_zones: t.zones,
      without_time_zone: t.zoneless,
      ...rates,
      ...(n.local_time && t.counts.all > 0
        ? { first_send_at: isoOf2(t.first), last_send_at: isoOf2(t.last) }
        : {}),
    };
  }
  const sends =
    n.local_time && n.send_at
      ? localSends(
          n.send_at,
          a.zones.map((z) => z.time_zone),
          a.zoneless > 0,
        )
      : undefined;
  return {
    ...who,
    recipients: a.gets,
    gets: a.gets,
    time_zones: a.zones,
    without_time_zone: a.zoneless,
    ...(sends
      ? { first_send_at: isoOf2(sends.first.at), last_send_at: isoOf2(sends.last.at) }
      : {}),
  };
}

const detail = (log: Log, n: MockNewsletter): NewsletterDetail => {
  const { propensity: _r, plain_chars: _p, size_kb: _s, content: _c, ...rest } = n;
  return { ...structuredClone(rest), ...computed(log, n) };
};

const time = (n: MockNewsletter) => Date.parse(n.send_at ?? n.created_at);

function ordered(list: MockNewsletter[]) {
  const unsent = list
    .filter((n) => n.status !== "sent")
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
  const sent = list.filter((n) => n.status === "sent").sort((a, b) => time(b) - time(a));
  return [...unsent, ...sent];
}

function weighted(log: Log, list: MockNewsletter[]): NewsletterRates {
  const counts = list.map((n) => tallyOf(log, n).counts);
  const sent = counts.reduce((sum, c) => sum + c.all, 0);
  const delivered = counts.reduce((sum, c) => sum + c.delivered, 0);
  const sum = (pick: (c: (typeof counts)[number]) => number) =>
    counts.reduce((total, c) => total + pick(c), 0);
  return {
    delivered_rate: sent ? delivered / sent : 0,
    opened_rate: delivered ? sum((c) => c.opened) / delivered : 0,
    clicked_rate: delivered ? sum((c) => c.clicked) / delivered : 0,
    unsubscribed_rate: delivered ? sum((c) => c.unsubscribed) / delivered : 0,
  };
}

function listItem(log: Log, n: MockNewsletter): Newsletter {
  const d = detail(log, n);
  const pick = <K extends keyof NewsletterDetail>(key: K) =>
    d[key] === undefined ? {} : { [key]: d[key] };
  return {
    id: d.id,
    name: d.name,
    subject: d.subject,
    status: d.status,
    topic: d.topic,
    recipients: d.recipients,
    drafted_by: d.drafted_by,
    ...pick("edited_by"),
    ...pick("approved_by"),
    ...pick("send_at"),
    ...pick("local_time"),
    ...pick("first_send_at"),
    ...pick("last_send_at"),
    ...pick("delivered_rate"),
    ...pick("opened_rate"),
    ...pick("clicked_rate"),
    created_at: d.created_at,
  };
}

export function listNewsletters(
  log: Log,
  status?: NewsletterStatus,
  empty = false,
): NewsletterList {
  const all = empty ? [] : NEWSLETTERS;
  const t = log.now * 1000;
  const sentIn = (from: number, to: number) =>
    all.filter((n) => isSent(n) && time(n) > from && time(n) <= to);
  const recent = sentIn(t - 30 * DAY, t);
  const before = sentIn(t - 60 * DAY, t - 30 * DAY);
  const rates = weighted(log, recent);
  const by = (s: NewsletterStatus) => all.filter((n) => n.status === s).length;
  return {
    data: ordered(all.filter((n) => !status || n.status === status)).map((n) => listItem(log, n)),
    counts: {
      all: all.length,
      draft: by("draft"),
      in_review: by("in_review"),
      scheduled: by("scheduled"),
      sent: by("sent"),
    },
    totals: {
      ...rates,
      sent: recent.reduce((sum, n) => sum + tallyOf(log, n).counts.all, 0),
      newsletters: recent.length,
      unsubscribed: recent.reduce((sum, n) => sum + tallyOf(log, n).counts.unsubscribed, 0),
      previous: before.length > 0 ? weighted(log, before) : rates,
    },
  };
}

export const getNewsletter = (log: Log, id: string) => detail(log, find(id));

const domainOf = (address: string) => address.split("@")[1] ?? "";

const MERGE = "{first_name}";

function mergeSnippet(n: MockNewsletter) {
  const source =
    n.blocks.find((b) => b.text?.includes(MERGE))?.text ??
    (n.subject.includes(MERGE) ? n.subject : "");
  const text = source.replace(MERGE, "");
  const end = text.indexOf(" ", 20);
  return end < 0 ? text : text.slice(0, end);
}

function plainText(n: Pick<NewsletterDetail, "blocks">, footer: string) {
  return [
    ...n.blocks.flatMap((b) => {
      const parts = [b.title, b.text].filter(Boolean).join(" ");
      if (b.kind === "image") return [`[${b.title ?? "Image"}]`];
      if (b.kind === "button") return [`${b.text ?? ""}: ${b.href ?? ""}`];
      return parts ? [parts] : [];
    }),
    footer,
  ].join("\n\n");
}

const hhmm = (iso: string) => iso.slice(11, 16);

function checkGroups(log: Log, n: MockNewsletter): NewsletterCheckGroup[] {
  const who = audience(log, n.topic, n.segment);
  const domain = domainOf(n.from);
  const root = domain.split(".").length === 2;
  const usesMerge = n.subject.includes(MERGE) || n.blocks.some((b) => b.text?.includes(MERGE));
  const fallback = n.fallbacks.first_name;
  const links = n.blocks.filter((b) => b.href).length + 3;
  const images = n.blocks.filter((b) => b.kind === "image").length;
  const plain = n.plain_chars ?? plainText(n, "").length;
  const ok = (id: string, title: string, value: string, detailText?: string): NewsletterCheck => ({
    id,
    status: "ok",
    title,
    value,
    ...(detailText ? { detail: detailText } : {}),
  });

  const subject: NewsletterCheck = !n.subject.trim()
    ? {
        id: "subject",
        status: "fail",
        title: "Subject is empty",
        detail: "Write a subject before the newsletter is approved.",
        value: "0",
      }
    : n.subject.length > 60
      ? {
          id: "subject",
          status: "warn",
          title: "Subject is cut on phones",
          detail: "Phones show about 60 characters.",
          value: String(n.subject.length),
        }
      : ok("subject", "Subject fits the inbox", String(n.subject.length), "Shown whole on phones.");

  const preview: NewsletterCheck = n.preview_text
    ? ok("preview", "Preview text set", String(n.preview_text.length))
    : {
        id: "preview",
        status: "warn",
        title: "No preview text",
        detail: "Inboxes show the first line of the body instead.",
        value: "0",
      };

  const empty = who.unnamed;
  const merge: NewsletterCheck = !usesMerge
    ? ok("merge", "No merge fields to fill", "0")
    : fallback
      ? ok("merge", `${MERGE} has a fallback`, fallback, `"${fallback}" where it is empty.`)
      : {
          id: "merge",
          status: "warn",
          title: `${MERGE} is empty for ${count.format(empty)} people`,
          detail: `They would read "${mergeSnippet(n)}". Set a fallback such as "there".`,
          value: count.format(empty),
          action: { kind: "set_fallback", label: "Set fallback", value: "first_name" },
        };

  const test: NewsletterCheck = n.last_test
    ? ok(
        "test",
        "Test sent",
        String(n.last_test.to.length),
        `To ${n.last_test.to.join(", ")}, ${hhmm(n.last_test.sent_at)}.`,
      )
    : {
        id: "test",
        status: "warn",
        title: "No test sent",
        detail: "Send one to see it in a real inbox.",
        value: "0",
      };

  const noReply = /^no-?reply@/i.test(n.from);
  const replies: NewsletterCheck = noReply
    ? {
        id: "replies",
        status: "warn",
        title: "Replies go nowhere",
        detail: `${n.from} is a no-reply address.`,
        value: "no-reply: 1",
      }
    : ok(
        "replies",
        "Replies reach a person",
        "no-reply: 0",
        `From and Reply-To are ${n.from}, not a no-reply address.`,
      );

  const subdomain: NewsletterCheck = root
    ? {
        id: "subdomain",
        status: "warn",
        title: "Send from a subdomain",
        detail: `${n.from} sends from the root domain. A subdomain such as news.${domain} keeps newsletter complaints off the domain your people log in and get receipts from.`,
        value: "root",
        action: { kind: "add_domain", label: `Add news.${domain}`, value: `news.${domain}` },
      }
    : ok("subdomain", "Sends from a subdomain", "subdomain", domain);

  return [
    {
      id: "content",
      title: "Content",
      checks: [
        subject,
        preview,
        merge,
        ok(
          "plain-text",
          "Plain-text version included",
          `${count.format(plain)} chars`,
          "Generated from the HTML.",
        ),
        replies,
        test,
      ],
    },
    {
      id: "links",
      title: "Links and images",
      checks: [
        ok("links-resolve", `${links} links resolve`, "200", "Each returned 200 in under 400 ms."),
        ok(
          "links-domain",
          "Links match the sending domain",
          `${links} of ${links}`,
          `Every link goes to ${domain}.`,
        ),
        ok(
          "click-tracking",
          "Click tracking on your subdomain",
          "CNAME",
          `click.${domain}, not a shared tracking domain.`,
        ),
        ok("open-tracking", "Open tracking on your subdomain", "CNAME", `click.${domain}.`),
        ok("images-domain", "Images hosted on the sending domain", `${images} of ${images}`),
        ok("svg", "No SVG images", "0", "Gmail and Outlook do not show them."),
        ok(
          "youtube",
          "Full YouTube URLs",
          "0",
          "No youtu.be short links, which filters read as redirects.",
        ),
      ],
    },
    {
      id: "law",
      title: "Law",
      checks: [
        ok(
          "unsubscribe",
          "One-click unsubscribe",
          "RFC 8058",
          `Footer link and List-Unsubscribe-Post, for ${n.topic} only.`,
        ),
        ok("address", "Postal address in the footer", "1"),
      ],
    },
    {
      id: "deliverability",
      title: "Deliverability",
      checks: [
        subdomain,
        ok("dkim", "From domain aligns with DKIM", "aligned", `d=${domain}`),
        ok("spf", "SPF includes the instance", "pass", "include:_spf.mail.example.com"),
        ok(
          "dmarc",
          "DMARC record is valid",
          "p=quarantine",
          `_dmarc.${domain} with reports to dmarc@${domain}.`,
        ),
        ok(
          "size",
          "Body is small",
          `${n.size_kb ?? 30 + n.blocks.length * 2} KB`,
          "Gmail clips messages over 102 KB.",
        ),
        ok("suppressed", "Suppressed addresses left out", count.format(who.suppressed)),
        ok(
          "steps",
          "New contacts go out in steps",
          "2 steps",
          "1,204 added since the last issue: 1,000 first, then the rest an hour later.",
        ),
      ],
    },
  ];
}

export function getNewsletterChecks(log: Log, id: string): NewsletterChecks {
  const n = find(id);
  return { version: n.version, checked_at: n.updated_at, groups: checkGroups(log, n) };
}

const editable = (n: MockNewsletter) => {
  if (n.status === "scheduled" || n.status === "sent") {
    throw new ApiError(409, `${n.name} is ${n.status} and cannot change.`);
  }
};

export function updateNewsletter(log: Log, id: string, update: NewsletterUpdate, now: Date) {
  const n = find(id);
  editable(n);
  const at = isoOf(now.getTime());
  if (update.name !== undefined) n.name = update.name;
  if (update.subject !== undefined) n.subject = update.subject;
  if (update.preview_text !== undefined) n.preview_text = update.preview_text;
  if (update.from !== undefined) n.from = update.from;
  if (update.template !== undefined) {
    const template = findTemplate(update.template);
    n.template = { id: template.id, name: template.name };
  }
  if (update.blocks !== undefined) {
    n.blocks = structuredClone(update.blocks);
    if (n.drafted_by === AGENT && update.blocks.some((b) => b.by !== AGENT)) n.edited_by = ME;
  }
  if (update.fallbacks !== undefined) n.fallbacks = { ...n.fallbacks, ...update.fallbacks };
  if (update.status === "in_review") {
    n.status = "in_review";
    n.review = { reviewer: REVIEWER, requested_by: ME, requested_at: at, state: "waiting" };
  }
  if (update.status === "draft") {
    n.status = "draft";
    if (n.review) n.review = { ...n.review, state: "changes_requested" };
  }
  n.version += 1;
  n.updated_at = at;
  return detail(log, n);
}

export const approvedContent = (id: string) => find(id).content;

export function approveNewsletter(log: Log, id: string, approval: NewsletterApproval, now: Date) {
  const n = find(id);
  if (n.status !== "in_review") {
    throw new ApiError(409, "Only a newsletter in review can be approved.");
  }
  if (approval.local_time && !approval.send_at) {
    throw new ApiError(400, "local_time needs send_at.");
  }
  const failed = checkGroups(log, n)
    .flatMap((g) => g.checks)
    .find((c) => c.status === "fail");
  if (failed) throw new ApiError(409, `A failed check blocks approval: ${failed.title}.`);
  if (approval.version !== n.version) {
    throw new ApiError(409, "The newsletter changed since you reviewed it. Review it again.");
  }
  const t = now.getTime();
  const reviewer = n.review?.reviewer ?? REVIEWER;
  n.approved_by = reviewer;
  n.content = { version: approval.version, html: approval.html, text: approval.text };
  if (n.review) n.review = { ...n.review, state: "approved" };
  if (approval.send_at) {
    if (approval.local_time) {
      const a = audience(log, n.topic, n.segment);
      const sends = localSends(
        approval.send_at,
        a.zones.map((z) => z.time_zone),
        a.zoneless > 0,
      );
      if (sends && !(sends.first.at > t)) {
        throw new ApiError(
          400,
          `The first local send, ${isoOf2(sends.first.at).slice(0, 16).replace("T", " ")} UTC in ${sends.first.zone}, has passed.`,
        );
      }
    } else if (!(Date.parse(approval.send_at) > t)) {
      throw new ApiError(400, "send_at must be in the future.");
    }
    n.status = "scheduled";
    n.send_at = approval.send_at;
    if (approval.local_time) n.local_time = true;
    else delete n.local_time;
  } else {
    n.status = "sent";
    n.send_at = isoOf(t);
    delete n.local_time;
    n.propensity = { ...DEFAULT_PROPENSITY };
  }
  n.updated_at = isoOf(t);
  return detail(log, n);
}

const EMAIL = /^[^@\s]+@[^@\s]+\.[^@\s]+$/;

export function sendNewsletterTest(
  id: string,
  request: NewsletterTestRequest,
  now: Date,
): NewsletterTest {
  const n = find(id);
  const to = request.to.map((a) => a.trim()).filter(Boolean);
  if (to.length === 0 || to.length > 5) {
    throw new ApiError(400, "to must hold between 1 and 5 addresses");
  }
  const bad = to.find((a) => !EMAIL.test(a));
  if (bad) throw new ApiError(400, `${bad} is not an email address.`);
  const test = { to, sent_at: isoOf(now.getTime()) };
  n.last_test = test;
  return test;
}

const LINKS: Record<string, string[]> = {
  "Product updates": [
    "example.net/changelog",
    "example.net/import",
    "example.net/pricing",
    "example.net/docs/topics",
  ],
  Offers: ["example.net/pricing", "example.net/checkout", "example.net/plans", "example.net/terms"],
  Tips: ["example.net/blog", "example.net/guides", "example.net/docs", "example.net/community"],
  Events: [
    "example.net/events",
    "example.net/events/calendar.ics",
    "example.net/events/agenda",
    "example.net/events/recordings",
  ],
};

export function getNewsletterReport(log: Log, id: string): NewsletterReport {
  const n = find(id);
  if (!isSent(n)) {
    throw new ApiError(409, `${n.name} has not been sent yet.`);
  }
  const t = tallyOf(log, n);
  const c = t.counts;
  const rates = ratesOf(t);
  const earlier = NEWSLETTERS.filter((x) => isSent(x) && time(x) < time(n))
    .sort((a, b) => time(b) - time(a))
    .slice(0, 10)
    .map((x) => ratesOf(tallyOf(log, x)));
  const mean = (pick: (r: NewsletterReportRates) => number) =>
    earlier.length ? earlier.reduce((sum, r) => sum + pick(r), 0) / earlier.length : pick(rates);
  const opened = Array.from({ length: 24 }, () => 0);
  const clicked = Array.from({ length: 24 }, () => 0);
  const byProvider = new Map<
    string,
    {
      label: string;
      sent: number;
      delivered: number;
      opened: number;
      clicked: number;
      spam: number;
    }
  >();
  for (const { d } of t.rows) {
    if (d.opened_at !== undefined) {
      const h = Math.floor((d.opened_at - t.first) / HOUR);
      if (h >= 0 && h < 24) {
        opened[h] = (opened[h] ?? 0) + 1;
        if (d.outcome === "clicked") clicked[h] = (clicked[h] ?? 0) + 1;
      }
    }
    const p = byProvider.get(d.provider.id) ?? {
      label: d.provider.label,
      sent: 0,
      delivered: 0,
      opened: 0,
      clicked: 0,
      spam: 0,
    };
    p.sent += 1;
    if (d.outcome !== "returned") p.delivered += 1;
    if (d.outcome === "opened" || d.outcome === "clicked") p.opened += 1;
    if (d.outcome === "clicked") p.clicked += 1;
    if (d.outcome === "complained") p.spam += 1;
    byProvider.set(d.provider.id, p);
  }
  const urls = LINKS[n.topic] ?? LINKS["Product updates"] ?? [];
  const linkClicks = apportion(c.clicked, [612, 301, 148, 51]);
  const share = (part: number, whole: number) => (whole ? part / whole : 0);
  return {
    ...rates,
    sent: c.all,
    delivered: c.delivered,
    bounced: c.returned,
    opened: c.opened,
    clicked: c.clicked,
    complained: c.complained,
    unsubscribed: c.unsubscribed,
    average: {
      delivered_rate: mean((r) => r.delivered_rate),
      opened_rate: mean((r) => r.opened_rate),
      clicked_rate: mean((r) => r.clicked_rate),
      bounced_rate: mean((r) => r.bounced_rate),
      unsubscribed_rate: mean((r) => r.unsubscribed_rate),
    },
    opens_by_hour: opened.map((count, h) => ({
      start: isoOf2(t.first + h * HOUR),
      opened: count,
      clicked: clicked[h] ?? 0,
    })),
    links: urls.map((url, k) => ({ url, clicks: linkClicks[k] ?? 0 })),
    providers: PROVIDERS.flatMap((provider) => {
      const p = byProvider.get(provider.id);
      if (!p) return [];
      return [
        {
          provider: { id: provider.id, label: p.label },
          sent: p.sent,
          delivered_rate: share(p.delivered, p.sent),
          opened_rate: share(p.opened, p.delivered),
          clicked_rate: share(p.clicked, p.delivered),
          spam_rate: share(p.spam, p.delivered),
        },
      ];
    }).sort((a, b) => b.sent - a.sent),
  };
}

export function listNewsletterRecipients(
  log: Log,
  id: string,
  query: ListNewsletterRecipientsQuery,
): NewsletterRecipientList {
  const n = find(id);
  if (!isSent(n)) {
    throw new ApiError(409, `${n.name} has not been sent yet.`);
  }
  return listRecipients(log, sentView(n), query);
}

/** A sent newsletter as Messages and the deliveries read it, or undefined. */
export function sentNewsletter(id: string): SentNewsletter | undefined {
  const n = NEWSLETTERS.find((x) => x.id === id);
  return n && isSent(n) ? sentView(n) : undefined;
}

const AGENT_SUBJECT: Record<string, string> = {
  "product-update": "What changed this month, {first_name}",
  announcement: "Something new for you, {first_name}",
  offer: "An offer for you, {first_name}",
  "event-invite": "You are invited, {first_name}",
  welcome: "Welcome, {first_name}",
  changelog: "What shipped, {first_name}",
};

const shortDate = (now: Date) =>
  now.toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });

export function createNewsletter(
  log: Log,
  request: NewsletterRequest,
  now: Date,
): NewsletterDetail {
  const template = findTemplate(request.template);
  if (!isTopic(request.topic)) {
    throw new ApiError(400, `No topic ${request.topic}.`);
  }
  const prompt = request.prompt?.trim();
  const by: Author = prompt ? AGENT : ME;
  const at = isoOf(now.getTime());
  const id = `nl_${String(NEWSLETTERS.length + 1).padStart(2, "0")}`;
  const n: MockNewsletter = {
    id,
    name: `${template.name}, ${shortDate(now)}`,
    subject: prompt ? (AGENT_SUBJECT[template.id] ?? template.name) : "",
    status: "draft",
    topic: request.topic,
    drafted_by: by,
    created_at: at,
    preview_text: prompt ? prompt.slice(0, 90) : "",
    from: "news@example.net",
    from_status: "verified",
    template: { id: template.id, name: template.name },
    segment: SEGMENT,
    blocks: blocksFor(template, by, prompt),
    fallbacks: {},
    ...(prompt
      ? { drafted_from: /changelog/i.test(prompt) ? "the changelog" : "your request" }
      : {}),
    ip_pool: "bulk",
    version: 1,
    updated_at: at,
  };
  NEWSLETTERS.push(n);
  return detail(log, n);
}

export function sentNewsletters(): SentNewsletter[] {
  return NEWSLETTERS.filter(isSent)
    .map(sentView)
    .sort((a, b) => a.send_at.localeCompare(b.send_at));
}

export function listTopics(empty = false): TopicList {
  if (empty) return { data: [] };
  const data: Topic[] = TOPICS.map((t) => {
    const sent = NEWSLETTERS.filter((n) => n.status === "sent" && n.topic === t.name);
    const last = sent.map(time).sort((a, b) => b - a)[0];
    return {
      id: t.id,
      name: t.name,
      subscribers: subscribersOf(t.name),
      newsletters_sent: sent.length,
      ...(last !== undefined ? { last_sent_at: isoOf(last) } : {}),
    };
  });
  return { data };
}
