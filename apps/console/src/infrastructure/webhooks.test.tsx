import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import { listWebhookDeliveries, listWebhooks, resetWebhooks } from "../api/mock/webhooks.ts";
import { fixClock, NOW, wrap } from "../testing.tsx";
import { WebhookPage } from "./webhook.tsx";
import { WebhookDeliveryPage } from "./webhook-delivery.tsx";
import { Webhooks } from "./webhooks.tsx";

fixClock(resetWebhooks);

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
  wrap(
    <WebhookPage
      id="wh_01"
      search={{ status: ["retrying"] }}
      onSearchChange={() => {}}
      onRemoved={() => {}}
    />,
  );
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

test("Redeliver now on a retrying delivery records a manual attempt", async () => {
  const id =
    listWebhookDeliveries(logAt(NOW), "wh_01", { status: ["retrying"], limit: 1 }).data[0]?.id ??
    "";
  wrap(<WebhookDeliveryPage id="wh_01" deliveryId={id} />);
  const button = await screen.findByRole("button", { name: "Redeliver now" });
  await vi.waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(button);
  expect(await screen.findByText(/^Redelivered\. /)).toBeTruthy();
});

test("Disable marks the endpoint as disabled by hand", async () => {
  wrap(<WebhookPage id="wh_01" search={{}} onSearchChange={() => {}} onRemoved={() => {}} />);
  fireEvent.click(await screen.findByRole("button", { name: "Disable" }));
  expect(await screen.findByText("Disabled by hand")).toBeTruthy();
  fireEvent.click(await screen.findByRole("button", { name: "Enable" }));
  expect(await screen.findByRole("button", { name: "Disable" })).toBeTruthy();
});

test("Add endpoint shows the signing secret once and lists the new endpoint", async () => {
  wrap(<Webhooks />);
  const table = screen.getByRole("table", { name: "Webhooks" });
  await within(table).findByText("https://crm.example.net/hooks/afluem");
  fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
  const dialog = await screen.findByRole("dialog");
  const url = within(dialog).getByRole("textbox", { name: "URL" });
  expect(within(dialog).getByRole("checkbox", { name: "Every message event" })).toHaveProperty(
    "checked",
    true,
  );
  expect(within(dialog).getByRole("checkbox", { name: "message.returned" })).toHaveProperty(
    "disabled",
    true,
  );

  fireEvent.change(url, { target: { value: "http://hooks.example.org/x" } });
  fireEvent.click(within(dialog).getByRole("button", { name: "Add endpoint" }));
  expect(await within(dialog).findByText(/url must be an https URL/)).toBeTruthy();

  fireEvent.click(within(dialog).getByRole("checkbox", { name: "Every message event" }));
  fireEvent.click(within(dialog).getByRole("checkbox", { name: "message.returned" }));
  fireEvent.change(url, { target: { value: "https://hooks.example.org/afluem" } });
  fireEvent.click(within(dialog).getByRole("button", { name: "Add endpoint" }));
  expect(await screen.findByText("Webhook endpoint added")).toBeTruthy();
  expect(screen.getByText(/^whsec_/)).toBeTruthy();
  const added = listWebhooks(logAt(NOW)).data.at(-1);
  expect(added?.url).toBe("https://hooks.example.org/afluem");
  expect(added?.events).toEqual(["message.returned"]);
  expect(added?.deliveries_24h).toBe(0);
});

test("Remove asks first, then leaves the endpoint's page", async () => {
  const onRemoved = vi.fn();
  wrap(<WebhookPage id="wh_02" search={{}} onSearchChange={() => {}} onRemoved={onRemoved} />);
  fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText("Remove crm.example.net?")).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: "Remove endpoint" }));
  await waitFor(() => expect(onRemoved).toHaveBeenCalled());
  expect(listWebhooks(logAt(NOW)).data.map((w) => w.id)).toEqual(["wh_01"]);
});
