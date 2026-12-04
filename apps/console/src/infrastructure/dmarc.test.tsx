import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { Dmarc } from "./dmarc.tsx";
import { DomainPage } from "./domain.tsx";

fixClock();

test("lists who sends as each domain, whether it passes, and the reports", async () => {
  wrap(<Dmarc search={{}} onSearchChange={() => {}} />);
  const table = screen.getByRole("table", { name: "Sources" });
  const ours = (await within(table).findByText("198.51.100.20")).closest("tr");
  expect(ours?.textContent).toContain("This instance");
  expect(ours?.textContent).toMatch(/Passes 99\.\d%/);
  const spoofer = within(table).getByText("203.0.113.66").closest("tr");
  expect(spoofer?.textContent).toContain("Other");
  expect(spoofer?.textContent).toContain("Fails 0.0%");
  expect(screen.getByText("5 failing")).toBeTruthy();
  const reports = await screen.findByRole("table", { name: "Reports" });
  expect((await within(reports).findAllByText("google.com")).length).toBeGreaterThan(0);
  expect(within(reports).getAllByText("p=quarantine").length).toBeGreaterThan(0);
});

test("the range and the domain filter change the URL", async () => {
  const change = vi.fn();
  wrap(<Dmarc search={{ domain: "dom_03" }} onSearchChange={change} />);
  const table = screen.getByRole("table", { name: "Sources" });
  await within(table).findByText("198.51.100.23");
  expect(within(table).queryByText("198.51.100.20")).toBeNull();
  const remove = screen.getByRole("button", { name: /Remove/ });
  await waitFor(() => expect(remove.parentElement?.textContent).toContain("example.net"));
  fireEvent.click(screen.getByRole("button", { name: "30d" }));
  expect(change).toHaveBeenLastCalledWith({ window: "30d", domain: "dom_03" });
  fireEvent.click(remove);
  expect(change).toHaveBeenLastCalledWith({});
});

test("without reports, the page says how they arrive", async () => {
  wrap(<Dmarc search={{}} onSearchChange={() => {}} />, "empty");
  expect(await screen.findByText("No DMARC reports yet.")).toBeTruthy();
  expect(screen.queryByRole("table", { name: "Reports" })).toBeNull();
});

test("a domain links to its DMARC sources", async () => {
  wrap(<DomainPage id="dom_01" />);
  const link = await screen.findByRole("link", { name: "DMARC" });
  expect(link.getAttribute("href")).toBe("/infrastructure/dmarc?domain=dom_01");
});
