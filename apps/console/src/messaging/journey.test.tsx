import { ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import {
  activatedContent,
  getJourney,
  resetJourneys,
  updateJourney,
} from "../api/mock/journeys.ts";
import { createQueryClient } from "../queries.ts";
import { JourneyPage } from "./journey.tsx";
import type { JourneyPageSearch, JourneyTab } from "./journeys-model.ts";

const now = () => new Date();
const journey = (id: string) => getJourney(logAt(now()), id, now());

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
  resetJourneys();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function open(id: string, tab: JourneyTab, search: JourneyPageSearch = {}, step?: string) {
  const onNavigate = vi.fn();
  const onSearchChange = vi.fn();
  const view = (s: JourneyPageSearch) => (
    <QueryClientProvider client={client}>
      <ToastProvider>
        <JourneyPage
          id={id}
          tab={tab}
          step={step}
          search={s}
          onSearchChange={onSearchChange}
          onNavigate={onNavigate}
        />
      </ToastProvider>
    </QueryClientProvider>
  );
  const client = createQueryClient();
  const result = render(view(search));
  return {
    onNavigate,
    onSearchChange,
    rerender: (s: JourneyPageSearch) => result.rerender(view(s)),
  };
}

test("selecting a node puts its step in the URL and its settings in the panel", async () => {
  const { onSearchChange, rerender } = open("jrn_01", "journey");
  const canvas = await screen.findByRole("region", { name: "Trial onboarding" });
  expect(screen.getByRole("complementary", { name: "Journey" })).toBeTruthy();
  const wait = within(canvas).getByRole("button", { name: "2 days" });
  expect(wait.getAttribute("aria-pressed")).toBe("false");
  fireEvent.click(wait);
  expect(onSearchChange).toHaveBeenCalledWith({ step: "stp_02" });
  rerender({ step: "stp_02" });
  expect(within(canvas).getByRole("button", { name: "2 days" }).getAttribute("aria-pressed")).toBe(
    "true",
  );
  const panel = screen.getByRole("complementary", { name: "Step" });
  expect(within(panel).getByText("Wait 1")).toBeTruthy();
  expect(within(panel).getByRole("textbox", { name: "Wait" })).toHaveProperty("value", "48");
  fireEvent.click(within(canvas).getByRole("button", { name: "2 days" }));
  expect(onSearchChange).toHaveBeenLastCalledWith({ step: undefined });
});

test("an email node opens its content in the block editor", async () => {
  open("jrn_01", "journey", {}, "stp_01");
  const panel = await screen.findByRole("complementary", { name: "Email settings" });
  expect(within(panel).getByText("Welcome to Acme, {first_name}")).toBeTruthy();
  expect(panel).toBeTruthy();
  expect(within(panel).getByText("Email 1")).toBeTruthy();
  expect(within(panel).getByText("hello@example.net")).toBeTruthy();
  expect(await screen.findByText(/your trial is ready/)).toBeTruthy();
});

test("a failed check keeps Turn on disabled until the exit is added; then a person turns it on", async () => {
  const { onNavigate } = open("jrn_02", "checks");
  const list = await screen.findByRole("region", { name: "Checks" });
  expect(
    await within(list).findByText('The No path of "Opened email 1?" has no exit'),
  ).toBeTruthy();
  const turnOn = () => screen.getByRole("button", { name: "Turn on" });
  await waitFor(() => expect(turnOn().getAttribute("aria-disabled")).toBe("true"));
  fireEvent.click(turnOn());
  expect(screen.queryByRole("dialog")).toBeNull();

  fireEvent.click(within(list).getByRole("button", { name: "Add an exit" }));
  await waitFor(() => expect(journey("jrn_02").version).toBe(3));
  await waitFor(() => expect(turnOn().getAttribute("aria-disabled")).toBeNull());
  fireEvent.click(turnOn());
  const dialog = await screen.findByRole("dialog", { name: "Turn on Win back?" });
  fireEvent.click(within(dialog).getByRole("button", { name: "Turn on" }));
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/messaging/journeys/jrn_02/report"));
  expect(journey("jrn_02")).toMatchObject({ status: "live", live_version: 3 });
  const content = activatedContent("jrn_02");
  expect(content?.version).toBe(3);
  expect(content?.emails.map((e) => e.step_id)).toEqual(["stp_01", "stp_04"]);
  expect(content?.emails[0]?.html).toContain('href="{unsubscribe_url}"');
  expect(content?.emails[0]?.text).toContain("your contacts, topics and templates are still here");
});

test("saving a wait on an older version says the journey changed", async () => {
  open("jrn_03", "journey", { step: "stp_02" });
  const field = await screen.findByRole("textbox", { name: "Wait" });
  updateJourney(logAt(now()), "jrn_03", { version: 4, name: "Webinar follow-up" }, now());
  fireEvent.change(field, { target: { value: "24" } });
  fireEvent.click(screen.getByRole("button", { name: "Save wait" }));
  expect((await screen.findAllByText("The wait was not saved.")).length).toBeGreaterThan(0);
  expect(screen.getAllByText(/version 5 is current/).length).toBeGreaterThan(0);
  expect(journey("jrn_03").steps.find((s) => s.id === "stp_02")?.wait_hours).toBe(48);
});

test("a saved wait on a live journey drafts the next version", async () => {
  open("jrn_01", "journey", { step: "stp_02" });
  const field = await screen.findByRole("textbox", { name: "Wait" });
  expect(screen.getByText("Saves version 4; contacts inside stay on version 3")).toBeTruthy();
  fireEvent.change(field, { target: { value: "24" } });
  fireEvent.click(screen.getByRole("button", { name: "Save wait" }));
  expect((await screen.findAllByText("Saved the wait as version 4")).length).toBeGreaterThan(0);
  expect(journey("jrn_01")).toMatchObject({ status: "live", version: 4, live_version: 3 });
  expect(await screen.findByText("Version 4 in draft, version 3 live")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Review" }).getAttribute("href")).toBe(
    "/messaging/journeys/jrn_01/checks",
  );
});

test("Pause holds a live journey and Resume releases it", async () => {
  open("jrn_01", "report");
  fireEvent.click(await screen.findByRole("button", { name: "Pause" }));
  expect((await screen.findAllByText("Paused Trial onboarding")).length).toBeGreaterThan(0);
  expect(journey("jrn_01").status).toBe("paused");
  const resume = await screen.findByRole("button", { name: "Resume" });
  expect(screen.getByText("Holding while paused")).toBeTruthy();
  fireEvent.click(resume);
  expect((await screen.findAllByText("Resumed Trial onboarding")).length).toBeGreaterThan(0);
  expect(journey("jrn_01").status).toBe("live");
});

test("the contacts of a journey filter by state and step through the URL", async () => {
  const { onSearchChange } = open("jrn_04", "contacts", { state: "in_progress", page: 2 });
  const table = await screen.findByRole("table", { name: "Contacts in the journey" });
  await waitFor(() => expect(within(table).getAllByText("In progress").length).toBe(50));
  fireEvent.click(screen.getByRole("button", { name: /Remove/ }));
  expect(onSearchChange).toHaveBeenCalledWith({});
  fireEvent.click(screen.getByRole("button", { name: "Step" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: /Email 2/ }));
  expect(onSearchChange).toHaveBeenLastCalledWith({ state: "in_progress", step: "stp_05" });
});
