import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { logAt } from "../api/mock/engine.ts";
import {
  createWebhook,
  listWebhookDeliveries,
  listWebhooks,
  resetWebhooks,
} from "../api/mock/webhooks.ts";
import { fixClock, NOW, wrap } from "../testing.tsx";
import { WebhookPage } from "./webhook.tsx";
import { WebhookDeliveryPage } from "./webhook-delivery.tsx";
import { Webhooks } from "./webhooks.tsx";

fixClock(resetWebhooks);

test("lists each endpoint, linked to its page", async () => {
  wrap(<Webhooks />);
  const list = screen.getByRole("list", { name: "Webhooks" });
  const row = (await within(list).findByText("https://crm.example.net/hooks/afluem")).closest("a");
  expect(row?.textContent).toMatch(/disabled \d\d:\d\d UTC after 5 failed triesDisabled$/);
  expect(row?.getAttribute("href")).toBe(
    "/infrastructure/webhooks/00000002-0000-7000-a000-000000000a11",
  );
  expect(screen.getByText("2 endpoints receive this instance's events, 1 disabled")).toBeTruthy();
});

test("an endpoint shows its deliveries and settings, filtered by status", async () => {
  wrap(
    <WebhookPage
      id="00000001-0000-7000-a000-000000000a11"
      search={{ status: ["retrying"] }}
      onSearchChange={() => {}}
      onRemoved={() => {}}
    />,
  );
  const list = await screen.findByRole("list", { name: "Deliveries" });
  await within(list).findAllByText("Retrying");
  expect(within(list).queryByText("Delivered")).toBeNull();
  expect(
    within(list).getAllByText(/ UTC, 503 in [\d,]+ ms, attempt \d of 5$/).length,
  ).toBeGreaterThan(0);
  expect(screen.getByText("5 tries over 24h, then the endpoint is disabled")).toBeTruthy();
  expect(screen.getByText("whsec_...3kQe")).toBeTruthy();
  expect(screen.getByText("webhook-signature")).toBeTruthy();
});

test("a delivery shows its attempts, the request and the response", async () => {
  const id =
    listWebhookDeliveries(logAt(NOW), "00000001-0000-7000-a000-000000000a11", {
      status: ["retrying"],
      limit: 1,
    }).data[0]?.id ?? "";
  wrap(<WebhookDeliveryPage id="00000001-0000-7000-a000-000000000a11" deliveryId={id} />);
  expect(await screen.findByText("Attempt 1: 503")).toBeTruthy();
  expect(screen.getByText(/^Request, attempt \d$/)).toBeTruthy();
  expect(screen.getByText(/^Response, 503 in/)).toBeTruthy();
});

test("an unknown delivery says so", async () => {
  wrap(
    <WebhookDeliveryPage
      id="00000001-0000-7000-a000-000000000a11"
      deliveryId="00000000-0001-7000-a000-000000000000"
    />,
  );
  expect(await screen.findByText("This delivery is not in the last 24 hours.")).toBeTruthy();
});

test("Redeliver now on a retrying delivery records a manual attempt", async () => {
  const id =
    listWebhookDeliveries(logAt(NOW), "00000001-0000-7000-a000-000000000a11", {
      status: ["retrying"],
      limit: 1,
    }).data[0]?.id ?? "";
  wrap(<WebhookDeliveryPage id="00000001-0000-7000-a000-000000000a11" deliveryId={id} />);
  const button = await screen.findByRole("button", { name: "Redeliver now" });
  await vi.waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(button);
  expect(await screen.findByText(/^Redelivered\. /)).toBeTruthy();
});

test("Disable marks the endpoint as disabled by hand", async () => {
  wrap(
    <WebhookPage
      id="00000001-0000-7000-a000-000000000a11"
      search={{}}
      onSearchChange={() => {}}
      onRemoved={() => {}}
    />,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Disable" }));
  expect(await screen.findByText(/was disabled by hand at/)).toBeTruthy();
  fireEvent.click(await screen.findByRole("button", { name: "Enable" }));
  expect(await screen.findByRole("button", { name: "Disable" })).toBeTruthy();
});

test("Add endpoint shows the signing secret once and lists the new endpoint", async () => {
  wrap(<Webhooks />);
  const list = screen.getByRole("list", { name: "Webhooks" });
  await within(list).findByText("https://crm.example.net/hooks/afluem");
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
  for (const type of [
    "message.delivered",
    "message.deferred",
    "message.returned",
    "message.complained",
    "message.unsubscribed",
    "message.opened",
    "message.clicked",
  ]) {
    expect(within(dialog).getByRole("checkbox", { name: new RegExp(`^${type}`) })).toBeTruthy();
  }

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
  wrap(
    <WebhookPage
      id="00000002-0000-7000-a000-000000000a11"
      search={{}}
      onSearchChange={() => {}}
      onRemoved={onRemoved}
    />,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText("Remove crm.example.net?")).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: "Remove endpoint" }));
  await waitFor(() => expect(onRemoved).toHaveBeenCalled());
  expect(listWebhooks(logAt(NOW)).data.map((w) => w.id)).toEqual([
    "00000001-0000-7000-a000-000000000a11",
  ]);
});

test("Add endpoint takes the Resend format, and the mock refuses an event it does not carry", async () => {
  wrap(<Webhooks />);
  fireEvent.click(await screen.findByRole("button", { name: "Add endpoint" }));
  const dialog = await screen.findByRole("dialog");
  fireEvent.change(within(dialog).getByRole("textbox", { name: /URL/ }), {
    target: { value: "https://hooks.example.com/resend" },
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "Resend" }));
  expect(dialog.textContent).toContain("svix-* headers");
  fireEvent.click(within(dialog).getByRole("button", { name: "Add endpoint" }));
  const added = await screen.findByRole("dialog", { name: "Webhook endpoint added" });
  expect(added.textContent).toContain("resend.webhooks.verify");
  expect(listWebhooks(logAt(NOW)).data.at(-1)?.format).toBe("resend");
  expect(() =>
    createWebhook(logAt(NOW), {
      url: "https://hooks.example.com/x",
      events: ["message.unsubscribed"],
      format: "resend",
    }),
  ).toThrow("does not carry message.unsubscribed");
});

test("Add endpoint takes the Postmark format, and the mock refuses a deferral", async () => {
  wrap(<Webhooks />);
  fireEvent.click(await screen.findByRole("button", { name: "Add endpoint" }));
  const dialog = await screen.findByRole("dialog");
  fireEvent.change(within(dialog).getByRole("textbox", { name: /URL/ }), {
    target: { value: "https://hooks.example.com/postmark" },
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "Postmark" }));
  expect(dialog.textContent).toContain("HTTP basic auth");
  fireEvent.click(within(dialog).getByRole("button", { name: "Add endpoint" }));
  const added = await screen.findByRole("dialog", { name: "Webhook endpoint added" });
  expect(added.textContent).toContain("basic auth credentials");
  expect(listWebhooks(logAt(NOW)).data.at(-1)?.format).toBe("postmark");
  expect(() =>
    createWebhook(logAt(NOW), {
      url: "https://hooks.example.com/x",
      events: ["message.deferred"],
      format: "postmark",
    }),
  ).toThrow("does not carry message.deferred");
});

test("Add endpoint takes the SendGrid format and shows its verification key", async () => {
  wrap(<Webhooks />);
  fireEvent.click(await screen.findByRole("button", { name: "Add endpoint" }));
  const dialog = await screen.findByRole("dialog");
  fireEvent.change(within(dialog).getByRole("textbox", { name: /URL/ }), {
    target: { value: "https://hooks.example.com/sendgrid" },
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "SendGrid" }));
  expect(dialog.textContent).toContain("Signed Event Webhook");
  fireEvent.click(within(dialog).getByRole("button", { name: "Add endpoint" }));
  const added = await screen.findByRole("dialog", { name: "Webhook endpoint added" });
  expect(added.textContent).toContain("verification key");
  expect(added.textContent).toContain("MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE");
  const hook = listWebhooks(logAt(NOW)).data.at(-1);
  expect(hook?.format).toBe("sendgrid");
  expect(hook?.secret_hint).not.toContain("whsec_");
});

test("Add endpoint takes the Mailgun format and shows its signing key", async () => {
  wrap(<Webhooks />);
  fireEvent.click(await screen.findByRole("button", { name: "Add endpoint" }));
  const dialog = await screen.findByRole("dialog");
  fireEvent.change(within(dialog).getByRole("textbox", { name: /URL/ }), {
    target: { value: "https://hooks.example.com/mailgun" },
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "Mailgun" }));
  expect(dialog.textContent).toContain("signed in the body");
  fireEvent.click(within(dialog).getByRole("button", { name: "Add endpoint" }));
  const added = await screen.findByRole("dialog", { name: "Webhook endpoint added" });
  expect(added.textContent).toContain("webhook signing key");
  expect(added.textContent).not.toContain("whsec_");
  const hook = listWebhooks(logAt(NOW)).data.at(-1);
  expect(hook?.format).toBe("mailgun");
  expect(hook?.secret_hint).toMatch(/^\.\.\.[0-9a-f]{4}$/);
});
