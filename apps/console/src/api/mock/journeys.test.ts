import { beforeEach, expect, test } from "vitest";
import { getContact, resetContacts } from "./contacts.ts";
import { logAt } from "./engine.ts";
import { isJourneyMessage, journeyMessageDetail, listJourneyMessages } from "./journey-messages.ts";
import {
  activatedContent,
  activateJourney,
  createJourney,
  getJourney,
  getJourneyChecks,
  getJourneyReport,
  journeySources,
  listJourneyEnrollments,
  listJourneys,
  pauseJourney,
  resetJourneys,
  resumeJourney,
  updateJourney,
} from "./journeys.ts";

const now = new Date("2026-11-30T14:37:12Z");
const log = logAt(now);

beforeEach(() => {
  resetJourneys();
  resetContacts();
});

const rendered = (id: string) =>
  getJourney(log, id, now)
    .steps.filter((s) => s.kind === "email")
    .map((s) => ({ step_id: s.id, html: `<p>${s.id}</p>`, text: s.id }));

test("the list has one journey per status, and each status filters it", () => {
  const list = listJourneys(log, {}, now);
  expect(list.data.map((j) => [j.name, j.status])).toEqual([
    ["Trial onboarding", "live"],
    ["Renewal reminders", "paused"],
    ["Win back", "in_review"],
    ["Event follow-up", "draft"],
  ]);
  expect(list.counts).toEqual({ all: 4, draft: 1, in_review: 1, live: 1, paused: 1 });
  expect(listJourneys(log, { status: "in_review" }, now).data.map((j) => j.id)).toEqual(["jrn_02"]);
  expect(listJourneys(log, { q: "win" }, now).counts.all).toBe(1);
  const winBack = list.data.find((j) => j.id === "jrn_02");
  expect(winBack).toMatchObject({ drafted_by: "agent", checks_failed: 1, entered: 0 });
});

test("a live journey's report adds up across its steps and its branch", () => {
  const r = getJourneyReport(log, "jrn_01");
  const item = listJourneys(log, {}, now).data.find((j) => j.id === "jrn_01");
  expect(item).toMatchObject({ entered: r.entered, in_journey: r.in_progress });
  expect(r.in_progress + r.completed + r.exited).toBe(r.entered);
  const step = (id: string) => r.steps.find((s) => s.step_id === id);
  const wait = step("stp_02");
  const condition = step("stp_03");
  expect((wait?.reached ?? 0) - (wait?.here_now ?? 0) - (wait?.left ?? 0)).toBe(condition?.reached);
  expect((condition?.yes ?? 0) + (condition?.no ?? 0)).toBe(condition?.reached);
  expect(step("stp_04")?.reached).toBe(condition?.yes);
  expect(step("stp_05")?.sent).toBe(condition?.no);
  const exits = r.steps.filter((s) => s.kind === "exit").reduce((sum, s) => sum + s.reached, 0);
  expect(exits).toBe(r.completed);
  const sent = r.steps.reduce((sum, s) => sum + (s.sent ?? 0), 0);
  expect(item?.emails_sent).toBe(sent);
  expect(r.entries_by_day).toHaveLength(14);
});

test("a journey's emails are its messages in Messages, and each contact received them", () => {
  const sent = listJourneys(log, {}, now).data.find((j) => j.id === "jrn_01")?.emails_sent;
  const list = listJourneyMessages(log, { journey: "jrn_01", window: "1h" });
  expect(list.total).toBe(sent);
  const first = list.data[0];
  expect(first).toMatchObject({
    source: { type: "journey", id: "jrn_01", name: "Trial onboarding" },
    status: "delivered",
    attempts: 1,
  });
  expect(isJourneyMessage(first?.id ?? "")).toBe(true);
  const detail = journeyMessageDetail(log, first?.id ?? "", { journey: "jrn_01" });
  expect(detail.neighbors).toMatchObject({ position: 1, total: sent });
  const enrolled = listJourneyEnrollments(log, "jrn_01", { limit: 1 }).data[0];
  const contact = getContact(log, enrolled?.contact_id ?? "");
  const got = contact.received.filter((r) => r.kind === "journey");
  expect(got.length).toBeGreaterThan(0);
  expect(got[0]).toMatchObject({ journey: { id: "jrn_01", name: "Trial onboarding" } });
  const day = journeySources(log, log.now - 86_400, log.now);
  expect(day.map((s) => s.source.id)).toEqual(["jrn_01"]);
  const week = journeySources(log, log.now - 7 * 86_400, log.now);
  expect(week.map((s) => s.source.id)).toEqual(["jrn_01", "jrn_04"]);
});

test("a paused journey holds its contacts without a next step and sends nothing", () => {
  const r = getJourneyReport(log, "jrn_04");
  expect(r.in_progress).toBeGreaterThan(0);
  const held = listJourneyEnrollments(log, "jrn_04", { state: "in_progress", limit: 100 });
  expect(held.data.every((e) => e.next_at === undefined)).toBe(true);
  expect(held.counts.in_progress).toBe(r.in_progress);
  const last = r.entries_by_day.slice(-3).reduce((sum, d) => sum + d.entered, 0);
  expect(last).toBe(0);
});

test("a failed check blocks turning it on, and adding the exit unblocks it", () => {
  const checks = getJourneyChecks(log, "jrn_02", now).groups.flatMap((g) => g.checks);
  const failed = checks.filter((c) => c.status === "fail");
  expect(failed.map((c) => c.title)).toEqual(['The No path of "Opened email 1?" has no exit']);
  expect(failed[0]?.action).toMatchObject({ kind: "add_exit", value: "stp_03:no" });
  expect(() =>
    activateJourney(log, "jrn_02", { version: 2, emails: rendered("jrn_02") }, now),
  ).toThrow(/failed check/);
  const j = getJourney(log, "jrn_02", now);
  const next = updateJourney(
    log,
    "jrn_02",
    {
      version: 2,
      steps: [
        ...j.steps,
        { id: "stp_06", kind: "exit", by: "Ana Souza", updated_at: "2026-11-30T14:37:12Z" },
      ],
      edges: [...j.edges, { from: "stp_03", to: "stp_06", path: "no" }],
    },
    now,
  );
  expect(next.version).toBe(3);
  expect(next.checks_failed).toBe(0);
  expect(() =>
    activateJourney(log, "jrn_02", { version: 2, emails: rendered("jrn_02") }, now),
  ).toThrow(/changed since/);
  expect(() =>
    activateJourney(log, "jrn_02", { version: 3, emails: rendered("jrn_02").slice(1) }, now),
  ).toThrow(/rendered email of Email 1/);
  const live = activateJourney(log, "jrn_02", { version: 3, emails: rendered("jrn_02") }, now);
  expect(live).toMatchObject({ status: "live", live_version: 3, activated_by: "Tiago Ferraz" });
  expect(activatedContent("jrn_02")?.emails).toHaveLength(2);
  expect(live.history[0]).toMatchObject({ title: "Turned it on", by: "Tiago Ferraz" });
});

test("a change names its version, and an older one answers 409", () => {
  expect(() =>
    updateJourney(log, "jrn_03", { version: 3, name: "Webinar follow-up" }, now),
  ).toThrow(/version 4 is current/);
  const next = updateJourney(log, "jrn_03", { version: 4, name: "Webinar follow-up" }, now);
  expect(next).toMatchObject({ name: "Webinar follow-up", version: 5 });
});

test("a change to a live journey drafts the next version while the live one keeps running", () => {
  const before = getJourneyReport(log, "jrn_01");
  const j = getJourney(log, "jrn_01", now);
  const next = updateJourney(
    log,
    "jrn_01",
    { version: 3, steps: j.steps.map((s) => (s.id === "stp_02" ? { ...s, wait_hours: 24 } : s)) },
    now,
  );
  expect(next).toMatchObject({ status: "live", version: 4, live_version: 3 });
  expect(getJourneyReport(log, "jrn_01")).toEqual(before);
  const on = activateJourney(log, "jrn_01", { version: 4, emails: rendered("jrn_01") }, now);
  expect(on).toMatchObject({ live_version: 4 });
  expect(on.history[0]?.title).toBe("Turned on version 4");
});

test("pause holds a live journey and resume releases it; each refuses the other state", () => {
  const paused = pauseJourney(log, "jrn_01", now);
  expect(paused).toMatchObject({ status: "paused", paused_by: "Ana Souza" });
  expect(() => pauseJourney(log, "jrn_01", now)).toThrow(/not live/);
  const held = listJourneyEnrollments(log, "jrn_01", { state: "in_progress", limit: 100 });
  expect(held.data.every((e) => e.next_at === undefined)).toBe(true);
  const live = resumeJourney(log, "jrn_01", now);
  expect(live.status).toBe("live");
  expect(() => resumeJourney(log, "jrn_01", now)).toThrow(/not paused/);
});

test("a prompt makes a draft the agent built; a template makes one by the person", () => {
  const built = createJourney(log, { prompt: "Win back the trials that canceled" }, now);
  expect(built).toMatchObject({
    id: "jrn_05",
    status: "draft",
    drafted_by: "agent",
    trigger: { kind: "event", event: "subscription.canceled" },
  });
  expect(built.steps.every((s) => s.by === "agent")).toBe(true);
  const mine = createJourney(log, { template: "blank" }, now);
  expect(mine).toMatchObject({ drafted_by: "Ana Souza", name: "New journey" });
  expect(() => createJourney(log, {}, now)).toThrow(/template or prompt/);
  expect(() => getJourneyReport(log, "jrn_05")).toThrow(/never been turned on/);
});
