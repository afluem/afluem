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
  expect(link?.getAttribute("href")).toBe(
    "/infrastructure/domains/00000001-0000-7000-8000-0000000000d0",
  );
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
  wrap(<DomainPage id="00000001-0000-7000-8000-0000000000d0" />);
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
  wrap(<DomainPage id="00000002-0000-7000-8000-0000000000d0" />);
  await screen.findAllByText("Nothing at this host");
  const dmarc = screen
    .getAllByText("DMARC")
    .map((e) => e.closest("details"))
    .find(Boolean);
  expect(dmarc?.open).toBe(true);
  expect(within(dmarc as HTMLElement).getByText("Nothing at this host")).toBeTruthy();
});

test("Check DNS now runs a check and shows its time", async () => {
  wrap(<DomainPage id="00000004-0000-7000-8000-0000000000d0" />);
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
  wrap(<DomainPage id="00000004-0000-7000-8000-0000000000d0" />);
  fireEvent.click(await screen.findByRole("button", { name: "afl1._domainkey" }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith("afl1._domainkey"));
});

test("an unknown domain says so", async () => {
  wrap(<DomainPage id="00000063-0000-7000-8000-0000000000d0" />);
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
  await waitFor(() =>
    expect(opened).toHaveBeenCalledWith(
      expect.stringMatching(/^[0-9a-f]{8}-0000-7000-8000-0000000000d0$/),
    ),
  );
});

test("tracking turns on at once, asks for its CNAME and moves to another subdomain on Save", async () => {
  wrap(<DomainPage id="00000003-0000-7000-8000-0000000000d0" />);
  const section = (
    await screen.findByRole("heading", { level: 2, name: "Open and click tracking" })
  ).closest("section") as HTMLElement;
  expect(within(section).getByText("Active")).toBeTruthy();
  expect(
    within(section).getByRole("link", { name: "How tracking works" }).getAttribute("href"),
  ).toBe("/docs/guides/tracking/");
  const opens = within(section).getByRole("switch", { name: /Track opens/ });
  expect(opens.getAttribute("aria-checked") ?? String((opens as HTMLInputElement).checked)).toBe(
    "false",
  );
  fireEvent.click(opens);
  await waitFor(() =>
    expect(
      (within(section).getByRole("switch", { name: /Track opens/ }) as HTMLInputElement).checked,
    ).toBe(true),
  );
  const input = within(section).getByRole("textbox", { name: "Tracking subdomain" });
  fireEvent.change(input, { target: { value: "go" } });
  fireEvent.click(within(section).getByRole("button", { name: "Save" }));
  expect(await within(section).findByText("Waiting for DNS")).toBeTruthy();
  expect(within(section).getByText(/untracked until go\.example\.net/)).toBeTruthy();
  const record = screen.getByText("Tracking").closest("details") as HTMLDetailsElement;
  expect(record.open).toBe(true);
  expect(within(record).getByText("go")).toBeTruthy();
  fireEvent.change(input, { target: { value: "not.one" } });
  fireEvent.click(within(section).getByRole("button", { name: "Save" }));
  expect(await within(section).findByText("Tracking did not change.")).toBeTruthy();
});
