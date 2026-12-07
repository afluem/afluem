import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { QueuePage } from "./queue.tsx";

fixClock();

test("a mailbox's queue lists what waits, each message linked within that list", async () => {
  wrap(<QueuePage mailbox="outlook" />);
  expect(await screen.findByRole("heading", { level: 1, name: /^Outlook.com/ })).toBeTruthy();
  const list = await screen.findByRole("list", { name: "Messages waiting for Outlook.com" });
  const link = (await within(list).findAllByRole("link"))[0];
  expect(link?.textContent).toMatch(/(\d+ attempts?, last \d{3}|Not attempted yet)/);
  expect(link?.getAttribute("href")).toMatch(
    /^\/infrastructure\/messages\/[0-9a-f-]{36}\?window=7d&status=deferred&mailbox=outlook$/,
  );
  const replies = await screen.findByRole("table", { name: "4xx replies from Outlook.com" });
  expect(await within(replies).findByText("421 4.7.28")).toBeTruthy();
});

test("a mailbox the instance does not send to says so", async () => {
  wrap(<QueuePage mailbox="nowhere" />);
  expect(await screen.findByText("This mailbox is not one the instance sends to.")).toBeTruthy();
});

test("Pause holds the mailbox and disables Retry now until Resume", async () => {
  wrap(<QueuePage mailbox="outlook" />);
  const pause = await screen.findByRole("button", { name: "Pause" });
  await screen.findByRole("list", { name: "Messages waiting for Outlook.com" });
  fireEvent.click(pause);
  expect(
    await screen.findByText(/^Outlook.com is paused since \d\d:\d\d:\d\d UTC\.$/),
  ).toBeTruthy();
  expect((screen.getByRole("button", { name: "Retry now" }) as HTMLButtonElement).disabled).toBe(
    true,
  );
  fireEvent.click(screen.getByRole("button", { name: "Resume" }));
  expect(await screen.findByRole("button", { name: "Pause" })).toBeTruthy();
});
