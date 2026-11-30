import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { logAt } from "./engine.ts";
import { getWebhook, getWebhookDelivery, listWebhookDeliveries, listWebhooks } from "./webhooks.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const log = logAt(NOW);

test("one endpoint receives every message event, the other was disabled after failing", () => {
  const [all, crm] = listWebhooks(log).data;
  expect(all).toMatchObject({ id: "wh_01", status: "enabled", events: ["message.*"] });
  expect(all?.success_rate_24h).toBeGreaterThan(0.99);
  expect(crm).toMatchObject({
    id: "wh_02",
    status: "disabled",
    disabled_reason: "failing",
    success_rate_24h: 0,
  });
  expect(crm?.deliveries_24h).toBeGreaterThan(0);
});

test("deliveries are the newest first and filter by status", () => {
  const page = listWebhookDeliveries(log, "wh_01", { limit: 25 });
  const times = page.data.map((d) => d.created_at);
  expect([...times].sort().reverse()).toEqual(times);
  expect(page.total).toBe(getWebhook(log, "wh_01").deliveries_24h);
  const retrying = listWebhookDeliveries(log, "wh_01", { status: ["retrying"] });
  expect(retrying.total).toBeGreaterThan(0);
  expect(retrying.data.every((d) => d.status === "retrying" && d.response_code === 503)).toBe(true);
});

test("a retrying delivery shows each try, the next one and the request it sent", () => {
  const first = listWebhookDeliveries(log, "wh_01", { status: ["retrying"], limit: 1 }).data[0];
  const d = getWebhookDelivery(log, "wh_01", first?.id ?? "");
  expect(d.attempt_log).toHaveLength(d.attempts);
  expect(d.max_attempts).toBe(5);
  expect(Date.parse(d.next_attempt_at ?? "")).toBeGreaterThan(NOW.getTime());
  expect(d.request.headers.find((h) => h.name === "Afluem-Delivery")?.value).toBe(d.id);
  expect(JSON.parse(d.request.body ?? "{}")).toMatchObject({ id: d.event_id, type: d.event_type });
  expect(d.response?.start_line).toBe("HTTP/1.1 503 Service Unavailable");
});

test("a disabled endpoint's deliveries all failed with 404", () => {
  const list = listWebhookDeliveries(log, "wh_02", { limit: 100 });
  expect(list.data.every((d) => d.status === "failed" && d.response_code === 404)).toBe(true);
});

test("an unknown endpoint or delivery answers 404", () => {
  expect(() => getWebhook(log, "wh_99")).toThrow(ApiError);
  expect(() => getWebhookDelivery(log, "wh_01", "whd_01NOPED")).toThrow(ApiError);
});
