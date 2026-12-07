import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { Overview } from "./overview.tsx";

fixClock();

function renderOverview(scenario?: string) {
  const onWindowChange = vi.fn();
  wrap(<Overview window="24h" onWindowChange={onWindowChange} />, scenario);
  return { onWindowChange };
}

test("a finding about a provider connection opens the connection", async () => {
  renderOverview();
  const title = await screen.findByText(
    "Amazon SES 123456789012 eu-west-1 is in the Amazon SES sandbox",
  );
  expect(title.closest("a")?.getAttribute("href")).toBe(
    "/settings/providers/00000001-0000-7000-8000-0000000000b1",
  );
});

test("a mailbox finding leads the page and opens its queue", async () => {
  renderOverview();
  const lead = await screen.findByText(/^Outlook.com is deferring 1 in \d+ attempts$/);
  expect(
    within(screen.getByRole("list", { name: "Setup to fix" })).queryByText(lead.textContent ?? ""),
  ).toBeNull();
  expect(screen.getByRole("link", { name: "Open queue" }).getAttribute("href")).toBe(
    "/infrastructure/queues/outlook",
  );
});

test("shows the counts, sources, findings and replies of the window", async () => {
  renderOverview();
  expect(screen.getByRole("heading", { level: 1, name: "Overview" })).toBeTruthy();
  expect(await screen.findByText("Return-Path CNAME does not match")).toBeTruthy();
  expect(
    await screen.findByText(/^The replies other than 250, last 24 hours; [\d,]+ were accepted\.$/),
  ).toBeTruthy();
  const replies = screen.getByRole("table", { name: "Top reply codes" });
  expect(within(replies).queryByText("Accepted")).toBeNull();
  expect(await within(replies).findByText("421 4.7.28")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Sources" }));
  const sources = await screen.findByRole("list", { name: "Sources" });
  const billing = (await within(sources).findByText("prod-billing")).closest("a");
  expect(billing?.getAttribute("href")).toBe(
    "/infrastructure/messages?window=24h&source=00000001-0000-7000-8000-0000000000a1",
  );
  expect(billing?.textContent).toMatch(/API key, [\d.]+% delivered, [\d.]+% returned/);
  expect(screen.getByRole("figure", { name: /Messages per hour, last 24 hours/ })).toBeTruthy();
});

test("asks for another window from the range control", async () => {
  const { onWindowChange } = renderOverview();
  fireEvent.click(screen.getByRole("button", { name: "7d" }));
  expect(onWindowChange).toHaveBeenCalledWith("7d");
});

test("names what did not load and the answer of the API", async () => {
  renderOverview("error");
  expect(await screen.findByText("The overview did not load.")).toBeTruthy();
  expect(
    screen.getByText(/Nothing was changed. The API answered 503: The database did not answer/),
  ).toBeTruthy();
  expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
});

test("says when the window has no mail and nothing needs attention", async () => {
  renderOverview("empty");
  expect(await screen.findByText("No mail in this window.")).toBeTruthy();
  expect(screen.getByText("Nothing needs attention.")).toBeTruthy();
  expect(screen.getByText("No replies in this window.")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Sources" }));
  expect(await screen.findAllByText("No mail in this window.")).toHaveLength(2);
});

test("a new instance shows the steps to its first email and the docs, not empty charts", async () => {
  renderOverview("first-run");
  const setup = await screen.findByRole("region", { name: "Set up sending" });
  expect(within(setup).getByText("1 of 6 done")).toBeTruthy();
  expect(within(setup).getByText("Instance mail.example.com")).toBeTruthy();
  expect(within(setup).getByRole("link", { name: "IPs and pools" }).getAttribute("href")).toBe(
    "/infrastructure/ips",
  );
  expect(within(setup).getByRole("link", { name: "API keys" }).getAttribute("href")).toBe(
    "/settings/api-keys",
  );
  expect(within(setup).queryByRole("button", { name: "Send test" })).toBeNull();
  expect(screen.getByRole("link", { name: /^Quickstart/ }).getAttribute("target")).toBe("_blank");
  expect(screen.queryByRole("list", { name: "Sources" })).toBeNull();
  expect(screen.queryByText("No mail in this window.")).toBeNull();
});

test("a set-up instance with no mail in 7 days keeps its overview under the last step", async () => {
  renderOverview("empty");
  const setup = await screen.findByRole("region", { name: "Set up sending" });
  expect(within(setup).getByText("5 of 6 done")).toBeTruthy();
  expect(within(setup).getByRole("button", { name: "Send test" })).toBeTruthy();
  expect(await screen.findByText("No mail in this window.")).toBeTruthy();
});

test("a sentence answers whether mail leaves before any number", async () => {
  renderOverview();
  expect(await screen.findByText("Mail is leaving, except to Outlook.com.")).toBeTruthy();
  expect(screen.getByText(/^\d[\d,]* messages? waits?, the oldest for /)).toBeTruthy();
  const mailboxes = await screen.findByRole("list", { name: "Mailboxes" });
  expect(within(mailboxes).getByText("Outlook.com").closest("a")?.getAttribute("href")).toBe(
    "/infrastructure/queues/outlook",
  );
  expect(
    within(mailboxes)
      .getByRole("link", { name: /All queues/ })
      .getAttribute("href"),
  ).toBe("/infrastructure/queues");
});

test("the live state pauses and resumes the updates", async () => {
  renderOverview();
  const live = await screen.findByRole("button", { name: /^Live, updated / });
  expect(live.getAttribute("aria-pressed")).toBe("true");
  fireEvent.click(live);
  const paused = await screen.findByRole("button", { name: /^Paused, \d\d:\d\d:\d\d$/ });
  expect(paused.getAttribute("aria-pressed")).toBe("false");
  fireEvent.click(paused);
  expect(await screen.findByRole("button", { name: /^Live, updated / })).toBeTruthy();
});
