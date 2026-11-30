import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createQueryClient } from "../queries.ts";
import { Queues } from "./queues.tsx";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.history.replaceState(null, "", "/");
});

function renderQueues(scenario?: string) {
  window.history.replaceState(null, "", scenario ? `/?scenario=${scenario}` : "/");
  render(
    <QueryClientProvider client={createQueryClient()}>
      <Queues />
    </QueryClientProvider>,
  );
}

test("shows what waits now by provider and age, and the rate against each limit", async () => {
  renderQueues();
  expect(screen.getByRole("heading", { level: 1, name: "Queues" })).toBeTruthy();
  const ages = await screen.findByRole("region", { name: "Messages in queue by provider and age" });
  expect(await within(ages).findByRole("rowheader", { name: "Microsoft 365" })).toBeTruthy();
  const limits = screen.getByRole("table", { name: "Sending rate against provider limit" });
  expect(await within(limits).findByText("Microsoft 365")).toBeTruthy();
  expect(screen.getByText(/Microsoft 365 is deferring 1 in/)).toBeTruthy();
});

test("says when nothing is waiting", async () => {
  renderQueues("empty");
  expect(await screen.findByText("Nothing is waiting.")).toBeTruthy();
});

test("names what did not load", async () => {
  renderQueues("error");
  expect(await screen.findByText("Queues did not load.")).toBeTruthy();
});
