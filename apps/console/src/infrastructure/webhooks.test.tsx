import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import { listWebhookDeliveries } from "../api/mock/webhooks.ts";
import { createQueryClient } from "../queries.ts";
import { WebhookPage } from "./webhook.tsx";
import { WebhookDeliveryPage } from "./webhook-delivery.tsx";
import { Webhooks } from "./webhooks.tsx";

const NOW = new Date("2026-11-30T14:37:12Z");

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(NOW);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const wrap = (node: React.ReactNode) =>
  render(<QueryClientProvider client={createQueryClient()}>{node}</QueryClientProvider>);

test("lists each endpoint, linked to its page", async () => {
  wrap(<Webhooks />);
  const table = screen.getByRole("table", { name: "Webhooks" });
  const row = (await within(table).findByText("https://crm.example.net/hooks/afluem")).closest(
    "tr",
  );
  expect(row?.textContent).toContain("Disabled");
  expect(row?.querySelector("a")?.getAttribute("href")).toBe("/infrastructure/webhooks/wh_02");
});

test("an endpoint shows its deliveries and settings, filtered by status", async () => {
  wrap(<WebhookPage id="wh_01" search={{ status: ["retrying"] }} onSearchChange={() => {}} />);
  const table = screen.getByRole("table", { name: "Deliveries" });
  await within(table).findAllByText("Retrying");
  expect(within(table).queryByText("Delivered")).toBeNull();
  expect(screen.getByText("5 tries over 24h")).toBeTruthy();
  expect(screen.getByText("whsec_...3kQe")).toBeTruthy();
});

test("a delivery shows its attempts, the request and the response", async () => {
  const id =
    listWebhookDeliveries(logAt(NOW), "wh_01", { status: ["retrying"], limit: 1 }).data[0]?.id ??
    "";
  wrap(<WebhookDeliveryPage id="wh_01" deliveryId={id} />);
  expect(await screen.findByText("Attempt 1: 503")).toBeTruthy();
  expect(screen.getByText(/^Request, attempt \d$/)).toBeTruthy();
  expect(screen.getByText(/^Response, 503 in/)).toBeTruthy();
});

test("an unknown delivery says so", async () => {
  wrap(<WebhookDeliveryPage id="wh_01" deliveryId="whd_01NOPED" />);
  expect(await screen.findByText("This delivery is not in the last 24 hours.")).toBeTruthy();
});
