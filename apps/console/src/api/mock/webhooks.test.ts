import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { logAt } from "./engine.ts";
import { getWebhook, getWebhookDelivery, listWebhookDeliveries, listWebhooks } from "./webhooks.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const log = logAt(NOW);

test("one endpoint receives every message event, the other was disabled after failing", () => {
  const [all, crm] = listWebhooks(log).data;
  expect(all).toMatchObject({
    id: "00000001-0000-7000-a000-000000000a11",
    status: "enabled",
    events: ["message.*"],
  });
  expect(all?.success_rate_24h).toBeGreaterThan(0.99);
  expect(crm).toMatchObject({
    id: "00000002-0000-7000-a000-000000000a11",
    status: "disabled",
    disabled_reason: "failing",
    success_rate_24h: 0,
  });
  expect(crm?.deliveries_24h).toBeGreaterThan(0);
});

test("deliveries are the newest first and filter by status", () => {
  const page = listWebhookDeliveries(log, "00000001-0000-7000-a000-000000000a11", { limit: 25 });
  const times = page.data.map((d) => d.created_at);
  expect([...times].sort().reverse()).toEqual(times);
  expect(page.total).toBe(getWebhook(log, "00000001-0000-7000-a000-000000000a11").deliveries_24h);
  const retrying = listWebhookDeliveries(log, "00000001-0000-7000-a000-000000000a11", {
    status: ["retrying"],
  });
  expect(retrying.total).toBeGreaterThan(0);
  expect(retrying.data.every((d) => d.status === "retrying" && d.response_code === 503)).toBe(true);
});

test("a retrying delivery shows each try, the next one and the request it sent", () => {
  const first = listWebhookDeliveries(log, "00000001-0000-7000-a000-000000000a11", {
    status: ["retrying"],
    limit: 1,
  }).data[0];
  const d = getWebhookDelivery(log, "00000001-0000-7000-a000-000000000a11", first?.id ?? "");
  expect(d.attempt_log).toHaveLength(d.attempts);
  expect(d.max_attempts).toBe(5);
  expect(Date.parse(d.next_attempt_at ?? "")).toBeGreaterThan(NOW.getTime());
  expect(d.request.headers.find((h) => h.name === "webhook-id")?.value).toBe(d.id);
  expect(d.request.headers.find((h) => h.name === "webhook-signature")?.value).toMatch(
    /^v1,[A-Za-z0-9+/]{43}=$/,
  );
  expect(JSON.parse(d.request.body ?? "{}")).toMatchObject({ id: d.event_id, type: d.event_type });
  expect(d.response?.start_line).toBe("HTTP/1.1 503 Service Unavailable");
});

test("a disabled endpoint's deliveries all failed with 404", () => {
  const list = listWebhookDeliveries(log, "00000002-0000-7000-a000-000000000a11", { limit: 100 });
  expect(list.data.every((d) => d.status === "failed" && d.response_code === 404)).toBe(true);
});

test("an unknown endpoint or delivery answers 404", () => {
  expect(() => getWebhook(log, "wh_99")).toThrow(ApiError);
  expect(() =>
    getWebhookDelivery(
      log,
      "00000001-0000-7000-a000-000000000a11",
      "00000000-0001-7000-a000-000000000000",
    ),
  ).toThrow(ApiError);
});

test("Disable stops an endpoint by hand, Redeliver then answers 409, and Enable sends again", async () => {
  const { disableWebhook, enableWebhook, redeliverWebhook } = await import("./webhooks.ts");
  const first = listWebhookDeliveries(log, "00000001-0000-7000-a000-000000000a11", { limit: 1 })
    .data[0];
  const off = disableWebhook(log, "00000001-0000-7000-a000-000000000a11", log.now - 60);
  expect(off).toMatchObject({ status: "disabled", disabled_reason: "operator" });
  expect(() =>
    redeliverWebhook(log, "00000001-0000-7000-a000-000000000a11", first?.id ?? "", log.now),
  ).toThrow(ApiError);
  expect(enableWebhook(log, "00000001-0000-7000-a000-000000000a11", log.now).status).toBe(
    "enabled",
  );
});

test("Redeliver now adds a manual attempt; a working endpoint takes it, a failing one does not", async () => {
  const { enableWebhook, redeliverWebhook } = await import("./webhooks.ts");
  const retrying = listWebhookDeliveries(log, "00000001-0000-7000-a000-000000000a11", {
    status: ["retrying"],
    limit: 1,
  }).data[0];
  const fixed = redeliverWebhook(
    log,
    "00000001-0000-7000-a000-000000000a11",
    retrying?.id ?? "",
    log.now,
  );
  expect(fixed.status).toBe("delivered");
  expect(fixed.attempt_log.at(-1)).toMatchObject({ response_code: 200, redelivered: true });
  enableWebhook(log, "00000002-0000-7000-a000-000000000a11", log.now);
  const failed = listWebhookDeliveries(log, "00000002-0000-7000-a000-000000000a11", { limit: 1 })
    .data[0];
  const still = redeliverWebhook(
    log,
    "00000002-0000-7000-a000-000000000a11",
    failed?.id ?? "",
    log.now,
  );
  expect(still.attempt_log.at(-1)).toMatchObject({ response_code: 404, redelivered: true });
  expect(still.status).not.toBe("delivered");
});
