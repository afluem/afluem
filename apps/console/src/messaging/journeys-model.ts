import type { StatusKind } from "@afluem/react";
import type {
  Journey,
  JourneyDetail,
  JourneyEdge,
  JourneyEnrollmentState,
  JourneyStatus,
  JourneyStep,
  JourneyTrigger,
} from "../api/index.ts";
import { stringifySearch } from "../search.ts";
import { JOURNEYS_PATH } from "./messaging-model.ts";

export const started = (j: Pick<Journey, "status">) => j.status === "live" || j.status === "paused";

export const NEW_JOURNEY_PATH = `${JOURNEYS_PATH}/new`;

export const JOURNEY_TABS = ["journey", "checks", "report", "contacts"] as const;

export type JourneyTab = (typeof JOURNEY_TABS)[number];

export const journeyPath = (id: string, tab: JourneyTab = "journey") =>
  tab === "journey" ? `${JOURNEYS_PATH}/${id}` : `${JOURNEYS_PATH}/${id}/${tab}`;

export const journeyStepPath = (id: string, step: string) => `${JOURNEYS_PATH}/${id}/steps/${step}`;

export const JOURNEY_STATUSES: JourneyStatus[] = ["draft", "in_review", "live", "paused"];

export const JOURNEY_STATUS: Record<JourneyStatus, { kind: StatusKind; word: string }> = {
  draft: { kind: "unknown", word: "Draft" },
  in_review: { kind: "info", word: "In review" },
  live: { kind: "ok", word: "Live" },
  paused: { kind: "warn", word: "Paused" },
};

export const JOURNEY_STATUS_TAB: Record<JourneyStatus, string> = {
  draft: "Drafts",
  in_review: "In review",
  live: "Live",
  paused: "Paused",
};

export const ENROLLMENT_STATES: JourneyEnrollmentState[] = ["in_progress", "completed", "exited"];

export const ENROLLMENT_STATE: Record<JourneyEnrollmentState, { kind: StatusKind; word: string }> =
  {
    in_progress: { kind: "info", word: "In progress" },
    completed: { kind: "ok", word: "Completed" },
    exited: { kind: "unknown", word: "Left" },
  };

export interface JourneysSearch {
  status?: JourneyStatus;
  q?: string;
}

export function parseJourneysSearch(raw: Record<string, unknown>): JourneysSearch {
  const search: JourneysSearch = {};
  const status = JOURNEY_STATUSES.find((s) => s === raw.status);
  if (status) search.status = status;
  const q = typeof raw.q === "string" ? raw.q.trim() : "";
  if (q) search.q = q.slice(0, 200);
  return search;
}

export const journeysHref = (search: JourneysSearch) =>
  `${JOURNEYS_PATH}${stringifySearch({ ...search })}`;

export interface JourneyPageSearch {
  step?: string;
  state?: JourneyEnrollmentState;
  q?: string;
  page?: number;
}

export function parseJourneyPageSearch(raw: Record<string, unknown>): JourneyPageSearch {
  const search: JourneyPageSearch = {};
  const step = typeof raw.step === "string" ? raw.step.trim() : "";
  if (/^[\w-]{1,100}$/.test(step)) search.step = step;
  const state = ENROLLMENT_STATES.find((s) => s === raw.state);
  if (state) search.state = state;
  const q = typeof raw.q === "string" ? raw.q.trim() : "";
  if (q) search.q = q.slice(0, 200);
  const page = Number(raw.page);
  if (Number.isInteger(page) && page > 1) search.page = page;
  return search;
}

/** A change to the search, the state or the step starts again from the first page. */
export function changeJourneyPageSearch(
  current: JourneyPageSearch,
  changes: Partial<JourneyPageSearch>,
): JourneyPageSearch {
  const next: JourneyPageSearch = { ...current, ...changes };
  if (!("page" in changes)) delete next.page;
  for (const key of ["step", "state", "q"] as const) if (!next[key]) delete next[key];
  return next;
}

export const journeyHref = (id: string, tab: JourneyTab, search: JourneyPageSearch = {}) =>
  `${journeyPath(id, tab)}${stringifySearch({ ...search })}`;

const days = (hours: number) =>
  hours % 24 === 0
    ? `${hours / 24} ${hours === 24 ? "day" : "days"}`
    : `${hours} ${hours === 1 ? "hour" : "hours"}`;

const waitText = (hours = 0) => days(hours);

export function triggerText(t: JourneyTrigger) {
  if (t.kind === "topic_added") return `Gets the topic ${t.topic ?? ""}`.trim();
  if (t.kind === "signed_up") return t.source ? `Added by ${t.source}` : "Added as a contact";
  if (t.kind === "event") return `Event ${t.event ?? ""}`.trim();
  const offset = t.offset_days ?? 0;
  const when =
    offset === 0
      ? "On"
      : `${Math.abs(offset)} ${Math.abs(offset) === 1 ? "day" : "days"} ${offset < 0 ? "before" : "after"}`;
  return `${when} ${t.attribute ?? "a date"}`;
}

export const TRIGGER_KIND: Record<JourneyTrigger["kind"], string> = {
  topic_added: "Topic",
  signed_up: "Sign-up",
  event: "Event",
  date: "Date",
};

export const STEP_KIND: Record<JourneyStep["kind"], string> = {
  email: "Email",
  wait: "Wait",
  condition: "Condition",
  exit: "Exit",
};

/** "Email 2" and the like: the place of a step among the steps of its kind. */
export function stepLabel(steps: JourneyStep[], s: JourneyStep) {
  const same = steps.filter((x) => x.kind === s.kind);
  return `${STEP_KIND[s.kind]} ${same.indexOf(s) + 1}`;
}

/** What a step does, in the words its node shows. */
export function stepTitle(steps: JourneyStep[], s: JourneyStep) {
  if (s.kind === "email") return s.email?.subject || "No subject";
  if (s.kind === "wait") return waitText(s.wait_hours);
  if (s.kind === "exit") return s.exit_label ?? "Leave the journey";
  const c = s.condition;
  const target = steps.find((x) => x.id === c?.step_id);
  const label = target ? stepLabel(steps, target).toLowerCase() : "an email";
  if (c?.kind === "opened") return `Opened ${label}?`;
  if (c?.kind === "clicked") return `Clicked ${label}?`;
  if (c?.kind === "event") return `Sent ${c.event}?`;
  if (c?.operator === "is_set") return `${c.attribute} is set?`;
  if (c?.operator === "is_not_set") return `${c.attribute} is empty?`;
  return `${c?.attribute} ${c?.operator === "not_equals" ? "is not" : "is"} ${c?.value}?`;
}

export const nextOf = (edges: JourneyEdge[], from: string, path?: "yes" | "no") =>
  edges.find((e) => e.from === from && (path === undefined || e.path === path))?.to;

/** The next step id, of the form stp_09, after the ones a journey holds. */
function nextStepId(steps: JourneyStep[]) {
  const top = Math.max(0, ...steps.map((s) => Number(s.id.replace(/\D/g, "")) || 0));
  return `stp_${String(top + 1).padStart(2, "0")}`;
}

/** The steps and edges with an exit added at the end of a path. */
export function withExit(
  j: Pick<JourneyDetail, "steps" | "edges">,
  from: string,
  path: "yes" | "no" | undefined,
  by: string,
  at: string,
) {
  const id = nextStepId(j.steps);
  const exit: JourneyStep = {
    id,
    kind: "exit",
    by,
    updated_at: at,
    exit_label: "Leave the journey",
  };
  const edge: JourneyEdge = path ? { from, to: id, path } : { from, to: id };
  return { steps: [...j.steps, exit], edges: [...j.edges, edge] };
}

export function authorLine(
  j: Pick<Journey, "drafted_by" | "edited_by" | "activated_by" | "status">,
) {
  const built = j.drafted_by === "agent" ? "Built by the agent" : `Built by ${j.drafted_by}`;
  if (j.activated_by && (j.status === "live" || j.status === "paused"))
    return `${built}, turned on by ${j.activated_by}`;
  if (j.edited_by && j.edited_by !== j.drafted_by) return `${built}, edited by ${j.edited_by}`;
  return built;
}

export const openJourneyPath = (j: Pick<Journey, "id" | "status">) =>
  journeyPath(
    j.id,
    j.status === "in_review" ? "checks" : j.status === "draft" ? "journey" : "report",
  );

export const pending = (j: Pick<Journey, "version" | "live_version">) =>
  j.live_version !== undefined && j.version > j.live_version;
