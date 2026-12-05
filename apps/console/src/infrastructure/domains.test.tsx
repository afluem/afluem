import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { createQueryClient, domainsQuery } from "../queries.ts";
import { fixClock, providers, wrap } from "../testing.tsx";
import { DomainPage } from "./domain.tsx";
import { Domains } from "./domains.tsx";

fixClock();

test("lists each domain with its status alone, linked to its page", async () => {
  wrap(<Domains />);
  const list = screen.getByRole("list", { name: "Domains" });
  const link = (await within(list).findByText("example.com")).closest("a");
  expect(link?.getAttribute("href")).toBe("/infrastructure/domains/dom_01");
  expect(link?.textContent).toBe("example.comFailing");
  const pending = within(list).getByText("news.example.com").closest("a");
  expect(pending?.textContent).toBe("news.example.comPending");
  expect(screen.getByText("4 domains, 2 need a fix")).toBeTruthy();
});

test("no domain shows the empty state under the header", async () => {
  const client = createQueryClient();
  client.setQueryData(domainsQuery().queryKey, { data: [] });
  render(providers(<Domains />, client));
  expect(await screen.findByText("No domains yet.")).toBeTruthy();
  expect(screen.queryByRole("list", { name: "Domains" })).toBeNull();
});

test("a domain leads with what is wrong, opens that record and keeps the rest closed", async () => {
  wrap(<DomainPage id="dom_01" />);
  expect(
    await screen.findByText("Return-Path for example.com is not set up as this instance needs."),
  ).toBeTruthy();
  expect(screen.getByRole("link", { name: "Domains" }).getAttribute("href")).toBe(
    "/infrastructure/domains",
  );
  const returnPath = screen.getByText("Return-Path").closest("details");
  expect(returnPath?.open).toBe(true);
  expect(within(returnPath as HTMLElement).getByText("bounce.example.net")).toBeTruthy();
  expect(within(returnPath as HTMLElement).getByText("mail.example.com")).toBeTruthy();
  const spf = screen.getByText("SPF").closest("details");
  expect(spf?.open).toBe(false);
  expect(screen.getByRole("heading", { level: 2, name: "Authentication" })).toBeTruthy();
  expect(screen.getByRole("heading", { level: 2, name: "Last check" })).toBeTruthy();
  expect(screen.getByText("expected mail.example.com")).toBeTruthy();
});

test("a missing record says nothing was found at its host", async () => {
  wrap(<DomainPage id="dom_02" />);
  await screen.findByText("Nothing at this host");
  const dmarc = screen
    .getAllByText("DMARC")
    .map((e) => e.closest("details"))
    .find(Boolean);
  expect(dmarc?.open).toBe(true);
  expect(within(dmarc as HTMLElement).getByText("Nothing at this host")).toBeTruthy();
});

test("Check DNS now runs a check and shows its time", async () => {
  wrap(<DomainPage id="dom_04" />);
  expect(await screen.findByText("Not checked yet")).toBeTruthy();
  vi.setSystemTime(new Date("2026-11-30T14:40:00Z"));
  fireEvent.click(screen.getByRole("button", { name: "Check DNS now" }));
  const at = await screen.findByText("14:40:00 UTC", { selector: "time" });
  expect(at.getAttribute("dateTime")).toBe("2026-11-30T14:40:00Z");
  expect(at.closest("p")?.textContent).toBe("Checked 14:40:00 UTC");
});

test("the host and value of a record copy themselves", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  wrap(<DomainPage id="dom_04" />);
  fireEvent.click(await screen.findByRole("button", { name: "afl1._domainkey" }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith("afl1._domainkey"));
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
