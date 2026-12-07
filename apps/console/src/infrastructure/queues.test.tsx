import { screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { ApiError, api } from "../api/index.ts";
import { fixClock, wrap } from "../testing.tsx";
import { Queues } from "./queues.tsx";

fixClock();

afterEach(() => {
  vi.restoreAllMocks();
});

const renderQueues = (scenario?: string) => wrap(<Queues />, scenario);

test("shows what waits now by mailbox and age, and the rate of each", async () => {
  renderQueues();
  expect(screen.getByRole("heading", { level: 1, name: "Queues" })).toBeTruthy();
  const ages = await screen.findByRole("region", { name: "Messages in queue by mailbox and age" });
  expect(await within(ages).findByRole("rowheader", { name: "Outlook.com" })).toBeTruthy();
  const mailboxes = screen.getByRole("list", { name: "Mailboxes" });
  const row = within(mailboxes).getByText("Outlook.com").closest("a");
  expect(row?.getAttribute("href")).toBe("/infrastructure/queues/outlook");
  expect(row?.textContent).toMatch(/\d+ waiting, oldest over .+Waiting[\d.]+\/min/);
  expect(screen.getByText(/^\d+ messages wait for \d+ mailboxes$/)).toBeTruthy();
  expect(screen.getByText(/Outlook.com is deferring 1 in/)).toBeTruthy();
});

test("says when nothing is waiting", async () => {
  renderQueues("empty");
  expect(await screen.findByText("Nothing is waiting")).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Messages in queue by mailbox and age" })).toBeNull();
});

test("names what did not load", async () => {
  renderQueues("error");
  expect(await screen.findByText("Queues did not load.")).toBeTruthy();
});

test("a rate limit longer than the console waits out says when to try again", async () => {
  vi.spyOn(api, "getStatsQueue").mockRejectedValue(
    new ApiError(429, "too many requests", { code: "rate_limited", retryAfter: 120 }),
  );
  renderQueues();
  expect(await screen.findByText("Queues did not load.")).toBeTruthy();
  expect(
    screen.getByText(
      "Nothing was changed. The API answered 429: too many requests. Try again in 2 minutes.",
    ),
  ).toBeTruthy();
});
