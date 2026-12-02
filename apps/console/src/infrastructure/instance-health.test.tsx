import { screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { InstanceHealth } from "./instance-health.tsx";

fixClock();

test("the sidebar foot shows the listeners, the queue and the database size", async () => {
  wrap(<InstanceHealth />);
  expect(await screen.findByText("mail.example.com")).toBeTruthy();
  expect(screen.getByText("Database").nextSibling?.textContent).toBe("1840 MB");
  expect(screen.getByText("Queue")).toBeTruthy();
  expect(screen.queryByText(/available/)).toBeNull();
});

test("a newer release shows under the state", async () => {
  wrap(<InstanceHealth />, "update");
  expect(await screen.findByText("v0.2.0 available")).toBeTruthy();
});
