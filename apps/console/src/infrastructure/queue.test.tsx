import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createQueryClient } from "../queries.ts";
import { QueuePage } from "./queue.tsx";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const wrap = (node: React.ReactNode) =>
  render(<QueryClientProvider client={createQueryClient()}>{node}</QueryClientProvider>);

test("a provider's queue lists what waits, each message linked within that list", async () => {
  wrap(<QueuePage provider="microsoft_365" />);
  expect(await screen.findByRole("heading", { level: 1, name: "Microsoft 365" })).toBeTruthy();
  const table = await screen.findByRole("table", { name: "Messages waiting for Microsoft 365" });
  const link = (await within(table).findAllByRole("link"))[0];
  expect(link?.getAttribute("href")).toMatch(
    /^\/infrastructure\/messages\/msg_\w+\?window=7d&status=deferred&provider=microsoft_365$/,
  );
  const replies = await screen.findByRole("table", { name: "4xx replies from Microsoft 365" });
  expect(await within(replies).findByText("421 4.7.28")).toBeTruthy();
});

test("a provider the instance does not send to says so", async () => {
  wrap(<QueuePage provider="nowhere" />);
  expect(await screen.findByText("This provider is not one the instance sends to.")).toBeTruthy();
});
