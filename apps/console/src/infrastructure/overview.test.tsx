import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { Overview } from "./overview.tsx";

fixClock();

function renderOverview(scenario?: string) {
  const onWindowChange = vi.fn();
  wrap(<Overview window="24h" onWindowChange={onWindowChange} />, scenario);
  return { onWindowChange };
}

test("a finding about a provider connection opens the connection", async () => {
  renderOverview();
  const title = await screen.findByText(
    "Amazon SES 123456789012 eu-west-1 is in the Amazon SES sandbox",
  );
  const row = title.closest("li") ?? title.parentElement?.parentElement ?? document.body;
  const open = within(row as HTMLElement).getByRole("link", { name: "Open" });
  expect(open.getAttribute("href")).toBe("/settings/providers/prv_01");
});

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

test("asks for a provider before any is connected", async () => {
  renderOverview("first-run");
  expect(await screen.findByText("No provider connected yet.")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Connect a provider" }).getAttribute("href")).toBe(
    "/settings/providers/connect",
  );
  expect(screen.queryByRole("table", { name: "Sources" })).toBeNull();
});
