import { screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { Queues } from "./queues.tsx";

fixClock();

const renderQueues = (scenario?: string) => wrap(<Queues />, scenario);

test("shows what waits now by provider and age, and the rate against each limit", async () => {
  renderQueues();
  expect(screen.getByRole("heading", { level: 1, name: "Queues" })).toBeTruthy();
  const ages = await screen.findByRole("region", { name: "Messages in queue by provider and age" });
  expect(await within(ages).findByRole("rowheader", { name: "Microsoft 365" })).toBeTruthy();
  const limits = screen.getByRole("table", { name: "Sending rate against provider limit" });
  expect(await within(limits).findByText("Microsoft 365")).toBeTruthy();
  expect(screen.getByText(/Microsoft 365 is deferring 1 in/)).toBeTruthy();
});

test("says when nothing is waiting", async () => {
  renderQueues("empty");
  expect(await screen.findByText("Nothing is waiting.")).toBeTruthy();
});

test("names what did not load", async () => {
  renderQueues("error");
  expect(await screen.findByText("Queues did not load.")).toBeTruthy();
});
