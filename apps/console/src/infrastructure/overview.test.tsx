import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createQueryClient } from "../queries.ts";
import { Overview } from "./overview.tsx";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.history.replaceState(null, "", "/");
});

function renderOverview(scenario?: string) {
  window.history.replaceState(null, "", scenario ? `/?scenario=${scenario}` : "/");
  const onWindowChange = vi.fn();
  render(
    <QueryClientProvider client={createQueryClient()}>
      <Overview window="24h" onWindowChange={onWindowChange} />
    </QueryClientProvider>,
  );
  return { onWindowChange };
}

test("shows the counts, sources, findings and replies of the window", async () => {
  renderOverview();
  expect(screen.getByRole("heading", { level: 1, name: "Overview" })).toBeTruthy();
  expect(await screen.findByText("prod-billing")).toBeTruthy();
  expect(screen.getByText("Return-Path CNAME does not match")).toBeTruthy();
  expect(screen.getByText("Accepted")).toBeTruthy();
  const sources = screen.getByRole("table", { name: "Sources" });
  expect(within(sources).getAllByRole("row").length).toBeGreaterThan(1);
  expect(screen.getByRole("figure", { name: /Messages per hour, last 24 hours/ })).toBeTruthy();
});

test("asks for another window from the range control", async () => {
  const { onWindowChange } = renderOverview();
  fireEvent.click(screen.getByRole("button", { name: "7d" }));
  expect(onWindowChange).toHaveBeenCalledWith("7d");
});

test("names what did not load and the answer of the API", async () => {
  renderOverview("error");
  expect(await screen.findByText("The overview did not load.")).toBeTruthy();
  expect(
    screen.getByText(/Nothing was changed. The API answered 503: The database did not answer/),
  ).toBeTruthy();
  expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
});

test("says when the window has no mail and nothing needs attention", async () => {
  renderOverview("empty");
  expect(await screen.findAllByText("No mail in this window.")).toHaveLength(2);
  expect(screen.getByText("Nothing needs attention.")).toBeTruthy();
  expect(screen.getByText("No replies in this window.")).toBeTruthy();
});
