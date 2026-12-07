import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { DEFERRED, DELIVERED, logAt, NONE, RETURNED } from "./engine.ts";
import { messageDetail } from "./message-detail.ts";
import { listMessages, words } from "./messages.ts";

const NOW = new Date("2026-11-30T14:37:12Z");
const log = logAt(NOW);

const first = (match: (i: number) => boolean) => {
  for (let i = log.size - 1; i >= 0; i -= 1) if (match(i)) return i;
  throw new Error("no such message");
};

test("a delivered message has one session that ends in 250 and the time it finished", () => {
  const i = first((i) => log.status[i] === DELIVERED && log.firstDeferral[i] === NONE);
  const m = messageDetail(log, words(log, i).id, {});
  expect(m.sessions).toHaveLength(1);
  expect(m.sessions[0]?.reply?.code).toBe(250);
  expect(m.sessions[0]?.transcript.at(-1)?.text).toBe("QUIT");
  expect(m.finished_at).toBeDefined();
  expect(m.next_attempt_at).toBeUndefined();
  expect(m.neighbors).toBeUndefined();
});

test("a deferred message lists its 4xx sessions and when it tries next", () => {
  const i = first((i) => log.status[i] === DEFERRED && (log.attempts[i] ?? 0) > 1);
  const m = messageDetail(log, words(log, i).id, {});
  expect(m.sessions).toHaveLength(log.attempts[i] ?? 0);
  expect(
    m.sessions.every((s) => (s.reply?.code ?? 400) >= 400 && (s.reply?.code ?? 400) < 500),
  ).toBe(true);
  expect(Date.parse(m.next_attempt_at ?? "")).toBeGreaterThan(
    Date.parse(m.sessions.at(-1)?.started_at ?? ""),
  );
  expect(m.finished_at).toBeUndefined();
});

test("a returned message after deferrals ends in a 5xx with the same cause", () => {
  const i = first(
    (i) => log.status[i] === RETURNED && log.firstDeferral[i] !== NONE && log.last[i] === 7,
  );
  const m = messageDetail(log, words(log, i).id, {});
  expect(m.sessions.at(-1)?.reply).toMatchObject({ code: 550, enhanced_code: "5.7.26" });
  expect(m.sessions[0]?.reply?.category).toBe("sender_authentication");
});

test("opened from a list, a message knows where it sits and its neighbors", () => {
  const list = listMessages(log, { window: "24h", status: ["returned"], limit: 3 });
  const middle = list.data[1];
  const m = messageDetail(log, middle?.id ?? "", { window: "24h", status: ["returned"] });
  expect(m.neighbors).toEqual({
    position: 2,
    total: list.total,
    capped: false,
    previous_id: list.data[0]?.id,
    next_id: list.data[2]?.id,
  });
  expect(m.status).toBe("returned");
});

test("an unknown id answers 404", () => {
  expect(() => messageDetail(log, "msg_ZZZZZZ001", {})).toThrow(ApiError);
});

test("a delivered message from a tracking domain may carry opens and clicks, machine ones apart", () => {
  const all = Array.from({ length: log.size }, (_, i) => i)
    .filter((i) => log.status[i] === DELIVERED)
    .slice(-400)
    .map((i) => messageDetail(log, words(log, i).id, {}));
  const engaged = all.filter((m) => m.engagement);
  expect(engaged.length).toBeGreaterThan(10);
  expect(engaged.every((m) => m.dkim_domain === "example.com")).toBe(true);
  for (const m of engaged) {
    const e = m.engagement;
    if (!e) continue;
    expect(e.opens + e.clicks).toBe(e.events.length);
    const times = e.events.map((x) => Date.parse(x.occurred_at));
    expect(times).toEqual([...times].sort((a, b) => b - a));
    expect(Math.max(...times)).toBeLessThanOrEqual(log.now * 1000);
    expect(Math.min(...times)).toBeGreaterThan(Date.parse(m.finished_at ?? ""));
    const person = e.events.filter((x) => !x.machine && x.type === "opened").at(-1);
    expect(e.opened_at).toBe(person?.occurred_at);
  }
  expect(engaged.some((m) => m.engagement?.events.some((x) => x.machine === "apple_mpp"))).toBe(
    true,
  );
});
