import { ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { getBrand } from "../api/mock/brand.ts";
import { createQueryClient } from "../queries.ts";
import { BrandSettingsPage } from "./brand.tsx";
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
  render(
    <QueryClientProvider client={createQueryClient()}>
      <ToastProvider>{node}</ToastProvider>
    </QueryClientProvider>,
  );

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

test("Brand saves the logo, color, font and footer address only on Save brand", async () => {
  wrap(<BrandSettingsPage />);
  const address = await screen.findByRole("textbox", { name: /Postal address/ });
  expect(address).toHaveProperty("value", "100 Example Street, Springfield");
  fireEvent.change(address, { target: { value: "200 Example Avenue, Springfield" } });
  fireEvent.change(screen.getByRole("combobox", { name: "Font" }), {
    target: { value: "georgia" },
  });
  expect(getBrand().postal_address).toBe("100 Example Street, Springfield");
  fireEvent.click(screen.getByRole("button", { name: "Save brand" }));
  await waitFor(() =>
    expect(getBrand()).toMatchObject({
      postal_address: "200 Example Avenue, Springfield",
      font: "georgia",
    }),
  );
});

test("Brand refuses a color that is not hex", async () => {
  wrap(<BrandSettingsPage />);
  const color = await screen.findByRole("textbox", { name: /Primary color/ });
  fireEvent.change(color, { target: { value: "blue" } });
  expect(screen.getByText("Write it as #2451b3")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Save brand" })).toHaveProperty("disabled", true);
});
