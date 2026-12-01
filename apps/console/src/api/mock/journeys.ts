import { ApiError } from "../errors.ts";
import type {
  Author,
  ContactReceived,
  DomainStatus,
  Journey,
  JourneyActivation,
  JourneyChange,
  JourneyCheck,
  JourneyCheckGroup,
  JourneyChecks,
  JourneyDetail,
  JourneyEdge,
  JourneyEmail,
  JourneyEnrollment,
  JourneyEnrollmentList,
  JourneyEnrollmentState,
  JourneyList,
  JourneyReport,
  JourneyRequest,
  JourneyStatus,
  JourneyStep,
  JourneyStepReport,
  JourneyTrigger,
  JourneyUpdate,
  ListJourneyEnrollmentsQuery,
  ListJourneysQuery,
  NewsletterBlock,
  Suppression,
} from "../types.ts";
import { contactsVersion, everyone, suppressedAddresses } from "./contacts.ts";
import { hashText, type NewsletterProvider, openDelay, providerOf } from "./deliveries.ts";
import { listDomains } from "./domains.ts";
import type { Log } from "./engine.ts";
import type { Person } from "./people.ts";
import { noise } from "./random.ts";
import { suppressionsVersion } from "./suppressions.ts";
import { isTopic } from "./topics.ts";

export const AGENT = "agent";
export const ME = "Ana Souza";
export const REVIEWER = "Tiago Ferraz";

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const isoOf = (ms: number) =>
  new Date(Math.floor(ms / 1000) * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");

/** The custom events the API receives: the share of contacts that send each, and over when. */
const EVENTS: Record<string, { share: number; from: number; to: number }> = {
  "trial.started": {
    share: 0.12,
    from: Date.parse("2026-10-01T00:00:00Z"),
    to: Date.parse("2027-01-31T00:00:00Z"),
  },
  "subscription.canceled": {
    share: 0.018,
    from: Date.parse("2026-09-01T00:00:00Z"),
    to: Date.parse("2027-03-01T00:00:00Z"),
  },
};

/** When a contact sends an event, the same for every journey that reads it, or undefined. */
function eventAt(p: Person, event: string) {
  const e = EVENTS[event];
  if (!e) return undefined;
  const r = noise(hashText(`${p.id}|${event}`));
  if (r >= e.share) return undefined;
  const at = e.from + Math.floor(noise(hashText(`${p.id}|${event}|at`)) * (e.to - e.from));
  return at > Date.parse(p.created_at) ? Math.floor(at / 60_000) * 60_000 : undefined;
}

interface Graph {
  steps: JourneyStep[];
  edges: JourneyEdge[];
}

interface Rates {
  opened: number;
  clicked: number;
}

interface MockJourney {
  id: string;
  name: string;
  status: JourneyStatus;
  trigger: JourneyTrigger;
  topic: string;
  goal?: string;
  drafted_by: Author;
  edited_by?: string;
  activated_by?: string;
  activated_at?: string;
  paused_by?: string;
  paused_at?: string;
  version: number;
  live_version?: number;
  created_at: string;
  updated_at: string;
  graph: Graph;
  drafted_from?: string;
  review?: JourneyDetail["review"];
  history: JourneyChange[];
  /** The graph of each version turned on, and when, so a contact follows the one it entered. */
  activations: { version: number; at: number; graph: Graph }[];
  pauses: { from: number; to?: number }[];
  rates: Record<string, Rates>;
  goalRate?: number;
  content?: { version: number; emails: JourneyActivation["emails"] };
}

let seq = 0;
const blk = (
  kind: NewsletterBlock["kind"],
  by: Author,
  fields: Omit<NewsletterBlock, "id" | "kind" | "by"> = {},
): NewsletterBlock => {
  seq += 1;
  return { id: `jb_${String(seq).padStart(3, "0")}`, kind, by, ...fields };
};

function email(
  by: Author,
  subject: string,
  preview: string,
  from: string,
  heading: string,
  text: string,
  button?: { text: string; href: string },
): JourneyEmail {
  return {
    subject,
    preview_text: preview,
    from,
    blocks: [
      blk("logo", by),
      blk("heading", by, { text: heading }),
      blk("text", by, { text }),
      ...(button ? [blk("button", by, button)] : []),
    ],
    fallbacks: {},
  };
}

const step = (
  id: string,
  kind: JourneyStep["kind"],
  by: Author,
  at: string,
  fields: Omit<JourneyStep, "id" | "kind" | "by" | "updated_at"> = {},
): JourneyStep => ({ id, kind, by, updated_at: at, ...fields });

const edge = (from: string, to: string, path?: "yes" | "no"): JourneyEdge =>
  path ? { from, to, path } : { from, to };

function trialGraph(firstWait: number): Graph {
  const at = "2026-10-03T11:20:00Z";
  return {
    steps: [
      step("stp_01", "email", AGENT, at, {
        email: email(
          AGENT,
          "Welcome to Acme, {first_name}",
          "Your trial is ready. Here is where to start.",
          "hello@example.net",
          "Welcome to Acme",
          "Hi {first_name}, your trial is ready. Import a list and send your first campaign today.",
          { text: "Import a list", href: "https://example.net/import" },
        ),
      }),
      step("stp_02", "wait", ME, firstWait === 48 ? "2026-11-12T14:40:00Z" : at, {
        wait_hours: firstWait,
      }),
      step("stp_03", "condition", AGENT, at, {
        condition: { kind: "event", event: "campaign.sent" },
      }),
      step("stp_04", "exit", AGENT, at, { exit_label: "Sent a campaign" }),
      step("stp_05", "email", AGENT, at, {
        email: email(
          AGENT,
          "Your first campaign in five minutes",
          "Three steps, and a template to start from.",
          "hello@example.net",
          "Your first campaign in five minutes",
          "Pick a template, choose a topic and send a test to yourself. The checks tell you what to fix first.",
          { text: "Start a campaign", href: "https://example.net/new" },
        ),
      }),
      step("stp_06", "wait", AGENT, at, { wait_hours: 96 }),
      step("stp_07", "email", ME, "2026-11-12T14:52:00Z", {
        email: email(
          ME,
          "What teams send in their first week",
          "Five sends from teams like yours.",
          "hello@example.net",
          "What teams send in their first week",
          "A welcome email, a product update and a short survey: what five teams sent in their first week.",
        ),
      }),
      step("stp_08", "exit", AGENT, at, { exit_label: "Finished the series" }),
    ],
    edges: [
      edge("trigger", "stp_01"),
      edge("stp_01", "stp_02"),
      edge("stp_02", "stp_03"),
      edge("stp_03", "stp_04", "yes"),
      edge("stp_03", "stp_05", "no"),
      edge("stp_05", "stp_06"),
      edge("stp_06", "stp_07"),
      edge("stp_07", "stp_08"),
    ],
  };
}

function renewalGraph(): Graph {
  const at = "2026-09-12T10:05:00Z";
  return {
    steps: [
      step("stp_01", "email", ME, at, {
        email: email(
          ME,
          "Your plan renews in 7 days",
          "Nothing to do if you want to keep it.",
          "hello@example.net",
          "Your plan renews in 7 days",
          "Hi {first_name}, your annual plan renews in 7 days. Nothing to do if you want to keep it.",
          { text: "Review your plan", href: "https://example.net/billing" },
        ),
      }),
      step("stp_02", "wait", ME, at, { wait_hours: 120 }),
      step("stp_03", "condition", ME, at, { condition: { kind: "opened", step_id: "stp_01" } }),
      step("stp_04", "exit", ME, at, { exit_label: "Read the reminder" }),
      step("stp_05", "email", ME, at, {
        email: email(
          ME,
          "Your plan renews in 2 days",
          "The last reminder before the renewal.",
          "hello@example.net",
          "Your plan renews in 2 days",
          "Hi {first_name}, this is the last reminder before your annual plan renews.",
          { text: "Review your plan", href: "https://example.net/billing" },
        ),
      }),
      step("stp_06", "exit", ME, at, { exit_label: "Reminded twice" }),
    ],
    edges: [
      edge("trigger", "stp_01"),
      edge("stp_01", "stp_02"),
      edge("stp_02", "stp_03"),
      edge("stp_03", "stp_04", "yes"),
      edge("stp_03", "stp_05", "no"),
      edge("stp_05", "stp_06"),
    ],
  };
}

function winBackGraph(by: Author, at: string): Graph {
  return {
    steps: [
      step("stp_01", "email", by, at, {
        email: email(
          by,
          "We kept your lists, {first_name}",
          "Your contacts and templates are still here.",
          "hello@example.net",
          "We kept your lists",
          "Hi {first_name}, your contacts, topics and templates are still here if you come back.",
          { text: "Sign in", href: "https://example.net/login" },
        ),
      }),
      step("stp_02", "wait", by, at, { wait_hours: 72 }),
      step("stp_03", "condition", by, at, { condition: { kind: "opened", step_id: "stp_01" } }),
      step("stp_04", "email", by, at, {
        email: email(
          by,
          "30% off for three months if you come back",
          "The offer ends with the month.",
          "hello@example.net",
          "30% off for three months",
          "Come back before the end of the month and pay 30% less for three months.",
          { text: "Restart my plan", href: "https://example.net/pricing" },
        ),
      }),
      step("stp_05", "exit", by, at, { exit_label: "Got the offer" }),
    ],
    edges: [
      edge("trigger", "stp_01"),
      edge("stp_01", "stp_02"),
      edge("stp_02", "stp_03"),
      edge("stp_03", "stp_04", "yes"),
      edge("stp_04", "stp_05"),
    ],
  };
}

function eventGraph(at: string): Graph {
  return {
    steps: [
      step("stp_01", "email", ME, at, {
        email: email(
          ME,
          "Thanks for joining, here is the recording",
          "The slides and the recording of the webinar.",
          "events@example.org",
          "Thanks for joining",
          "Hi {first_name}, here are the recording and the slides of the webinar.",
          { text: "Watch the recording", href: "https://example.org/events/recordings" },
        ),
      }),
      step("stp_02", "wait", ME, at, { wait_hours: 48 }),
      step("stp_03", "email", AGENT, "2026-11-29T16:12:00Z", {
        email: {
          ...email(
            AGENT,
            "",
            "",
            "events@example.org",
            "Your questions, answered",
            "Three questions from the webinar that we did not have time for, with the answers.",
          ),
        },
      }),
      step("stp_04", "exit", ME, at, { exit_label: "Followed up" }),
    ],
    edges: [
      edge("trigger", "stp_01"),
      edge("stp_01", "stp_02"),
      edge("stp_02", "stp_03"),
      edge("stp_03", "stp_04"),
    ],
  };
}

function initial(): MockJourney[] {
  seq = 0;
  const trialV1 = trialGraph(72);
  const trialV3 = trialGraph(48);
  const renewal = renewalGraph();
  const winBackAt = "2026-11-30T13:58:00Z";
  return [
    {
      id: "jrn_01",
      name: "Trial onboarding",
      status: "live",
      trigger: { kind: "event", event: "trial.started" },
      topic: "Tips",
      goal: "campaign.sent",
      drafted_by: AGENT,
      edited_by: ME,
      activated_by: REVIEWER,
      activated_at: "2026-11-12T15:10:00Z",
      version: 3,
      live_version: 3,
      created_at: "2026-10-03T11:20:00Z",
      updated_at: "2026-11-12T15:10:00Z",
      graph: structuredClone(trialV3),
      drafted_from: "your request in the chat",
      review: {
        reviewer: REVIEWER,
        requested_by: ME,
        requested_at: "2026-11-12T14:55:00Z",
        state: "approved",
      },
      history: [
        {
          by: REVIEWER,
          title: "Turned on version 3",
          detail: "Contacts inside stay on version 1",
          at: "2026-11-12T15:10:00Z",
          version: 3,
        },
        {
          by: ME,
          title: "Changed the first wait",
          detail: "From 3 days to 2 days",
          at: "2026-11-12T14:40:00Z",
          version: 3,
        },
        {
          by: REVIEWER,
          title: "Turned it on",
          at: "2026-10-05T10:00:00Z",
          version: 1,
        },
        {
          by: AGENT,
          title: "Built the journey",
          detail: "From your request in the chat, 8 steps",
          at: "2026-10-03T11:20:00Z",
          version: 1,
        },
      ],
      activations: [
        { version: 1, at: Date.parse("2026-10-05T10:00:00Z"), graph: trialV1 },
        { version: 3, at: Date.parse("2026-11-12T15:10:00Z"), graph: trialV3 },
      ],
      pauses: [],
      rates: {
        stp_01: { opened: 0.62, clicked: 0.21 },
        stp_05: { opened: 0.48, clicked: 0.14 },
        stp_07: { opened: 0.41, clicked: 0.08 },
      },
      goalRate: 0.31,
    },
    {
      id: "jrn_02",
      name: "Win back",
      status: "in_review",
      trigger: { kind: "event", event: "subscription.canceled" },
      topic: "Offers",
      drafted_by: AGENT,
      version: 2,
      created_at: "2026-11-30T13:52:00Z",
      updated_at: winBackAt,
      graph: winBackGraph(AGENT, winBackAt),
      drafted_from: "your request in the chat",
      review: {
        reviewer: REVIEWER,
        requested_by: ME,
        requested_at: "2026-11-30T14:02:00Z",
        state: "waiting",
      },
      history: [
        {
          by: ME,
          title: "Asked for a review",
          at: "2026-11-30T14:02:00Z",
          version: 2,
        },
        {
          by: AGENT,
          title: "Shortened the first wait",
          detail: "From 5 days to 3 days, as asked in the chat",
          at: winBackAt,
          version: 2,
        },
        {
          by: AGENT,
          title: "Built the journey",
          detail: "From your request in the chat, 5 steps",
          at: "2026-11-30T13:52:00Z",
          version: 1,
        },
      ],
      activations: [],
      pauses: [],
      rates: {},
    },
    {
      id: "jrn_03",
      name: "Event follow-up",
      status: "draft",
      trigger: { kind: "event", event: "webinar.attended" },
      topic: "Events",
      drafted_by: ME,
      edited_by: ME,
      version: 4,
      created_at: "2026-11-27T10:15:00Z",
      updated_at: "2026-11-29T16:12:00Z",
      graph: eventGraph("2026-11-27T10:15:00Z"),
      history: [
        {
          by: AGENT,
          title: "Wrote the second email",
          detail: "Asked by Ana Souza",
          at: "2026-11-29T16:12:00Z",
          version: 4,
        },
        {
          by: ME,
          title: "Started the journey",
          at: "2026-11-27T10:15:00Z",
          version: 1,
        },
      ],
      activations: [],
      pauses: [],
      rates: {},
    },
    {
      id: "jrn_04",
      name: "Renewal reminders",
      status: "paused",
      trigger: { kind: "date", attribute: "renews_on", offset_days: -7 },
      topic: "Product updates",
      drafted_by: ME,
      activated_by: ME,
      activated_at: "2026-09-15T09:00:00Z",
      paused_by: REVIEWER,
      paused_at: "2026-11-26T16:20:00Z",
      version: 1,
      live_version: 1,
      created_at: "2026-09-12T10:05:00Z",
      updated_at: "2026-11-26T16:20:00Z",
      graph: structuredClone(renewal),
      review: {
        reviewer: REVIEWER,
        requested_by: ME,
        requested_at: "2026-09-12T10:30:00Z",
        state: "approved",
      },
      history: [
        {
          by: REVIEWER,
          title: "Paused it",
          detail: "Contacts inside hold at their step",
          at: "2026-11-26T16:20:00Z",
          version: 1,
        },
        { by: ME, title: "Turned it on", at: "2026-09-15T09:00:00Z", version: 1 },
        { by: ME, title: "Built the journey", at: "2026-09-12T10:05:00Z", version: 1 },
      ],
      activations: [{ version: 1, at: Date.parse("2026-09-15T09:00:00Z"), graph: renewal }],
      pauses: [{ from: Date.parse("2026-11-26T16:20:00Z") }],
      rates: {
        stp_01: { opened: 0.58, clicked: 0.12 },
        stp_05: { opened: 0.44, clicked: 0.09 },
      },
    },
  ];
}

let JOURNEYS = initial();
let edits = 0;

export function resetJourneys() {
  JOURNEYS = initial();
  edits += 1;
}

function find(id: string) {
  const j = JOURNEYS.find((x) => x.id === id);
  if (!j) throw new ApiError(404, `No journey ${id}.`);
  return j;
}

/** The time the journey runs again at, t itself when it is not paused then. */
function activeAt(j: MockJourney, t: number) {
  for (const p of j.pauses) {
    if (t >= p.from && (p.to === undefined || t < p.to)) return p.to ?? Number.POSITIVE_INFINITY;
  }
  return t;
}

const pausedAt = (j: MockJourney, t: number) => activeAt(j, t) !== t;

function versionAt(j: MockJourney, t: number) {
  let found: MockJourney["activations"][number] | undefined;
  for (const a of j.activations) if (a.at <= t) found = a;
  return found;
}

/** The date a contact's annual plan renews, for the share of contacts on one. */
function renewsOn(p: Person, year: number) {
  if (noise(hashText(`${p.id}|annual`)) >= 0.3) return undefined;
  const day = Math.floor(noise(hashText(`${p.id}|renews`)) * 365);
  return Date.UTC(year, 0, 1) + day * DAY + 9 * HOUR;
}

/** When a contact sent the goal event, if it did. */
function goalAt(j: MockJourney, p: Person, entered: number) {
  if (!j.goal || j.goalRate === undefined) return undefined;
  const r = noise(hashText(`${p.id}|${j.id}|goal`));
  if (r >= j.goalRate) return undefined;
  return entered + 6 * HOUR + Math.floor((r / j.goalRate) * 6 * DAY);
}

function holdsTopic(p: Person, topic: string, at: number) {
  if (p.topics.includes(topic)) return true;
  const left = p.left.find((l) => l.topic === topic);
  return left !== undefined && Date.parse(left.left_at) > at;
}

/** When a contact entered the journey, or undefined. */
function entryOf(j: MockJourney, p: Person, record: Suppression | undefined, now: number) {
  if (j.activations.length === 0) return undefined;
  const first = j.activations[0]?.at ?? 0;
  let at: number | undefined;
  const t = j.trigger;
  if (t.kind === "signed_up") {
    if (t.source && p.source.name !== t.source) return undefined;
    at = Date.parse(p.created_at) + 2 * 60_000;
  } else if (t.kind === "topic_added") {
    if (t.topic && !holdsTopic(p, t.topic, Date.parse(p.created_at))) return undefined;
    at = Date.parse(p.created_at) + 60_000;
  } else if (t.kind === "date") {
    const offset = (t.offset_days ?? 0) * DAY;
    const nowYear = new Date(now).getUTCFullYear();
    for (const year of [nowYear - 1, nowYear]) {
      const day = renewsOn(p, year);
      if (day === undefined) break;
      const entry = day + offset;
      if (entry >= first && entry <= now) at = entry;
    }
  } else {
    at = eventAt(p, t.event ?? "");
  }
  if (at === undefined || at < first || at > now) return undefined;
  if (pausedAt(j, at)) return undefined;
  if (!holdsTopic(p, j.topic, at)) return undefined;
  if (record && Date.parse(record.occurred_at) <= at) return undefined;
  return at;
}

interface EmailVisit {
  accepted: number;
  delivered: number;
  opened_at?: number;
  clicked_at?: number;
  provider: NewsletterProvider;
}

interface Visit {
  step: JourneyStep;
  at: number;
  mail?: EmailVisit;
  path?: "yes" | "no";
}

interface Walk {
  person: Person;
  entered: number;
  version: number;
  visits: Visit[];
  state: JourneyEnrollmentState;
  step_id: string;
  next_at?: number;
  finished_at?: number;
}

const next = (g: Graph, from: string, path?: "yes" | "no") =>
  g.edges.find((e) => e.from === from && (path === undefined || e.path === path))?.to;

function deliver(j: MockJourney, s: JourneyStep, p: Person, t: number, now: number): EmailVisit {
  const r = (salt: number) => noise(hashText(`${p.id}|${j.id}|${s.id}|${salt}`));
  const provider = providerOf(p.email);
  const accepted = t + Math.floor(r(1) * 90_000);
  const delivered = accepted + 1_000 + Math.floor(r(2) * 9_000);
  const rates = j.rates[s.id] ?? { opened: 0.45, clicked: 0.08 };
  const opens = Math.min(1, rates.opened * provider.o);
  const clicks = Math.min(opens, rates.clicked * provider.c);
  const roll = r(0);
  const mail: EmailVisit = { accepted, delivered, provider };
  if (roll >= opens) return mail;
  const opened = delivered + openDelay(r(3), r(4));
  if (opened > now) return mail;
  mail.opened_at = opened;
  if (roll < clicks) {
    const clicked = opened + 20_000 + Math.floor(r(5) * 600_000);
    if (clicked <= now) mail.clicked_at = clicked;
  }
  return mail;
}

function leaveAt(j: MockJourney, p: Person, record: Suppression | undefined, entered: number) {
  const left = p.left.find((l) => l.topic === j.topic);
  const times = [
    left ? Date.parse(left.left_at) : undefined,
    record ? Date.parse(record.occurred_at) : undefined,
  ].filter((t): t is number => t !== undefined && t > entered);
  return times.length ? Math.min(...times) : Number.POSITIVE_INFINITY;
}

function walk(
  j: MockJourney,
  p: Person,
  entered: number,
  record: Suppression | undefined,
  now: number,
): Walk {
  const active = versionAt(j, entered);
  const g = active?.graph ?? j.graph;
  const out: Walk = {
    person: p,
    entered,
    version: active?.version ?? j.version,
    visits: [],
    state: "in_progress",
    step_id: next(g, "trigger") ?? "",
  };
  const leave = leaveAt(j, p, record, entered);
  const goal = goalAt(j, p, entered);
  let t = entered;
  let id = out.step_id;
  for (let guard = 0; guard < 60 && id; guard += 1) {
    const s = g.steps.find((x) => x.id === id);
    if (!s) break;
    out.step_id = id;
    const runAt = activeAt(j, t);
    if (runAt > now) {
      const later = j.pauses.some((pause) => pause.to === undefined && t >= pause.from);
      if (!later && runAt !== Number.POSITIVE_INFINITY) out.next_at = runAt;
      return out;
    }
    t = runAt;
    if (leave <= t) {
      out.state = "exited";
      out.finished_at = leave;
      return out;
    }
    if (s.kind === "email") {
      out.visits.push({ step: s, at: t, mail: deliver(j, s, p, t, now) });
      id = next(g, id) ?? "";
      continue;
    }
    if (s.kind === "wait") {
      out.visits.push({ step: s, at: t });
      const end = t + (s.wait_hours ?? 0) * HOUR;
      if (leave <= Math.min(end, now)) {
        out.state = "exited";
        out.finished_at = leave;
        return out;
      }
      if (end > now) {
        if (!pausedAt(j, now)) out.next_at = activeAt(j, end);
        return out;
      }
      t = end;
      id = next(g, id) ?? "";
      continue;
    }
    if (s.kind === "condition") {
      const c = s.condition;
      const earlier = out.visits.find((v) => v.step.id === c?.step_id)?.mail;
      const yes =
        c?.kind === "opened"
          ? earlier?.opened_at !== undefined && earlier.opened_at <= t
          : c?.kind === "clicked"
            ? earlier?.clicked_at !== undefined && earlier.clicked_at <= t
            : c?.kind === "event"
              ? goal !== undefined && goal <= t
              : noise(hashText(`${p.id}|${c?.attribute}`)) < 0.5;
      const path = yes ? "yes" : "no";
      out.visits.push({ step: s, at: t, path });
      id = next(g, id, path) ?? "";
      continue;
    }
    out.visits.push({ step: s, at: t });
    out.state = "completed";
    out.finished_at = t;
    return out;
  }
  out.state = "completed";
  out.finished_at = t;
  return out;
}

const tallies = new Map<string, Walk[]>();

/** Every contact that entered the journey and how far it went, as of now. */
function tally(log: Log, j: MockJourney): Walk[] {
  const key = `${log.now}|${contactsVersion()}|${suppressionsVersion()}|${edits}|${j.id}`;
  const found = tallies.get(key);
  if (found) return found;
  if (tallies.size > 32) tallies.clear();
  const now = log.now * 1000;
  const suppressed = suppressedAddresses(log);
  const rows: Walk[] = [];
  for (const p of everyone()) {
    const record = suppressed.get(p.email);
    const entered = entryOf(j, p, record, now);
    if (entered === undefined) continue;
    rows.push(walk(j, p, entered, record, now));
  }
  rows.sort((a, b) => b.entered - a.entered || a.person.id.localeCompare(b.person.id));
  tallies.set(key, rows);
  return rows;
}

const emailSteps = (g: Graph) => g.steps.filter((s) => s.kind === "email");

function domainStatus(now: Date) {
  const map = new Map<string, DomainStatus>();
  for (const d of listDomains(now).data) map.set(d.name, d.status);
  return map;
}

const domainOf = (address: string) => address.split("@")[1] ?? "";

function weekly(j: MockJourney, now: number) {
  const t = j.trigger;
  let count = 0;
  for (const p of everyone()) {
    if (!p.topics.includes(j.topic)) continue;
    if (t.kind === "event") {
      const at = eventAt(p, t.event ?? "");
      if (at !== undefined && at <= now && at > now - 28 * DAY) count += 1;
      continue;
    }
    if (t.kind === "date") {
      const offset = (t.offset_days ?? 0) * DAY;
      const day = renewsOn(p, new Date(now).getUTCFullYear());
      if (day !== undefined && day + offset <= now && day + offset > now - 28 * DAY) count += 1;
      continue;
    }
    if (t.kind === "signed_up" && t.source && p.source.name !== t.source) continue;
    const created = Date.parse(p.created_at);
    if (created > now - 28 * DAY && created <= now) count += 1;
  }
  return Math.round(count / 4);
}

function entersNow(log: Log, j: MockJourney, now: number) {
  const t = j.trigger;
  if (t.kind !== "topic_added" && t.kind !== "date") return 0;
  const suppressed = suppressedAddresses(log);
  let count = 0;
  for (const p of everyone()) {
    if (!p.topics.includes(j.topic) || suppressed.has(p.email)) continue;
    if (t.kind === "topic_added") {
      if (!t.topic || p.topics.includes(t.topic)) count += 1;
      continue;
    }
    const day = renewsOn(p, new Date(now).getUTCFullYear());
    const entry = day === undefined ? undefined : day + (t.offset_days ?? 0) * DAY;
    if (
      entry !== undefined &&
      new Date(entry).toISOString().slice(0, 10) === isoOf(now).slice(0, 10)
    )
      count += 1;
  }
  return count;
}

function summary(log: Log, j: MockJourney) {
  const rows = tally(log, j);
  let inJourney = 0;
  let sent = 0;
  let reached = 0;
  let clicked = 0;
  let converted = 0;
  const now = log.now * 1000;
  for (const w of rows) {
    if (w.state === "in_progress") inJourney += 1;
    const mails = w.visits.filter((v) => v.mail);
    sent += mails.length;
    if (mails.length) reached += 1;
    if (mails.some((v) => v.mail?.clicked_at !== undefined)) clicked += 1;
    const goal = goalAt(j, w.person, w.entered);
    if (goal !== undefined && goal <= now) converted += 1;
  }
  return { rows, inJourney, sent, reached, clicked, converted };
}

function pathProblems(g: Graph) {
  const problems: { step: JourneyStep; path?: "yes" | "no" }[] = [];
  for (const s of g.steps) {
    if (s.kind === "exit") continue;
    if (s.kind === "condition") {
      for (const path of ["yes", "no"] as const)
        if (!next(g, s.id, path)) problems.push({ step: s, path });
      continue;
    }
    if (!next(g, s.id)) problems.push({ step: s });
  }
  return problems;
}

function loops(g: Graph) {
  const seen = new Set<string>();
  const stack = new Set<string>();
  const found: string[] = [];
  const visit = (id: string) => {
    if (stack.has(id)) {
      found.push(id);
      return;
    }
    if (seen.has(id)) return;
    seen.add(id);
    stack.add(id);
    for (const e of g.edges.filter((x) => x.from === id)) visit(e.to);
    stack.delete(id);
  };
  visit("trigger");
  return found;
}

/** "Email 2" and the like: the place of a step among the steps of its kind. */
export function stepLabel(g: Pick<Graph, "steps">, s: JourneyStep) {
  const same = g.steps.filter((x) => x.kind === s.kind);
  const word = { email: "Email", wait: "Wait", condition: "Condition", exit: "Exit" }[s.kind];
  return `${word} ${same.indexOf(s) + 1}`;
}

const count = new Intl.NumberFormat("en-US");

/** A condition as its node asks it, "Opened email 1?"; any other step by its place. */
function conditionTitle(g: Graph, s: JourneyStep) {
  const c = s.condition;
  if (s.kind !== "condition" || !c) return stepLabel(g, s);
  const target = g.steps.find((x) => x.id === c.step_id);
  const label = target ? stepLabel(g, target).toLowerCase() : "an email";
  if (c.kind === "opened") return `Opened ${label}?`;
  if (c.kind === "clicked") return `Clicked ${label}?`;
  if (c.kind === "event") return `Sent ${c.event}?`;
  return `${c.attribute}?`;
}

function checkGroups(log: Log, j: MockJourney, now: Date): JourneyCheckGroup[] {
  const g = j.graph;
  const emails = emailSteps(g);
  const ok = (id: string, title: string, value: string, detail?: string): JourneyCheck => ({
    id,
    status: "ok",
    title,
    value,
    ...(detail ? { detail } : {}),
  });
  const t = j.trigger;
  const perWeek = weekly(j, now.getTime());
  const triggerChecks: JourneyCheck[] = [];
  if (!isTopic(j.topic)) {
    triggerChecks.push({
      id: "topic",
      status: "fail",
      title: `No topic ${j.topic}`,
      detail: "Pick the topic its emails belong to.",
      value: "0",
    });
  } else {
    triggerChecks.push(ok("topic", `Emails belong to ${j.topic}`, "1"));
  }
  if (perWeek === 0) {
    triggerChecks.push({
      id: "contacts",
      status: "warn",
      title:
        t.kind === "event"
          ? `No ${t.event} event in 4 weeks`
          : "No contact matched the trigger in 4 weeks",
      detail: "No contact enters until one does.",
      value: "0",
    });
  } else {
    triggerChecks.push(
      ok("contacts", "Contacts match the trigger", `${count.format(perWeek)} a week`),
    );
  }

  const paths: JourneyCheck[] = [];
  for (const problem of pathProblems(g)) {
    const label = conditionTitle(g, problem.step);
    paths.push({
      id: `exit-${problem.step.id}-${problem.path ?? "next"}`,
      status: "fail",
      title: problem.path
        ? `The ${problem.path === "yes" ? "Yes" : "No"} path of "${label}" has no exit`
        : `${label} leads nowhere`,
      detail: "Contacts on it would wait in the journey for ever.",
      value: "0",
      step_id: problem.step.id,
      action: {
        kind: "add_exit",
        label: "Add an exit",
        value: problem.path ? `${problem.step.id}:${problem.path}` : problem.step.id,
      },
    });
  }
  if (paths.length === 0) paths.push(ok("exits", "Every path ends in an exit", "0"));
  const looped = loops(g);
  if (looped.length > 0) {
    const s = g.steps.find((x) => x.id === looped[0]);
    paths.push({
      id: "loop",
      status: "fail",
      title: `${s ? stepLabel(g, s) : "A step"} leads back to itself`,
      detail: "A contact would get the same emails again and again.",
      value: String(looped.length),
      ...(s ? { step_id: s.id } : {}),
    });
  } else {
    paths.push(ok("loop", "No loop", "0"));
  }
  const back = emails.filter((s) => {
    const to = g.steps.find((x) => x.id === next(g, s.id));
    return to?.kind === "email";
  });
  if (back.length > 0) {
    const s = back[0] as JourneyStep;
    paths.push({
      id: "spacing",
      status: "warn",
      title: `${stepLabel(g, s)} is followed by an email with no wait`,
      detail: "Two emails in a minute read as one mistake.",
      value: "0 h",
      step_id: s.id,
    });
  } else if (emails.length > 1) {
    paths.push(ok("spacing", "A wait between every two emails", `${emails.length - 1}`));
  }
  for (const s of g.steps.filter((x) => x.kind === "condition")) {
    const c = s.condition;
    if (c?.kind !== "opened" && c?.kind !== "clicked") continue;
    const target = g.steps.find((x) => x.id === c.step_id);
    if (target?.kind !== "email") {
      paths.push({
        id: `condition-${s.id}`,
        status: "fail",
        title: `${stepLabel(g, s)} tests an email that is not in the journey`,
        value: "0",
        step_id: s.id,
      });
    }
  }

  const content: JourneyCheck[] = [];
  const missing = emails.filter((s) => !s.email?.subject.trim());
  for (const s of missing) {
    content.push({
      id: `subject-${s.id}`,
      status: "fail",
      title: `${stepLabel(g, s)} has no subject`,
      detail: "Write a subject before the journey is turned on.",
      value: "0",
      step_id: s.id,
    });
  }
  const long = emails.filter((s) => (s.email?.subject.length ?? 0) > 60);
  for (const s of long) {
    content.push({
      id: `subject-long-${s.id}`,
      status: "warn",
      title: `${stepLabel(g, s)} subject is cut on phones`,
      detail: "Phones show about 60 characters.",
      value: String(s.email?.subject.length ?? 0),
      step_id: s.id,
    });
  }
  const noPreview = emails.filter((s) => s.email?.subject.trim() && !s.email.preview_text);
  for (const s of noPreview) {
    content.push({
      id: `preview-${s.id}`,
      status: "warn",
      title: `${stepLabel(g, s)} has no preview text`,
      detail: "Inboxes show the first line of the body instead.",
      value: "0",
      step_id: s.id,
    });
  }
  if (missing.length === 0 && long.length === 0) {
    content.push(
      ok("subjects", "Every email has a subject that fits", `${emails.length} of ${emails.length}`),
    );
  }
  const merge = emails.filter(
    (s) =>
      (s.email?.subject.includes("{first_name}") ||
        s.email?.blocks.some((b) => b.text?.includes("{first_name}"))) &&
      !s.email?.fallbacks.first_name,
  );
  if (merge.length > 0) {
    const s = merge[0] as JourneyStep;
    content.push({
      id: "merge",
      status: "warn",
      title: `{first_name} has no fallback in ${merge.length} ${merge.length === 1 ? "email" : "emails"}`,
      detail: 'A contact without a name would read "Hi ,". Set a fallback such as "there".',
      value: String(merge.length),
      step_id: s.id,
      action: { kind: "set_fallback", label: "Set fallback", value: "first_name" },
    });
  } else {
    content.push(ok("merge", "Merge fields have a fallback", "0"));
  }

  const law: JourneyCheck[] = [
    ok(
      "unsubscribe",
      "Unsubscribe link in every email",
      `${emails.length} of ${emails.length}`,
      `Footer link and List-Unsubscribe-Post, for ${j.topic} only.`,
    ),
    ok("address", "Postal address in every footer", `${emails.length} of ${emails.length}`),
  ];

  const statuses = domainStatus(now);
  const deliverability: JourneyCheck[] = [];
  const froms = [...new Set(emails.map((s) => s.email?.from ?? ""))].filter(Boolean);
  for (const from of froms) {
    const domain = domainOf(from);
    const status = statuses.get(domain);
    if (status === "verified") {
      deliverability.push(ok(`from-${domain}`, `${domain} is verified`, "verified", from));
    } else if (status === "attention") {
      deliverability.push({
        id: `from-${domain}`,
        status: "warn",
        title: `${domain} needs attention`,
        detail: "A record that costs deliverability is missing. Mail still leaves.",
        value: "attention",
      });
    } else {
      deliverability.push({
        id: `from-${domain}`,
        status: "fail",
        title: status ? `${domain} is ${status}` : `${domain} is not on this instance`,
        detail: "Mail from it would be refused or bounce.",
        value: status ?? "missing",
      });
    }
  }
  const suppressed = suppressedAddresses(log);
  let held = 0;
  for (const p of everyone()) if (p.topics.includes(j.topic) && suppressed.has(p.email)) held += 1;
  deliverability.push(
    ok("suppressed", "Suppressed contacts never enter", count.format(held)),
    ok("spf", "SPF includes the instance", "pass", "include:_spf.mail.example.com"),
  );

  return [
    { id: "trigger", title: "Trigger", checks: triggerChecks },
    { id: "paths", title: "Paths", checks: paths },
    { id: "content", title: "Content", checks: content },
    { id: "law", title: "Law", checks: law },
    { id: "deliverability", title: "Deliverability", checks: deliverability },
  ];
}

const failedOf = (groups: JourneyCheckGroup[]) =>
  groups.flatMap((g) => g.checks).filter((c) => c.status === "fail").length;

function item(log: Log, j: MockJourney, now: Date): Journey {
  const live = j.activations.length > 0;
  const s = live ? summary(log, j) : undefined;
  const pick = <K extends keyof MockJourney>(key: K) =>
    j[key] === undefined ? {} : { [key]: j[key] };
  return {
    id: j.id,
    name: j.name,
    status: j.status,
    trigger: structuredClone(j.trigger),
    topic: j.topic,
    ...pick("goal"),
    drafted_by: j.drafted_by,
    ...pick("edited_by"),
    ...pick("activated_by"),
    ...pick("activated_at"),
    ...pick("paused_by"),
    ...pick("paused_at"),
    version: j.version,
    ...pick("live_version"),
    entered: s?.rows.length ?? 0,
    in_journey: s?.inJourney ?? 0,
    emails_sent: s?.sent ?? 0,
    ...(s && s.reached > 0 ? { clicked_rate: s.clicked / s.reached } : {}),
    ...(s && j.goal && s.rows.length > 0 ? { converted_rate: s.converted / s.rows.length } : {}),
    checks_failed: failedOf(checkGroups(log, j, now)),
    created_at: j.created_at,
    updated_at: j.updated_at,
  };
}

function detail(log: Log, j: MockJourney, now: Date): JourneyDetail {
  return {
    ...item(log, j, now),
    steps: structuredClone(j.graph.steps),
    edges: structuredClone(j.graph.edges),
    enters_now: entersNow(log, j, now.getTime()),
    enters_per_week: weekly(j, now.getTime()),
    ...(j.drafted_from ? { drafted_from: j.drafted_from } : {}),
    ...(j.review ? { review: { ...j.review } } : {}),
    history: structuredClone(j.history),
  };
}

const ORDER: Record<JourneyStatus, number> = { live: 0, paused: 1, in_review: 2, draft: 3 };

export function listJourneys(
  log: Log,
  query: ListJourneysQuery,
  now: Date,
  empty = false,
): JourneyList {
  const all = empty ? [] : JOURNEYS;
  const q = (query.q ?? "").trim().toLowerCase();
  const searched = all.filter((j) => !q || j.name.toLowerCase().includes(q));
  const by = (s: JourneyStatus) => searched.filter((j) => j.status === s).length;
  return {
    data: searched
      .filter((j) => !query.status || j.status === query.status)
      .sort((a, b) => ORDER[a.status] - ORDER[b.status] || b.updated_at.localeCompare(a.updated_at))
      .map((j) => item(log, j, now)),
    counts: {
      all: searched.length,
      draft: by("draft"),
      in_review: by("in_review"),
      live: by("live"),
      paused: by("paused"),
    },
  };
}

export const getJourney = (log: Log, id: string, now: Date) => detail(log, find(id), now);

export function getJourneyChecks(log: Log, id: string, now: Date): JourneyChecks {
  const j = find(id);
  return { version: j.version, checked_at: j.updated_at, groups: checkGroups(log, j, now) };
}

function changed(j: MockJourney, by: Author, title: string, at: string, more?: string) {
  j.history.unshift({ by, title, at, version: j.version, ...(more ? { detail: more } : {}) });
}

export function updateJourney(log: Log, id: string, update: JourneyUpdate, now: Date) {
  const j = find(id);
  if (update.version !== j.version) {
    throw new ApiError(
      409,
      `${j.name} changed since version ${update.version}; version ${j.version} is current. Open it again.`,
    );
  }
  const at = isoOf(now.getTime());
  const content =
    update.name !== undefined ||
    update.topic !== undefined ||
    update.goal !== undefined ||
    update.trigger !== undefined ||
    update.steps !== undefined ||
    update.edges !== undefined;
  if (update.topic !== undefined && !isTopic(update.topic)) {
    throw new ApiError(400, `No topic ${update.topic}.`);
  }
  if (update.steps !== undefined || update.edges !== undefined) {
    const steps = update.steps ?? j.graph.steps;
    const ids = new Set(["trigger", ...steps.map((s) => s.id)]);
    const edges = update.edges ?? j.graph.edges;
    const bad = edges.find((e) => !ids.has(e.from) || !ids.has(e.to));
    if (bad) throw new ApiError(400, `An edge names a step that is not in the journey: ${bad.to}.`);
  }
  if (content) {
    if (update.name !== undefined) j.name = update.name;
    if (update.topic !== undefined) j.topic = update.topic;
    if (update.goal !== undefined) j.goal = update.goal;
    if (update.trigger !== undefined) j.trigger = structuredClone(update.trigger);
    if (update.steps !== undefined) j.graph.steps = structuredClone(update.steps);
    if (update.edges !== undefined) j.graph.edges = structuredClone(update.edges);
    j.version += 1;
    if (j.drafted_by === AGENT && update.steps?.some((s) => s.by !== AGENT)) j.edited_by = ME;
    changed(j, ME, "Changed the journey", at, `Version ${j.version}`);
    if (j.status === "in_review" && j.review) j.review = { ...j.review, state: "waiting" };
  }
  if (update.status === "in_review") {
    j.review = { reviewer: REVIEWER, requested_by: ME, requested_at: at, state: "waiting" };
    if (j.status === "draft") j.status = "in_review";
    changed(j, ME, "Asked for a review", at);
  }
  if (update.status === "draft") {
    if (j.status === "in_review") j.status = "draft";
    if (j.review) j.review = { ...j.review, state: "changes_requested" };
    changed(j, REVIEWER, "Asked for changes", at);
  }
  j.updated_at = at;
  edits += 1;
  return detail(log, j, now);
}

export function activateJourney(
  log: Log,
  id: string,
  activation: JourneyActivation,
  now: Date,
): JourneyDetail {
  const j = find(id);
  const pending = j.live_version !== undefined && j.version > j.live_version;
  if (j.status !== "in_review" && !pending) {
    throw new ApiError(
      409,
      "Only a journey in review, or a newer version of a live one, turns on.",
    );
  }
  if (j.review?.state !== "waiting" && !pending) {
    throw new ApiError(409, "Ask for a review before the journey is turned on.");
  }
  const failed = checkGroups(log, j, now)
    .flatMap((g) => g.checks)
    .find((c) => c.status === "fail");
  if (failed) throw new ApiError(409, `A failed check blocks turning it on: ${failed.title}.`);
  if (activation.version !== j.version) {
    throw new ApiError(409, "The journey changed since you reviewed it. Review it again.");
  }
  const missing = emailSteps(j.graph).find(
    (s) => !activation.emails.some((e) => e.step_id === s.id && e.html && e.text),
  );
  if (missing) {
    throw new ApiError(409, `The rendered email of ${stepLabel(j.graph, missing)} is missing.`);
  }
  const t = now.getTime();
  const at = isoOf(t);
  const first = j.activations.length === 0;
  j.content = { version: j.version, emails: structuredClone(activation.emails) };
  j.activations.push({ version: j.version, at: t, graph: structuredClone(j.graph) });
  if (j.status === "paused") {
    const open = j.pauses.find((p) => p.to === undefined);
    if (open) open.to = t;
    delete j.paused_at;
    delete j.paused_by;
  }
  j.status = "live";
  j.live_version = j.version;
  j.activated_by = j.review?.reviewer ?? REVIEWER;
  j.activated_at = at;
  if (j.review) j.review = { ...j.review, state: "approved" };
  j.updated_at = at;
  changed(
    j,
    j.activated_by,
    first ? "Turned it on" : `Turned on version ${j.version}`,
    at,
    first
      ? activation.include_existing
        ? "The topic's subscribers entered at once"
        : undefined
      : "Contacts inside stay on their version",
  );
  edits += 1;
  return detail(log, j, now);
}

export const activatedContent = (id: string) => find(id).content;

export function pauseJourney(log: Log, id: string, now: Date) {
  const j = find(id);
  if (j.status !== "live") throw new ApiError(409, `${j.name} is not live.`);
  const t = now.getTime();
  j.pauses.push({ from: t });
  j.status = "paused";
  j.paused_by = ME;
  j.paused_at = isoOf(t);
  j.updated_at = isoOf(t);
  changed(j, ME, "Paused it", isoOf(t), "Contacts inside hold at their step");
  edits += 1;
  return detail(log, j, now);
}

export function resumeJourney(log: Log, id: string, now: Date) {
  const j = find(id);
  if (j.status !== "paused") throw new ApiError(409, `${j.name} is not paused.`);
  const t = now.getTime();
  const open = j.pauses.find((p) => p.to === undefined);
  if (open) open.to = t;
  j.status = "live";
  delete j.paused_at;
  delete j.paused_by;
  j.updated_at = isoOf(t);
  changed(j, ME, "Resumed it", isoOf(t));
  edits += 1;
  return detail(log, j, now);
}

export function getJourneyReport(log: Log, id: string): JourneyReport {
  const j = find(id);
  if (j.activations.length === 0) throw new ApiError(409, `${j.name} has never been turned on.`);
  const rows = tally(log, j);
  const now = log.now * 1000;
  const g = j.activations[j.activations.length - 1]?.graph ?? j.graph;
  const steps = new Map<string, JourneyStepReport>();
  for (const s of g.steps) {
    steps.set(s.id, {
      step_id: s.id,
      kind: s.kind,
      reached: 0,
      here_now: 0,
      left: 0,
      ...(s.kind === "email" ? { sent: 0, delivered: 0, opened: 0, clicked: 0 } : {}),
      ...(s.kind === "condition" ? { yes: 0, no: 0 } : {}),
    });
  }
  let inProgress = 0;
  let completed = 0;
  let exited = 0;
  let converted = 0;
  for (const w of rows) {
    if (w.state === "in_progress") inProgress += 1;
    else if (w.state === "completed") completed += 1;
    else exited += 1;
    const goal = goalAt(j, w.person, w.entered);
    if (goal !== undefined && goal <= now) converted += 1;
    const reachedHere = new Set(w.visits.map((v) => v.step.id));
    reachedHere.add(w.step_id);
    for (const sid of reachedHere) {
      const r = steps.get(sid);
      if (r) r.reached += 1;
    }
    for (const v of w.visits) {
      const r = steps.get(v.step.id);
      if (!r) continue;
      if (v.mail) {
        r.sent = (r.sent ?? 0) + 1;
        r.delivered = (r.delivered ?? 0) + 1;
        if (v.mail.opened_at !== undefined) r.opened = (r.opened ?? 0) + 1;
        if (v.mail.clicked_at !== undefined) r.clicked = (r.clicked ?? 0) + 1;
      }
      if (v.path === "yes") r.yes = (r.yes ?? 0) + 1;
      if (v.path === "no") r.no = (r.no ?? 0) + 1;
    }
    const at = steps.get(w.step_id);
    if (at && w.state === "in_progress") at.here_now += 1;
    if (at && w.state === "exited") at.left += 1;
  }
  const today = Math.floor(now / DAY) * DAY;
  const days = Array.from({ length: 14 }, (_, k) => today - (13 - k) * DAY);
  return {
    version: j.live_version ?? j.version,
    entered: rows.length,
    in_progress: inProgress,
    completed,
    exited,
    ...(j.goal ? { converted } : {}),
    steps: [...steps.values()],
    entries_by_day: days.map((d) => ({
      day: isoOf(d).slice(0, 10),
      entered: rows.filter((w) => w.entered >= d && w.entered < d + DAY).length,
    })),
  };
}

export function listJourneyEnrollments(
  log: Log,
  id: string,
  query: ListJourneyEnrollmentsQuery,
): JourneyEnrollmentList {
  const j = find(id);
  const limit = query.limit ?? 25;
  if (limit < 1 || limit > 100) throw new ApiError(400, "limit must be between 1 and 100");
  const q = (query.q ?? "").trim().toLowerCase();
  const rows = j.activations.length ? tally(log, j) : [];
  const searched = rows.filter(
    (w) => !q || w.person.email.includes(q) || w.person.name?.toLowerCase().includes(q),
  );
  const atStep = query.step ? searched.filter((w) => w.step_id === query.step) : searched;
  const counts = { all: atStep.length, in_progress: 0, completed: 0, exited: 0 };
  for (const w of atStep) counts[w.state] += 1;
  const matched = query.state ? atStep.filter((w) => w.state === query.state) : atStep;
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const has_more = offset + limit < matched.length;
  return {
    data: matched.slice(offset, offset + limit).map(
      (w): JourneyEnrollment => ({
        contact_id: w.person.id,
        email: w.person.email,
        ...(w.person.name ? { name: w.person.name } : {}),
        state: w.state,
        step_id: w.step_id,
        entered_at: isoOf(w.entered),
        ...(w.next_at !== undefined ? { next_at: isoOf(w.next_at) } : {}),
        ...(w.finished_at !== undefined ? { finished_at: isoOf(w.finished_at) } : {}),
        version: w.version,
      }),
    ),
    total: matched.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
    counts,
  };
}

/** One email of a journey to one contact, as Messages and the contact read it. */
export interface JourneyMail {
  id: string;
  journey: { id: string; name: string; topic: string };
  step: JourneyStep;
  person: Person;
  mail: EmailVisit;
  at: number;
}

const num = (id: string) => id.replace(/\D/g, "");

/** The message id of a journey email, as Messages lists it. */
export const journeyMessageId = (journeyId: string, stepId: string, contactId: string) =>
  `msg_JN${num(journeyId)}S${num(stepId)}X${Number(num(contactId)).toString(36).toUpperCase()}`;

/** Every email a journey sent, the newest first. */
export function journeyMails(log: Log, id: string): JourneyMail[] {
  const j = find(id);
  if (j.activations.length === 0) return [];
  const out: JourneyMail[] = [];
  for (const w of tally(log, j)) {
    for (const v of w.visits) {
      if (!v.mail) continue;
      out.push({
        id: journeyMessageId(j.id, v.step.id, w.person.id),
        journey: { id: j.id, name: j.name, topic: j.topic },
        step: v.step,
        person: w.person,
        mail: v.mail,
        at: v.at,
      });
    }
  }
  return out.sort((a, b) => b.mail.accepted - a.mail.accepted || b.id.localeCompare(a.id));
}

export const journeyIds = () => JOURNEYS.filter((j) => j.activations.length > 0).map((j) => j.id);

export function journeyName(id: string) {
  return JOURNEYS.find((j) => j.id === id)?.name;
}

/** The journey emails one contact got, newest first, as its received list shows them. */
export function journeyEmailsOf(log: Log, p: Person): ContactReceived[] {
  const out: (ContactReceived & { t: number })[] = [];
  for (const j of JOURNEYS) {
    if (j.activations.length === 0) continue;
    const w = tally(log, j).find((x) => x.person.id === p.id);
    if (!w) continue;
    for (const v of w.visits) {
      if (!v.mail) continue;
      out.push({
        kind: "journey",
        id: journeyMessageId(j.id, v.step.id, p.id),
        name: (v.step.email?.subject ?? "").replaceAll(
          "{first_name}",
          p.name?.split(" ")[0] ?? "there",
        ),
        topic: j.topic,
        journey: { id: j.id, name: j.name },
        sent_at: isoOf(v.mail.accepted),
        outcome:
          v.mail.clicked_at !== undefined
            ? "clicked"
            : v.mail.opened_at !== undefined
              ? "opened"
              : "delivered",
        t: v.mail.accepted,
      });
    }
  }
  return out.sort((a, b) => b.t - a.t).map(({ t: _t, ...r }) => r);
}

const TEMPLATES: Record<NonNullable<JourneyRequest["template"]>, string> = {
  welcome: "Welcome series",
  win_back: "Win back",
  event_follow_up: "Event follow-up",
  renewal: "Renewal reminders",
  blank: "New journey",
};

export function templateForJourneyPrompt(prompt: string): NonNullable<JourneyRequest["template"]> {
  const p = prompt.toLowerCase();
  if (/win back|winback|cancel|churn|lapsed|come back/.test(p)) return "win_back";
  if (/webinar|event|meetup|attended/.test(p)) return "event_follow_up";
  if (/renew/.test(p)) return "renewal";
  return "welcome";
}

function graphFor(
  template: NonNullable<JourneyRequest["template"]>,
  by: Author,
  at: string,
): Graph {
  if (template === "win_back") return winBackGraph(by, at);
  if (template === "event_follow_up") {
    const g = eventGraph(at);
    for (const s of g.steps) s.by = by;
    const third = g.steps[2];
    if (third?.email) {
      third.email.subject = "Your questions, answered";
      third.email.preview_text = "Three questions from the webinar.";
      for (const b of third.email.blocks) b.by = by;
    }
    for (const s of g.steps) if (s.email) for (const b of s.email.blocks) b.by = by;
    return g;
  }
  if (template === "renewal") {
    const g = renewalGraph();
    for (const s of g.steps) {
      s.by = by;
      s.updated_at = at;
      if (s.email) for (const b of s.email.blocks) b.by = by;
    }
    return g;
  }
  if (template === "blank") {
    return {
      steps: [
        step("stp_01", "email", by, at, {
          email: email(by, "", "", "hello@example.net", "A heading", "Write the first lines here."),
        }),
        step("stp_02", "exit", by, at, { exit_label: "Done" }),
      ],
      edges: [edge("trigger", "stp_01"), edge("stp_01", "stp_02")],
    };
  }
  const g = trialGraph(48);
  for (const s of g.steps) {
    s.by = by;
    s.updated_at = at;
    if (s.email) for (const b of s.email.blocks) b.by = by;
  }
  return g;
}

const TRIGGERS: Record<NonNullable<JourneyRequest["template"]>, [JourneyTrigger, string]> = {
  welcome: [{ kind: "event", event: "trial.started" }, "Tips"],
  win_back: [{ kind: "event", event: "subscription.canceled" }, "Offers"],
  event_follow_up: [{ kind: "event", event: "webinar.attended" }, "Events"],
  renewal: [{ kind: "date", attribute: "renews_on", offset_days: -7 }, "Product updates"],
  blank: [{ kind: "topic_added", topic: "Tips" }, "Tips"],
};

export function createJourney(log: Log, request: JourneyRequest, now: Date): JourneyDetail {
  const prompt = request.prompt?.trim();
  if (!request.template && !prompt) throw new ApiError(400, "template or prompt is required");
  const template = request.template ?? templateForJourneyPrompt(prompt ?? "");
  const by: Author = prompt ? AGENT : ME;
  const at = isoOf(now.getTime());
  const [trigger, topic] = TRIGGERS[template];
  const graph = graphFor(template, by, at);
  const j: MockJourney = {
    id: `jrn_${String(JOURNEYS.length + 1).padStart(2, "0")}`,
    name: request.name?.trim() || TEMPLATES[template],
    status: "draft",
    trigger: structuredClone(trigger),
    topic,
    ...(template === "welcome" ? { goal: "campaign.sent" } : {}),
    drafted_by: by,
    version: 1,
    created_at: at,
    updated_at: at,
    graph,
    ...(prompt ? { drafted_from: "your request" } : {}),
    history: [
      {
        by,
        title: prompt ? "Built the journey" : "Started the journey",
        ...(prompt ? { detail: `From your request, ${graph.steps.length} steps` } : {}),
        at,
        version: 1,
      },
    ],
    activations: [],
    pauses: [],
    rates: {},
  };
  JOURNEYS.push(j);
  edits += 1;
  return detail(log, j, now);
}

/** Each journey that sent in a range, as a source: its emails accepted from from to to, in seconds. */
export function journeySources(log: Log, from: number, to: number) {
  return journeyIds().flatMap((id) => {
    const mails = journeyMails(log, id).filter(
      (m) => m.mail.accepted >= from * 1000 && m.mail.accepted < to * 1000,
    );
    if (mails.length === 0) return [];
    return [
      {
        source: { type: "journey" as const, id, name: journeyName(id) ?? id },
        sent: mails.length,
        delivered: mails.length,
        deferred: 0,
        returned: 0,
      },
    ];
  });
}
