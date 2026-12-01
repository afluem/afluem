import { ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import { getNewsletter, resetNewsletters } from "../api/mock/newsletters.ts";
import { createQueryClient } from "../queries.ts";
import { Journeys, Review, Templates, Topics } from "./pages.tsx";
import { TemplatePick } from "./template-pick.tsx";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
  resetNewsletters();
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

test("Review lists the newsletters in review, each opening its checks", async () => {
  wrap(<Review />);
  const table = screen.getByRole("table", { name: "In review" });
  const link = await within(table).findByRole("link", { name: "November product update" });
  expect(link.getAttribute("href")).toBe("/messaging/newsletters/nl_01/checks");
  expect(within(table).getAllByRole("row")).toHaveLength(2);
});

test("Topics lists each topic with its subscribers and newsletters sent", async () => {
  wrap(<Topics />);
  const table = screen.getByRole("table", { name: "Topics" });
  const row = (await within(table).findByText("Product updates")).closest("tr");
  expect(row?.textContent).toContain("15,541");
  expect(row?.textContent).toContain("11-03 09:00");
  expect(within(table).getByRole("link", { name: "Product updates" }).getAttribute("href")).toBe(
    "/messaging/contacts?topic=Product+updates",
  );
  expect(within(table).getByText("Offers").closest("tr")?.textContent).toContain("12,880");
  expect(within(table).getByText("Tips").closest("tr")?.textContent).toContain("9,212");
  expect(within(table).getByText("Events").closest("tr")?.textContent).toContain("4,120");
});

test("Templates lists the ready ones and the workspace's own", async () => {
  wrap(<Templates />);
  const table = screen.getByRole("table", { name: "Templates" });
  const row = (await within(table).findByText("Product update")).closest("tr");
  expect(row?.textContent).toContain("Logo, Heading, Text, Item x 3, Button");
  expect(within(table).getAllByText("Yours")).toHaveLength(3);
});

test("Journeys has none yet", () => {
  wrap(<Journeys />);
  expect(screen.getByText("No journeys yet.")).toBeTruthy();
});

test("the template pick shows each template's blocks and brand, and Use makes the draft", async () => {
  const onNavigate = vi.fn();
  wrap(<TemplatePick search={{}} onNavigate={onNavigate} />);
  const group = await screen.findByRole("group", { name: "Template" });
  expect(await within(group).findByText("What shipped, one block per change")).toBeTruthy();
  expect(within(group).getAllByRole("radio")).toHaveLength(9);
  const tabs = screen.getByRole("navigation", { name: "Templates" });
  expect(within(tabs).getByRole("link", { name: /Ready to use/ }).textContent).toContain("8");
  expect(within(tabs).getByRole("link", { name: /Yours/ }).textContent).toContain("3");
  const panel = screen.getByRole("complementary", { name: "Product update" });
  expect(within(panel).getByText("Item x 3")).toBeTruthy();
  expect(await within(panel).findByText("acme-logo.png")).toBeTruthy();
  expect(within(panel).getByText("8 of 22")).toBeTruthy();

  fireEvent.click(within(group).getByRole("radio", { name: /Offer/ }));
  expect(screen.getByRole("complementary", { name: "Offer" })).toBeTruthy();
  fireEvent.click(screen.getByRole("switch", { name: /Draft from the changelog/ }));
  fireEvent.click(screen.getByRole("button", { name: "Use Offer" }));
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/messaging/newsletters/nl_15"));
  expect(getNewsletter(logAt(new Date()), "nl_15")).toMatchObject({
    topic: "Offers",
    drafted_by: "Ana Souza",
    template: { id: "offer" },
  });
});

test("Yours lists the templates the workspace saved", async () => {
  wrap(<TemplatePick search={{ tab: "yours" }} onNavigate={() => {}} />);
  const group = await screen.findByRole("group", { name: "Template" });
  await within(group).findByText("Acme monthly");
  expect(within(group).getAllByRole("radio")).toHaveLength(3);
});
