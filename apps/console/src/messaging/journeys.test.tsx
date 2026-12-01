import { ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { resetJourneys } from "../api/mock/journeys.ts";
import { createQueryClient } from "../queries.ts";
import { NewJourney } from "./journey-new.tsx";
import { Journeys } from "./journeys.tsx";
import {
  changeJourneyPageSearch,
  type JourneysSearch,
  parseJourneyPageSearch,
  parseJourneysSearch,
} from "./journeys-model.ts";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
  resetJourneys();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const wrap = (node: React.ReactNode) =>
  render(
    <QueryClientProvider client={createQueryClient()}>
      <ToastProvider>{node}</ToastProvider>
    </QueryClientProvider>,
  );

test("the status and the search of the list live in the URL", async () => {
  const onSearchChange = vi.fn();
  const search: JourneysSearch = { status: "in_review" };
  wrap(<Journeys search={search} onSearchChange={onSearchChange} />);
  const table = screen.getByRole("table", { name: "Journeys" });
  const link = await within(table).findByRole("link", { name: "Win back" });
  expect(link.getAttribute("href")).toBe("/messaging/journeys/jrn_02/checks");
  expect(within(table).getByText("1 failed check")).toBeTruthy();
  const tabs = screen.getByRole("navigation", { name: "Journeys" });
  expect(within(tabs).getByRole("link", { name: /Live/ }).getAttribute("href")).toBe(
    "/messaging/journeys?status=live",
  );
  expect(within(tabs).getByRole("link", { name: /All/ }).getAttribute("href")).toBe(
    "/messaging/journeys",
  );
  const box = screen.getByRole("searchbox", { name: "Search journeys" });
  fireEvent.change(box, { target: { value: "win" } });
  fireEvent.keyDown(box, { key: "Enter" });
  expect(onSearchChange).toHaveBeenCalledWith({ status: "in_review", q: "win" });
});

test("a live journey shows who is in it, what it sent and its result", async () => {
  wrap(<Journeys search={{ status: "live" }} onSearchChange={() => {}} />);
  const table = screen.getByRole("table", { name: "Journeys" });
  const link = await within(table).findByRole("link", { name: "Trial onboarding" });
  expect(link.getAttribute("href")).toBe("/messaging/journeys/jrn_01/report");
  const row = link.closest("tr");
  expect(row?.textContent).toContain("Built by the agent, turned on by Tiago Ferraz");
  expect(row?.textContent).toContain("Event trial.started");
  expect(row?.textContent).toContain("converted");
});

test("the URL is read back with only the values the pages take", () => {
  expect(parseJourneysSearch({ status: "ended", q: " trial " })).toEqual({ q: "trial" });
  expect(parseJourneyPageSearch({ step: "stp_02", state: "waiting", page: "3" })).toEqual({
    step: "stp_02",
    page: 3,
  });
  expect(changeJourneyPageSearch({ state: "exited", page: 3 }, { q: "lena" })).toEqual({
    state: "exited",
    q: "lena",
  });
});

test("New journey makes a draft from the chosen template and opens it", async () => {
  const onNavigate = vi.fn();
  wrap(<NewJourney onNavigate={onNavigate} />);
  fireEvent.click(screen.getByRole("radio", { name: /Renewal reminders/ }));
  expect(screen.getByRole("complementary", { name: "Renewal reminders" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Use Renewal reminders" }));
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/messaging/journeys/jrn_05"));
});
