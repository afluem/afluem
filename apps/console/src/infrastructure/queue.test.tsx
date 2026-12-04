import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { QueuePage } from "./queue.tsx";

fixClock();

test("a provider's queue lists what waits, each message linked within that list", async () => {
  wrap(<QueuePage provider="microsoft_365" />);
  expect(await screen.findByRole("heading", { level: 1, name: /^Microsoft 365/ })).toBeTruthy();
  const list = await screen.findByRole("list", { name: "Messages waiting for Microsoft 365" });
  const link = (await within(list).findAllByRole("link"))[0];
  expect(link?.textContent).toMatch(/(\d+ attempts?, last \d{3}|Not attempted yet)/);
  expect(link?.getAttribute("href")).toMatch(
    /^\/infrastructure\/messages\/msg_\w+\?window=7d&status=deferred&provider=microsoft_365$/,
  );
  const replies = await screen.findByRole("table", { name: "4xx replies from Microsoft 365" });
  expect(await within(replies).findByText("421 4.7.28")).toBeTruthy();
});

test("a provider the instance does not send to says so", async () => {
  wrap(<QueuePage provider="nowhere" />);
  expect(await screen.findByText("This provider is not one the instance sends to.")).toBeTruthy();
});

test("Pause holds the provider and disables Retry now until Resume", async () => {
  wrap(<QueuePage provider="microsoft_365" />);
  const pause = await screen.findByRole("button", { name: "Pause" });
  await screen.findByRole("list", { name: "Messages waiting for Microsoft 365" });
  fireEvent.click(pause);
  expect(
    await screen.findByText(/^Microsoft 365 is paused since \d\d:\d\d:\d\d UTC\.$/),
  ).toBeTruthy();
  expect((screen.getByRole("button", { name: "Retry now" }) as HTMLButtonElement).disabled).toBe(
    true,
  );
  fireEvent.click(screen.getByRole("button", { name: "Resume" }));
  expect(await screen.findByRole("button", { name: "Pause" })).toBeTruthy();
});
