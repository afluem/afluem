import { ToastProvider } from "@afluem/react";
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import {
  approvedContent,
  getNewsletter as getMock,
  getNewsletterReport,
  resetNewsletters,
} from "../api/mock/newsletters.ts";
import { formatCount } from "../infrastructure/metric-model.ts";
import { createQueryClient } from "../queries.ts";
import type { NewsletterTab, RecipientsSearch } from "./messaging-model.ts";
import { NewsletterPage } from "./newsletter.tsx";
import { Recipients } from "./newsletter-recipients.tsx";

const log = () => logAt(new Date());
const getNewsletter = (id: string) => getMock(log(), id);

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
  const n = getNewsletter("nl_01");
  expect(within(panel).getByText("Active in 90 days")).toBeTruthy();
  expect(within(panel).getByRole("link", { name: formatCount(n.subscribers) })).toHaveProperty(
    "href",
    expect.stringContaining("/messaging/contacts?topic=Product+updates"),
  );
  expect(within(panel).getByText(formatCount(n.outside_segment))).toBeTruthy();
  expect(within(panel).getByText(formatCount(n.gets))).toBeTruthy();
  expect(n.subscribers - n.suppressed - n.outside_segment).toBe(n.gets);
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
  expect(within(list).getByText("{first_name} is empty for 947 people")).toBeTruthy();
  const tab = screen.getByRole("link", { name: /Checks/ });
  await waitFor(() => expect(tab.textContent).toContain("2"));
  const gets = formatCount(getNewsletter("nl_01").gets);
  expect(screen.getByText(`${gets} people, Product updates`)).toBeTruthy();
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

test("in each person's time zone shows the first and last send, and schedules in local time", async () => {
  const { onNavigate } = open("nl_01", "checks");
  const approve = await screen.findByRole("button", { name: "Approve and schedule" });
  const panel = screen.getByRole("complementary", { name: "Approval and sending" });
  expect(within(panel).queryByText("First send")).toBeNull();
  fireEvent.click(within(panel).getByRole("checkbox", { name: "In each person's time zone" }));
  expect(within(panel).getByRole("textbox", { name: "Date and time, local" })).toBeTruthy();
  expect(within(panel).getByText("12-01 22:00 UTC")).toBeTruthy();
  expect(within(panel).getByText("Australia/Sydney")).toBeTruthy();
  expect(within(panel).getByText("12-02 17:00 UTC")).toBeTruthy();
  expect(within(panel).getByText("America/Los_Angeles")).toBeTruthy();
  await waitFor(() => expect(approve).toHaveProperty("disabled", false));
  fireEvent.click(approve);
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/messaging/newsletters/nl_01"));
  expect(getNewsletter("nl_01")).toMatchObject({
    status: "scheduled",
    local_time: true,
    first_send_at: "2026-12-01T22:00:00Z",
  });
});

test("a newsletter scheduled in local time keeps its sends in the panel", async () => {
  open("nl_02", "checks");
  expect(await screen.findByText(/12-02 09:00 in each person's time zone/)).toBeTruthy();
  const panel = screen.getByRole("complementary", { name: "Approval and sending" });
  expect(within(panel).getByText("12-01 22:00 UTC")).toBeTruthy();
  expect(within(panel).getByText("12-02 17:00 UTC")).toBeTruthy();
  expect(within(panel).queryByRole("checkbox")).toBeNull();
});

test("Send now asks first, because sending cannot be undone", async () => {
  const { onNavigate } = open("nl_01", "checks");
  fireEvent.click(await screen.findByRole("button", { name: "Send now" }));
  const approve = screen.getByRole("button", { name: "Approve and send" });
  await waitFor(() => expect(approve).toHaveProperty("disabled", false));
  fireEvent.click(approve);
  const gets = formatCount(getNewsletter("nl_01").gets);
  const dialog = await screen.findByRole("dialog", { name: `Send to ${gets} people now?` });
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
  updateNewsletter(log(), "nl_08", { status: "in_review" }, new Date());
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
  const r = getNewsletterReport(log(), "nl_04");
  const [sent, delivered, bounced] = [r.sent, r.delivered, r.bounced].map(formatCount);
  expect(await screen.findByText(`${delivered} of ${sent}, ${bounced} bounced`)).toBeTruthy();
  expect(screen.getByText(`${formatCount(r.unsubscribed)}, from this topic`)).toBeTruthy();
  expect(screen.getAllByText(/vs last 10$/)).toHaveLength(2);
  expect(screen.getByText(`Sent 11-03 09:00 UTC to ${sent} people, Product updates`)).toBeTruthy();
  const links = screen.getByRole("table", { name: "Links" });
  expect(within(links).getByText("example.net/changelog")).toBeTruthy();
  const inboxes = screen.getByRole("table", { name: "Inboxes" });
  const gmail = r.providers.find((p) => p.provider.id === "gmail");
  expect(within(inboxes).getByText("Gmail").closest("tr")?.textContent).toContain(
    `${((gmail?.opened_rate ?? 0) * 100).toFixed(1)}%`,
  );
  expect(screen.getByText("Opened, no click")).toBeTruthy();
  expect(screen.getByText("Opened and clicked")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Messages" }).getAttribute("href")).toBe(
    "/infrastructure/messages?newsletter=nl_04",
  );
  expect(screen.getByRole("link", { name: "Recipients" }).getAttribute("href")).toBe(
    "/messaging/newsletters/nl_04/recipients",
  );
  expect(screen.queryByRole("link", { name: /Checks/ })).toBeNull();
});

test("Recipients offers each outcome with the report's count, and a row opens the contact", async () => {
  const onSearchChange = vi.fn();
  const renderRecipients = (search: RecipientsSearch) =>
    render(
      <QueryClientProvider client={createQueryClient()}>
        <Recipients id="nl_04" search={search} onSearchChange={onSearchChange} />
      </QueryClientProvider>,
    );
  renderRecipients({});
  const r = getNewsletterReport(log(), "nl_04");
  const table = screen.getByRole("table", { name: "Recipients" });
  await within(table).findAllByRole("link");
  expect(within(table).getAllByRole("link")[0]?.getAttribute("href")).toMatch(
    /^\/messaging\/contacts\/con_\d{6}$/,
  );
  expect(screen.getByText(`25 of ${formatCount(r.sent)}`)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Outcome" }));
  const opened = await screen.findByRole("menuitem", { name: /Opened/ });
  expect(opened.textContent).toContain(formatCount(r.opened));
  fireEvent.click(opened);
  expect(onSearchChange).toHaveBeenCalledWith({ outcome: "opened" });
  cleanup();
  renderRecipients({ outcome: "returned", page: 2 });
  expect(
    await screen.findByText(`${formatCount(r.bounced)} of ${formatCount(r.bounced)}`),
  ).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Remove Outcome filter" }));
  expect(onSearchChange).toHaveBeenLastCalledWith({});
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
