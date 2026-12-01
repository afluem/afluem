import { ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { approvedContent, getNewsletter, resetNewsletters } from "../api/mock/newsletters.ts";
import { createQueryClient } from "../queries.ts";
import type { NewsletterTab } from "./messaging-model.ts";
import { NewsletterPage } from "./newsletter.tsx";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-30T14:37:12Z"));
  resetNewsletters();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function open(id: string, tab: NewsletterTab) {
  const onNavigate = vi.fn();
  render(
    <QueryClientProvider client={createQueryClient()}>
      <ToastProvider>
        <NewsletterPage id={id} tab={tab} onNavigate={onNavigate} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { onNavigate };
}

test("Content shows the inbox line, each block with its author and who gets it", async () => {
  open("nl_01", "content");
  expect(await screen.findByText("What changed in November, {first_name}")).toBeTruthy();
  expect(screen.getByRole("heading", { level: 1, name: "November product update" })).toBeTruthy();
  expect(screen.getByText("Saved 14:41")).toBeTruthy();
  expect(await screen.findByText("Import a list in a minute.")).toBeTruthy();
  const panel = screen.getByRole("complementary", { name: "Newsletter settings" });
  expect(within(panel).getByText("Active in 90 days")).toBeTruthy();
  expect(within(panel).getByText("12,203")).toBeTruthy();
  expect(within(panel).getByText("Verified")).toBeTruthy();
  expect(within(panel).getByText("Agent, 4 blocks")).toBeTruthy();
  expect(within(panel).getByText("Ana Souza, 1 block")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Review" }).getAttribute("href")).toBe(
    "/messaging/newsletters/nl_01/checks",
  );
});

test("Checks lists what to improve first, with the count on its tab", async () => {
  open("nl_01", "checks");
  const list = await screen.findByRole("region", { name: "Checks" });
  expect(await within(list).findByText("Send from a subdomain")).toBeTruthy();
  const groups = within(list)
    .getAllByRole("heading", { level: 3 })
    .map((h) => h.textContent);
  expect(groups).toEqual([
    "To improve 2 checks",
    "Content 5 checks",
    "Links and images 7 checks",
    "Law 2 checks",
    "Deliverability 6 checks",
  ]);
  expect(within(list).getByText("{first_name} is empty for 1,912 people")).toBeTruthy();
  const tab = screen.getByRole("link", { name: /Checks/ });
  await waitFor(() => expect(tab.textContent).toContain("2"));
  expect(screen.getByText("12,203 people, Product updates")).toBeTruthy();
  const panel = screen.getByRole("complementary", { name: "Approval and sending" });
  expect(within(panel).getByText("Waiting")).toBeTruthy();
  expect(within(panel).getByText("Agent drafted it from the changelog")).toBeTruthy();
});

test("Set fallback fixes the merge field and the count goes down", async () => {
  open("nl_01", "checks");
  fireEvent.click(await screen.findByRole("button", { name: "Set fallback" }));
  expect(await screen.findByText("{first_name} has a fallback")).toBeTruthy();
  await waitFor(() =>
    expect(screen.getByRole("link", { name: /Checks/ }).textContent).toContain("1"),
  );
});

test("Approve and schedule schedules it at the time in the field", async () => {
  const { onNavigate } = open("nl_01", "checks");
  const approve = await screen.findByRole("button", { name: "Approve and schedule" });
  expect(screen.getByRole("textbox", { name: "Date and time, UTC" })).toHaveProperty(
    "value",
    "2026-12-02 09:00",
  );
  await waitFor(() => expect(approve).toHaveProperty("disabled", false));
  fireEvent.click(approve);
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/messaging/newsletters/nl_01"));
  expect(getNewsletter("nl_01")).toMatchObject({
    status: "scheduled",
    send_at: "2026-12-02T09:00:00Z",
  });
  const content = approvedContent("nl_01");
  expect(content?.version).toBe(getNewsletter("nl_01").version);
  expect(content?.html).toContain("Import a list in a minute.");
  expect(content?.html).toContain('href="{unsubscribe_url}"');
  expect(content?.text).toContain("You get this because you subscribed to Product updates.");
});

test("Send now asks first, because sending cannot be undone", async () => {
  const { onNavigate } = open("nl_01", "checks");
  fireEvent.click(await screen.findByRole("button", { name: "Send now" }));
  const approve = screen.getByRole("button", { name: "Approve and send" });
  await waitFor(() => expect(approve).toHaveProperty("disabled", false));
  fireEvent.click(approve);
  const dialog = await screen.findByRole("dialog", { name: "Send to 12,203 people now?" });
  expect(within(dialog).getByText("Sending cannot be undone.")).toBeTruthy();
  expect(getNewsletter("nl_01").status).toBe("in_review");
  fireEvent.click(within(dialog).getByRole("button", { name: "Send now" }));
  await waitFor(() =>
    expect(onNavigate).toHaveBeenCalledWith("/messaging/newsletters/nl_01/report"),
  );
  expect(getNewsletter("nl_01").status).toBe("sent");
});

test("a failed check blocks approval", async () => {
  const { updateNewsletter } = await import("../api/mock/newsletters.ts");
  updateNewsletter("nl_08", { status: "in_review" }, new Date());
  open("nl_08", "checks");
  expect(await screen.findByText("Subject is empty")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Approve and schedule" })).toHaveProperty(
    "disabled",
    true,
  );
});

test("a draft asks for a review from its checks", async () => {
  open("nl_03", "checks");
  fireEvent.click(await screen.findByRole("button", { name: "Request review" }));
  await waitFor(() => expect(getNewsletter("nl_03").status).toBe("in_review"));
});

test("a sent newsletter opens its report: rates against the last 10, links and inboxes", async () => {
  open("nl_04", "report");
  expect(await screen.findByText("15,402 of 15,448, 46 bounced")).toBeTruthy();
  expect(screen.getByText("28, from this topic")).toBeTruthy();
  expect(screen.getAllByText(/vs last 10$/)).toHaveLength(2);
  expect(screen.getByText("Sent 11-03 09:00 UTC to 15,448 people, Product updates")).toBeTruthy();
  const links = screen.getByRole("table", { name: "Links" });
  expect(within(links).getByText("example.net/changelog")).toBeTruthy();
  const inboxes = screen.getByRole("table", { name: "Inboxes" });
  expect(within(inboxes).getByText("Gmail").closest("tr")?.textContent).toContain("52.0%");
  expect(screen.getByRole("link", { name: "Messages" }).getAttribute("href")).toBe(
    "/infrastructure/messages",
  );
  expect(screen.queryByRole("link", { name: /Checks/ })).toBeNull();
});

test("Plain text and HTML render the blocks with the brand", async () => {
  open("nl_01", "plain-text");
  expect(await screen.findByText(/Import a list in a minute\./)).toBeTruthy();
  cleanup();
  open("nl_01", "html");
  expect(await screen.findByText(/<!DOCTYPE html/)).toBeTruthy();
});

test("an unknown newsletter says so", async () => {
  open("nl_99", "content");
  expect(await screen.findByText("This newsletter is not in this workspace.")).toBeTruthy();
});
