import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createQueryClient } from "../queries.ts";
import { Deferred } from "./deferred.tsx";
import { Delivered } from "./delivered.tsx";
import type { MetricSearch } from "./metric-model.ts";
import { Returned } from "./returned.tsx";
import { Sent } from "./sent.tsx";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.history.replaceState(null, "", "/");
});

type Page = (props: {
  search: MetricSearch;
  onSearchChange: (next: MetricSearch) => void;
}) => ReactNode;

function renderPage(Page: Page, search: MetricSearch = { window: "24h" }, scenario?: string) {
  window.history.replaceState(null, "", scenario ? `/?scenario=${scenario}` : "/");
  const onSearchChange = vi.fn();
  render(
    <QueryClientProvider client={createQueryClient()}>
      <Page search={search} onSearchChange={onSearchChange} />
    </QueryClientProvider>,
  );
  return { onSearchChange };
}

test("Delivered shows its rate, the four metrics as tabs and the providers that moved it", async () => {
  renderPage(Delivered);
  expect(screen.getByRole("heading", { level: 1, name: "Delivered" })).toBeTruthy();
  const tabs = screen.getByRole("navigation", { name: "Metric" });
  expect(within(tabs).getAllByRole("link")).toHaveLength(4);
  expect(tabs.querySelector('[aria-current="page"]')?.textContent).toContain("Delivered");
  const breakdown = await screen.findByRole("table", { name: "Delivered by provider" });
  expect(await within(breakdown).findByText("Microsoft 365")).toBeTruthy();
  expect(screen.getByRole("figure", { name: /Delivered per bucket/ })).toBeTruthy();
  expect(screen.getByText(/ of /, { selector: ".af-metric-hero-count" })).toBeTruthy();
});

test("a preset range and a breakdown tab go to the URL", async () => {
  const { onSearchChange } = renderPage(Delivered, { window: "24h", provider: ["gmail"] });
  fireEvent.click(screen.getByRole("button", { name: "Range: Last 24 hours" }));
  fireEvent.click(await screen.findByRole("button", { name: "Last 7 days" }));
  expect(onSearchChange).toHaveBeenCalledWith({ window: "7d", provider: ["gmail"] });
  const by = screen.getByRole("group", { name: "Break down by" });
  fireEvent.click(within(by).getByRole("button", { name: "Source" }));
  expect(onSearchChange).toHaveBeenLastCalledWith({
    window: "24h",
    provider: ["gmail"],
    by: "source",
  });
});

test("a breakdown row filters the page by its value", async () => {
  renderPage(Returned);
  const breakdown = await screen.findByRole("table", { name: "Returned by provider" });
  const link = await within(breakdown).findByRole("link", { name: "Gmail" });
  expect(link.getAttribute("href")).toBe(
    "/infrastructure/metrics/returned?window=24h&provider=gmail",
  );
});

test("Deferred reads the attempts and the reasons, and sends the queue to Queues", async () => {
  renderPage(Deferred);
  expect(await screen.findByText(/Microsoft 365 is deferring 1 in/)).toBeTruthy();
  expect(
    await screen.findByText("421 4.7.28 Server busy, try again later from [203.0.113.25]"),
  ).toBeTruthy();
  expect(screen.getByText(/still in queue/)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Queues" }).getAttribute("href")).toBe(
    "/infrastructure/queues",
  );
  expect(
    screen.queryByRole("region", { name: "Messages in queue by provider and age" }),
  ).toBeNull();
});

test("Returned lists its causes with how many were deferred first", async () => {
  renderPage(Returned, { window: "7d" });
  const causes = await screen.findByRole("table", { name: "Causes of returned messages" });
  expect(await within(causes).findByText("Queue lifetime ran out")).toBeTruthy();
  expect(within(causes).getByText("550 5.7.26")).toBeTruthy();
});

test("Sent shows the daily volume per From domain against 5,000", async () => {
  renderPage(Sent);
  const table = await screen.findByRole("table", {
    name: "Daily volume per From domain to Gmail and Outlook.com",
  });
  expect(await within(table).findAllByText("example.com")).toHaveLength(2);
});

test("a range the server refuses names its reason", async () => {
  renderPage(Delivered, {
    window: "24h",
    start: "2026-11-10T00:00:00Z",
    end: "2026-11-12T00:00:00Z",
  });
  expect(await screen.findByText("Delivered did not load.")).toBeTruthy();
  expect(screen.getByText(/at most 7 days long and within the last 7 days/)).toBeTruthy();
});

test("names what did not load", async () => {
  renderPage(Sent, { window: "24h" }, "error");
  expect(await screen.findByText("Sent did not load.")).toBeTruthy();
});

test("a range of days picked on the calendar goes to the URL as whole UTC days", async () => {
  const { onSearchChange } = renderPage(Delivered, { window: "24h" });
  fireEvent.click(screen.getByRole("button", { name: "Range: Last 24 hours" }));
  fireEvent.click(await screen.findByRole("button", { name: /November 25, 2026/ }));
  fireEvent.click(screen.getByRole("button", { name: /November 28, 2026/ }));
  expect(onSearchChange).toHaveBeenCalledWith(
    expect.objectContaining({ start: "2026-11-25T00:00:00Z", end: "2026-11-29T00:00:00Z" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Range: Last 24 hours" }));
  expect(
    (await screen.findByRole("button", { name: /November 22, 2026/ })).hasAttribute("disabled"),
  ).toBe(true);
});
