import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createQueryClient } from "../queries.ts";
import { InstanceSettingsPage } from "./instance.tsx";
import { SendingLimitsPage } from "./sending-limits.tsx";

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

test("Instance shows each listener with its TLS and authentication", async () => {
  wrap(<InstanceSettingsPage />);
  const table = screen.getByRole("table", { name: "Listeners" });
  const row = (await within(table).findByText("0.0.0.0:587")).closest("tr");
  expect(row?.textContent).toContain("STARTTLS required");
  expect(row?.textContent).toContain("Required");
  expect(screen.getAllByText("mail.example.com")).toHaveLength(2);
});

test("Sending limits marks the provider that is backing off", async () => {
  wrap(<SendingLimitsPage />);
  const table = screen.getByRole("table", { name: "Limits by provider" });
  const row = (await within(table).findByText("Microsoft 365")).closest("tr");
  expect(row?.textContent).toContain("Backing off, 2/min");
  expect(row?.textContent).toContain("421 4.7.28");
  expect(within(table).getAllByText("Normal")).toHaveLength(6);
});
