import { ApiError } from "../errors.ts";
import type {
  Author,
  NewsletterApproval,
  NewsletterBlock,
  NewsletterCheck,
  NewsletterCheckGroup,
  NewsletterChecks,
  NewsletterDetail,
  NewsletterList,
  NewsletterRates,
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
import { findTemplate } from "./newsletter-templates.ts";
import { apportion } from "./random.ts";
import { isTopic, subscribersOf, suppressedOn, TOPICS } from "./topics.ts";

export const AGENT = "agent";
export const ME = "Ana Souza";
export const REVIEWER = "Tiago Ferraz";

interface MockNewsletter extends NewsletterDetail {
  unsubscribed_rate?: number;
  plain_chars?: number;
  size_kb?: number;
  content?: { version: number; html: string; text: string };
}

const DAY = 86_400_000;
const count = new Intl.NumberFormat("en-US");
const isoOf = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");

const audience = (topic: string) => {
  const subscribers = subscribersOf(topic);
  return {
    recipients: subscribers,
    suppressed: suppressedOn(TOPICS.find((t) => t.name === topic)?.subscribers ?? 0),
    gets: Math.round(subscribers * 0.785),
  };
};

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
  rates?: [number, number, number, number];
  recipients?: number;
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
    recipients: 12_650,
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
    recipients: 4_020,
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
    recipients: 9_105,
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
    recipients: 15_448,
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
    recipients: 9_212,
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
    recipients: 15_120,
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
    recipients: 14_980,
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
    recipients: 12_410,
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
    recipients: 3_880,
    template: "event-invite",
  },
];

function fromSeed(s: Seed): MockNewsletter {
  const template = findTemplate(s.template ?? "product-update");
  const from = blocksFor(template, s.drafted_by);
  const sized = audience(s.topic);
  const recipients = s.recipients ?? sized.recipients;
  const rates = s.rates;
  return {
    id: s.id,
    name: s.name,
    subject: s.subject,
    status: s.status,
    topic: s.topic,
    recipients,
    drafted_by: s.drafted_by,
    ...(s.edited_by ? { edited_by: s.edited_by } : {}),
    ...(s.approved_by ? { approved_by: s.approved_by } : {}),
    ...(s.send_at ? { send_at: s.send_at } : {}),
    ...(rates
      ? {
          delivered_rate: rates[0],
          opened_rate: rates[1],
          clicked_rate: rates[2],
          unsubscribed_rate: rates[3],
        }
      : {}),
    created_at: s.created,
    preview_text: s.subject ? `${s.name}, in two minutes.` : "",
    from: "news@example.net",
    from_status: "verified",
    template: { id: template.id, name: template.name },
    segment: "Active in 90 days",
    suppressed: sized.suppressed,
    gets: s.status === "sent" ? recipients : sized.gets,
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
  recipients: 15_541,
  drafted_by: AGENT,
  edited_by: ME,
  created_at: "2026-11-28T09:12:00Z",
  preview_text: "Three changes and a faster way to import lists.",
  from: "news@example.net",
  from_status: "verified",
  template: { id: "product-update", name: "Product update" },
  segment: "Active in 90 days",
  suppressed: 214,
  gets: 12_203,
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

const detail = (n: MockNewsletter): NewsletterDetail => {
  const { unsubscribed_rate: _u, plain_chars: _p, size_kb: _s, content: _c, ...rest } = n;
  return structuredClone(rest);
};

const time = (n: MockNewsletter) => Date.parse(n.send_at ?? n.created_at);

function ordered(list: MockNewsletter[]) {
  const unsent = list
    .filter((n) => n.status !== "sent")
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at));
  const sent = list.filter((n) => n.status === "sent").sort((a, b) => time(b) - time(a));
  return [...unsent, ...sent];
}

function weighted(list: MockNewsletter[]): NewsletterRates {
  const total = list.reduce((sum, n) => sum + n.recipients, 0) || 1;
  const avg = (pick: (n: MockNewsletter) => number | undefined) =>
    list.reduce((sum, n) => sum + (pick(n) ?? 0) * n.recipients, 0) / total;
  return {
    delivered_rate: avg((n) => n.delivered_rate),
    opened_rate: avg((n) => n.opened_rate),
    clicked_rate: avg((n) => n.clicked_rate),
    unsubscribed_rate: avg((n) => n.unsubscribed_rate),
  };
}

const unsubscribedOf = (n: MockNewsletter) =>
  Math.round(n.recipients * (n.delivered_rate ?? 1) * (n.unsubscribed_rate ?? 0));

export function listNewsletters(
  now: Date,
  status?: NewsletterStatus,
  empty = false,
): NewsletterList {
  const all = empty ? [] : NEWSLETTERS;
  const t = now.getTime();
  const sentIn = (from: number, to: number) =>
    all.filter((n) => n.status === "sent" && time(n) > from && time(n) <= to);
  const recent = sentIn(t - 30 * DAY, t);
  const before = sentIn(t - 60 * DAY, t - 30 * DAY);
  const rates = weighted(recent);
  const by = (s: NewsletterStatus) => all.filter((n) => n.status === s).length;
  return {
    data: ordered(all.filter((n) => !status || n.status === status)).map((n) => {
      const { blocks: _b, ...rest } = detail(n);
      const {
        preview_text: _p,
        from: _f,
        from_status: _fs,
        template: _t,
        segment: _sg,
        suppressed: _su,
        gets: _g,
        fallbacks: _fb,
        drafted_from: _df,
        review: _r,
        last_test: _l,
        ip_pool: _ip,
        version: _v,
        updated_at: _ua,
        ...item
      } = rest;
      return item;
    }),
    counts: {
      all: all.length,
      draft: by("draft"),
      in_review: by("in_review"),
      scheduled: by("scheduled"),
      sent: by("sent"),
    },
    totals: {
      ...rates,
      sent: recent.reduce((sum, n) => sum + n.recipients, 0),
      newsletters: recent.length,
      unsubscribed: recent.reduce((sum, n) => sum + unsubscribedOf(n), 0),
      previous: before.length > 0 ? weighted(before) : rates,
    },
  };
}

export const getNewsletter = (id: string) => detail(find(id));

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

function checkGroups(n: MockNewsletter): NewsletterCheckGroup[] {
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

  const empty = Math.round(n.gets * 0.1567);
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
        ok("suppressed", "Suppressed addresses left out", count.format(n.suppressed)),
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

export function getNewsletterChecks(id: string): NewsletterChecks {
  const n = find(id);
  return { version: n.version, checked_at: n.updated_at, groups: checkGroups(n) };
}

const editable = (n: MockNewsletter) => {
  if (n.status === "scheduled" || n.status === "sent") {
    throw new ApiError(409, `${n.name} is ${n.status} and cannot change.`);
  }
};

export function updateNewsletter(id: string, update: NewsletterUpdate, now: Date) {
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
  return detail(n);
}

export const approvedContent = (id: string) => find(id).content;

export function approveNewsletter(id: string, approval: NewsletterApproval, now: Date) {
  const n = find(id);
  if (n.status !== "in_review") {
    throw new ApiError(409, "Only a newsletter in review can be approved.");
  }
  const failed = checkGroups(n)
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
    if (!(Date.parse(approval.send_at) > t)) {
      throw new ApiError(400, "send_at must be in the future.");
    }
    n.status = "scheduled";
    n.send_at = approval.send_at;
  } else {
    n.status = "sent";
    n.send_at = isoOf(t);
    n.recipients = n.gets;
    n.delivered_rate = 0.996;
    n.opened_rate = 0.47;
    n.clicked_rate = 0.068;
    n.unsubscribed_rate = 0.002;
  }
  n.updated_at = isoOf(t);
  return detail(n);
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

const SHAPE = [
  120, 104, 68, 48, 36, 32, 34, 38, 30, 24, 20, 16, 14, 12, 10, 9, 10, 14, 18, 20, 16, 12, 9, 7,
];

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

const PROVIDERS = [
  { id: "gmail", label: "Gmail", weight: 6920, d: 0.999, o: 1.059, c: 1.097, spam: 0.0001 },
  { id: "yahoo", label: "Yahoo", weight: 1960, d: 0.996, o: 0.9, c: 0.9, spam: 0.0003 },
  { id: "outlook", label: "Outlook.com", weight: 2110, d: 0.994, o: 0.841, c: 0.778, spam: 0.0005 },
  {
    id: "microsoft_365",
    label: "Microsoft 365",
    weight: 1840,
    d: 0.992,
    o: 0.912,
    c: 1.167,
    spam: 0,
  },
  { id: "other", label: "Other", weight: 1398, d: 0.99, o: 0.85, c: 0.8, spam: 0.0002 },
  { id: "icloud", label: "Apple iCloud", weight: 1220, d: 1, o: 1.246, c: 0.847, spam: 0 },
];

function reportRates(n: MockNewsletter): NewsletterReportRates {
  const delivered = Math.round(n.recipients * (n.delivered_rate ?? 0));
  return {
    delivered_rate: n.delivered_rate ?? 0,
    opened_rate: n.opened_rate ?? 0,
    clicked_rate: n.clicked_rate ?? 0,
    bounced_rate: n.recipients ? (n.recipients - delivered) / n.recipients : 0,
    unsubscribed_rate: n.unsubscribed_rate ?? 0,
  };
}

export function getNewsletterReport(id: string): NewsletterReport {
  const n = find(id);
  if (n.status !== "sent" || !n.send_at) {
    throw new ApiError(409, `${n.name} has not been sent yet.`);
  }
  const rates = reportRates(n);
  const delivered = Math.round(n.recipients * rates.delivered_rate);
  const opened = Math.round(delivered * rates.opened_rate);
  const clicked = Math.round(delivered * rates.clicked_rate);
  const earlier = NEWSLETTERS.filter((x) => x.status === "sent" && time(x) < time(n))
    .sort((a, b) => time(b) - time(a))
    .slice(0, 10)
    .map(reportRates);
  const mean = (pick: (r: NewsletterReportRates) => number) =>
    earlier.length ? earlier.reduce((sum, r) => sum + pick(r), 0) / earlier.length : pick(rates);
  const start = Date.parse(n.send_at);
  const opens = apportion(opened, SHAPE);
  const clicks = apportion(clicked, SHAPE);
  const urls = LINKS[n.topic] ?? LINKS["Product updates"] ?? [];
  const linkClicks = apportion(clicked, [612, 301, 148, 51]);
  const sentBy = apportion(
    n.recipients,
    PROVIDERS.map((p) => p.weight),
  );
  return {
    ...rates,
    sent: n.recipients,
    delivered,
    bounced: n.recipients - delivered,
    unsubscribed: unsubscribedOf(n),
    average: {
      delivered_rate: mean((r) => r.delivered_rate),
      opened_rate: mean((r) => r.opened_rate),
      clicked_rate: mean((r) => r.clicked_rate),
      bounced_rate: mean((r) => r.bounced_rate),
      unsubscribed_rate: mean((r) => r.unsubscribed_rate),
    },
    opens_by_hour: SHAPE.map((_, h) => ({
      start: isoOf(start + h * 3_600_000),
      opened: opens[h] ?? 0,
      clicked: clicks[h] ?? 0,
    })),
    links: urls.map((url, k) => ({ url, clicks: linkClicks[k] ?? 0 })),
    providers: PROVIDERS.map((p, k) => ({
      provider: { id: p.id, label: p.label },
      sent: sentBy[k] ?? 0,
      delivered_rate: Math.min(1, p.d),
      opened_rate: Math.min(1, rates.opened_rate * p.o),
      clicked_rate: Math.min(1, rates.clicked_rate * p.c),
      spam_rate: p.spam,
    })).sort((a, b) => b.sent - a.sent),
  };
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

export function createNewsletter(request: NewsletterRequest, now: Date): NewsletterDetail {
  const template = findTemplate(request.template);
  if (!isTopic(request.topic)) {
    throw new ApiError(400, `No topic ${request.topic}.`);
  }
  const prompt = request.prompt?.trim();
  const by: Author = prompt ? AGENT : ME;
  const at = isoOf(now.getTime());
  const sized = audience(request.topic);
  const id = `nl_${String(NEWSLETTERS.length + 1).padStart(2, "0")}`;
  const n: MockNewsletter = {
    id,
    name: `${template.name}, ${shortDate(now)}`,
    subject: prompt ? (AGENT_SUBJECT[template.id] ?? template.name) : "",
    status: "draft",
    topic: request.topic,
    recipients: sized.recipients,
    drafted_by: by,
    created_at: at,
    preview_text: prompt ? prompt.slice(0, 90) : "",
    from: "news@example.net",
    from_status: "verified",
    template: { id: template.id, name: template.name },
    segment: "Active in 90 days",
    suppressed: sized.suppressed,
    gets: sized.gets,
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
  return detail(n);
}

export function sentNewsletters() {
  return NEWSLETTERS.filter((n) => n.status === "sent" && n.send_at)
    .map((n) => ({
      id: n.id,
      name: n.name,
      topic: n.topic,
      send_at: n.send_at ?? n.created_at,
      delivered_rate: n.delivered_rate ?? 1,
      opened_rate: n.opened_rate ?? 0,
      clicked_rate: n.clicked_rate ?? 0,
      unsubscribed_rate: n.unsubscribed_rate ?? 0,
    }))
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
