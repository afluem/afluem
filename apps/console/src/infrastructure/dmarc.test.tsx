import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { Dmarc } from "./dmarc.tsx";
import { DomainPage } from "./domain.tsx";

fixClock();

test("opens on the non-compliant senders, each opening to its addresses and what to fix", async () => {
  wrap(<Dmarc search={{}} onSearchChange={() => {}} />);
  const table = screen.getByRole("table", { name: "Sources" });
  const workspace = (await within(table).findByText("Google")).closest("tr");
  expect(workspace?.textContent).toContain("Known sender google.com");
  const tabs = screen.getByRole("navigation", { name: "DMARC result" });
  expect(
    within(tabs)
      .getByRole("link", { name: /Threat/ })
      .getAttribute("href"),
  ).toBe("/infrastructure/dmarc?tab=threat");
  expect(
    within(tabs)
      .getByRole("link", { name: /Non-compliant/ })
      .getAttribute("aria-current"),
  ).toBe("page");
  expect(within(table).getByText("SendGrid")).toBeTruthy();
  expect(within(table).queryByText("203.0.113.66")).toBeNull();
  fireEvent.click(within(table).getByRole("button", { name: /Show addresses of google/i }));
  expect(within(table).getByText("209.85.220.41")).toBeTruthy();
  expect(within(table).getByText("mail-sor-f41.google.com")).toBeTruthy();
  expect(
    within(table).getByText(/Turn on DKIM for example.com in the Google Workspace/),
  ).toBeTruthy();
  expect(screen.getByText("Failing from unknown sources").closest("div")?.textContent).toContain(
    "2 sources",
  );
  const reports = await screen.findByRole("table", { name: "Reports" });
  expect((await within(reports).findAllByText("google.com")).length).toBeGreaterThan(0);
});

test("the threat tab lists unknown addresses, and the ranking follows the view", async () => {
  wrap(<Dmarc search={{ tab: "threat", view: "domain" }} onSearchChange={() => {}} />);
  const table = screen.getByRole("table", { name: "Sources" });
  expect(await within(table).findByText("203.0.113.66")).toBeTruthy();
  expect(within(table).queryByText("SendGrid")).toBeNull();
  fireEvent.click(within(table).getByRole("button", { name: "Show addresses of 203.0.113.66" }));
  expect(within(table).getByText(/No sender in the catalog matches/)).toBeTruthy();
  const ranked = screen.getByRole("list", { name: "Messages by domain" });
  expect(within(ranked).getByText("example.com")).toBeTruthy();
});

test("the domain and the window change the URL, and a choice closes its menu", async () => {
  const change = vi.fn();
  wrap(
    <Dmarc search={{ domain: "00000003-0000-7000-8000-0000000000d0" }} onSearchChange={change} />,
  );
  const table = screen.getByRole("table", { name: "Sources" });
  await waitFor(() => expect(within(table).queryByText("SendGrid")).toBeNull());
  fireEvent.click(screen.getByRole("button", { name: /Last 7 days/ }));
  fireEvent.click(await screen.findByRole("menuitemradio", { name: "Last 30 days" }));
  expect(change).toHaveBeenLastCalledWith({
    window: "30d",
    domain: "00000003-0000-7000-8000-0000000000d0",
  });
  await waitFor(() =>
    expect(screen.queryByRole("menuitemradio", { name: "Last 30 days" })).toBeNull(),
  );
});

test("without reports, the page says how they arrive", async () => {
  wrap(<Dmarc search={{}} onSearchChange={() => {}} />, "empty");
  expect(await screen.findByText("No DMARC reports yet.")).toBeTruthy();
  expect(screen.queryByRole("table", { name: "Reports" })).toBeNull();
});

test("a domain links to its DMARC sources", async () => {
  wrap(<DomainPage id="00000001-0000-7000-8000-0000000000d0" />);
  const link = await screen.findByRole("link", { name: "DMARC" });
  expect(link.getAttribute("href")).toBe(
    "/infrastructure/dmarc?domain=00000001-0000-7000-8000-0000000000d0",
  );
});
