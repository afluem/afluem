import { ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createQueryClient } from "../queries.ts";
import { DomainPage } from "./domain.tsx";
import { Domains } from "./domains.tsx";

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

test("lists each domain with the state of every record, linked to its page", async () => {
  wrap(<Domains />);
  const table = screen.getByRole("table", { name: "Domains" });
  const link = await within(table).findByRole("link", { name: "example.com" });
  expect(link.getAttribute("href")).toBe("/infrastructure/domains/dom_01");
  const row = link.closest("tr");
  expect(row?.textContent).toContain("Failing");
  expect(row?.textContent).toContain("Mismatch");
  expect(within(table).getByRole("columnheader", { name: "Tracking" })).toBeTruthy();
});

test("a domain shows each record, what was found and the last check", async () => {
  wrap(<DomainPage id="dom_01" />);
  expect(await screen.findAllByText("bounce.example.net")).toHaveLength(2);
  expect(screen.getByRole("heading", { level: 2, name: "Last check" })).toBeTruthy();
  expect(screen.getByText("expected mail.example.com")).toBeTruthy();
  expect(screen.getByText("CNAME click")).toBeTruthy();
  expect(screen.getAllByText("track.mail.example.com").length).toBeGreaterThan(0);
});

test("Check DNS now runs a check and shows its time", async () => {
  wrap(<DomainPage id="dom_04" />);
  expect(await screen.findByText("Not checked yet")).toBeTruthy();
  vi.setSystemTime(new Date("2026-11-30T14:40:00Z"));
  fireEvent.click(screen.getByRole("button", { name: "Check DNS now" }));
  expect(await screen.findByText("Checked 14:40:00 UTC")).toBeTruthy();
});

test("an unknown domain says so", async () => {
  wrap(<DomainPage id="dom_99" />);
  expect(await screen.findByText("This domain is not on this instance.")).toBeTruthy();
});

test("Add domain adds it and opens it", async () => {
  const opened = vi.fn();
  wrap(<Domains onAdded={opened} />);
  fireEvent.click(await screen.findByRole("button", { name: "Add domain" }));
  const dialog = await screen.findByRole("dialog", { name: "Add domain" });
  const field = within(dialog).getByRole("textbox", { name: "Domain" });
  fireEvent.change(field, { target: { value: "send.acme-example.org" } });
  fireEvent.submit(field.closest("form") as HTMLFormElement);
  await waitFor(() => expect(opened).toHaveBeenCalledWith(expect.stringMatching(/^dom_\d+$/)));
});
