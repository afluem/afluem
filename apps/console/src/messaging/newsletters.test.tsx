import { ShortcutsProvider, ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import { resetJourneys } from "../api/mock/journeys.ts";
import { getNewsletter, getNewsletterReport, resetNewsletters } from "../api/mock/newsletters.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { createQueryClient } from "../queries.ts";
import { NewDialog, NewProvider } from "./new.tsx";
import { Newsletters } from "./newsletters.tsx";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
  resetJourneys();
  resetNewsletters();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const wrap = (node: React.ReactNode) =>
  render(
    <QueryClientProvider client={createQueryClient()}>
      <ShortcutsProvider defaultEnabled>
        <ToastProvider>{node}</ToastProvider>
      </ShortcutsProvider>
    </QueryClientProvider>,
  );

test("lists every newsletter with its author, audience and results", async () => {
  wrap(<Newsletters search={{}} />);
  const table = screen.getByRole("table", { name: "Newsletters" });
  const november = await within(table).findByRole("link", { name: "November product update" });
  expect(november.getAttribute("href")).toBe("/messaging/newsletters/nl_01");
  expect(november.closest("tr")?.textContent).toContain(
    "Drafted by the agent, edited by Ana Souza",
  );
  expect(november.closest("tr")?.textContent).toContain("In review");
  const log = logAt(new Date());
  const gets = formatCount(getNewsletter(log, "nl_01").gets);
  expect(november.closest("tr")?.textContent).toContain(`${gets} people`);
  const october = within(table).getByRole("link", { name: "October product update" });
  expect(october.getAttribute("href")).toBe("/messaging/newsletters/nl_04/report");
  const row = october.closest("tr");
  const r = getNewsletterReport(log, "nl_04");
  expect(row?.textContent).toContain("Drafted by the agent, approved by Tiago Ferraz");
  expect(row?.textContent).toContain("11-03 09:00");
  expect(row?.textContent).toContain(`${formatCount(r.sent)} people`);
  expect(row?.textContent).toContain(`${(r.delivered_rate * 100).toFixed(1)}%`);
  expect(row?.textContent).toContain(`${(r.opened_rate * 100).toFixed(1)}%`);
  const offer = within(table).getByRole("link", { name: "30% off annual plans until Dec 5" });
  expect(offer.closest("tr")?.textContent).toContain("12-01 22:00to 12-02 17:00");
  expect(within(table).getAllByRole("row")).toHaveLength(15);
});

test("the tabs count each status and link to it; a status tab keeps only that status", async () => {
  wrap(<Newsletters search={{ status: "draft" }} />);
  const table = screen.getByRole("table", { name: "Newsletters" });
  await within(table).findByRole("link", { name: "December roadmap" });
  expect(within(table).getAllByRole("row")).toHaveLength(4);
  const tabs = screen.getByRole("navigation", { name: "Newsletters" });
  const drafts = within(tabs).getByRole("link", { name: /Drafts/ });
  expect(drafts.getAttribute("href")).toBe("/messaging/newsletters?status=draft");
  expect(drafts.getAttribute("aria-current")).toBe("page");
  expect(drafts.textContent).toContain("3");
  expect(within(tabs).getByRole("link", { name: /Sent/ }).textContent).toContain("9");
});

test("the metrics cover the newsletters sent in the last 30 days", async () => {
  wrap(<Newsletters search={{}} />);
  expect(await screen.findByText(/^4 newsletters, [\d,]+ unsubscribed$/)).toBeTruthy();
  expect(screen.getByText("Sent, 30 days")).toBeTruthy();
});

test("New opens the dialog that asks for the kind", async () => {
  wrap(
    <NewProvider onNavigate={() => {}}>
      <Newsletters search={{}} />
    </NewProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "New" }));
  const dialog = await screen.findByRole("dialog", { name: "New" });
  expect(within(dialog).getByRole("radio", { name: /Newsletter/ })).toBeTruthy();
  expect(
    within(dialog).getByText("Emails that follow an event, with waits and conditions"),
  ).toBeTruthy();
});

test("C opens New, and a newsletter goes on to the templates", async () => {
  const onNavigate = vi.fn();
  wrap(
    <NewProvider onNavigate={onNavigate}>
      <p>page</p>
    </NewProvider>,
  );
  fireEvent.keyDown(document.body, { key: "c" });
  const dialog = await screen.findByRole("dialog", { name: "New" });
  fireEvent.click(within(dialog).getByRole("button", { name: "Choose a template" }));
  expect(onNavigate).toHaveBeenCalledWith("/messaging/newsletters/new");
});

test("a journey opens the new journey page", async () => {
  const onNavigate = vi.fn();
  wrap(<NewDialog open onOpenChange={() => {}} onNavigate={onNavigate} />);
  const dialog = await screen.findByRole("dialog", { name: "New" });
  fireEvent.click(within(dialog).getByRole("radio", { name: /Journey/ }));
  fireEvent.click(within(dialog).getByRole("button", { name: "Continue" }));
  expect(onNavigate).toHaveBeenCalledWith("/messaging/journeys/new");
});

test("asking the agent for a journey builds a draft and opens it", async () => {
  const onNavigate = vi.fn();
  wrap(<NewDialog open onOpenChange={() => {}} onNavigate={onNavigate} />);
  const dialog = await screen.findByRole("dialog", { name: "New" });
  fireEvent.click(within(dialog).getByRole("radio", { name: /Journey/ }));
  const field = within(dialog).getByRole("textbox", { name: "Ask the agent to draft it" });
  fireEvent.change(field, { target: { value: "Win back the trials that canceled" } });
  fireEvent.keyDown(field, { key: "Enter" });
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/messaging/journeys/jrn_05"), {
    timeout: 3000,
  });
});

test("asking the agent drafts a newsletter and opens its editor", async () => {
  const onNavigate = vi.fn();
  wrap(<NewDialog open onOpenChange={() => {}} onNavigate={onNavigate} />);
  const dialog = await screen.findByRole("dialog", { name: "New" });
  const field = within(dialog).getByRole("textbox", { name: "Ask the agent to draft it" });
  fireEvent.change(field, {
    target: { value: "Write the December product update from the changelog" },
  });
  fireEvent.keyDown(field, { key: "Enter" });
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/messaging/newsletters/nl_15"), {
    timeout: 3000,
  });
});
