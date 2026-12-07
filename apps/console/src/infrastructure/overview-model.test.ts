import { expect, test } from "vitest";
import type { DeliveryStats, Finding, QueueSnapshot } from "../api/index.ts";
import {
  bucketLabel,
  countChange,
  formatAge,
  mailStatus,
  metrics,
  rateChange,
  replyCause,
  replyCode,
  sourceLine,
} from "./overview-model.ts";

const counts = (sent: number, deferred: number, returned: number) => ({
  sent,
  delivered: sent - deferred - returned,
  deferred,
  returned,
});

function stats(totals: DeliveryStats["totals"], previous: DeliveryStats["previous"]) {
  return {
    window: "24h",
    from: "2026-11-29T15:00:00Z",
    to: "2026-11-30T15:00:00Z",
    bucket_seconds: 3600,
    totals,
    previous,
    buckets: [
      { start: "2026-11-30T13:00:00Z", sent: 10, delivered: 10, deferred: 0, returned: 0 },
      { start: "2026-11-30T14:00:00Z", sent: 10, delivered: 8, deferred: 1, returned: 1 },
    ],
  } satisfies DeliveryStats;
}

test("count changes are signed percentages, and absent without a previous count", () => {
  expect(countChange(1062, 1000)).toBe("+6.2%");
  expect(countChange(990, 1000)).toBe("-1.0%");
  expect(countChange(1000, 1000)).toBe("0.0%");
  expect(countChange(5, 0)).toBeUndefined();
});

test("rate changes are signed points", () => {
  expect(rateChange(97.84, 97.42)).toEqual({ text: "+0.4 pt", delta: 0.4 });
  expect(rateChange(0.6, 0.8)).toEqual({ text: "-0.2 pt", delta: -0.2 });
  expect(rateChange(0.61, 0.6)).toEqual({ text: "0.0 pt", delta: 0 });
  expect(rateChange(undefined, 1)).toBeUndefined();
});

test("metrics color a rate change by whether it is good", () => {
  const [sent, delivered, deferred, returned] = metrics(
    stats(counts(1000, 20, 10), counts(1000, 10, 5)),
  );
  expect(sent).toMatchObject({ value: "1,000", detail: "0.0%" });
  expect(sent?.tone).toBeUndefined();
  expect(delivered).toMatchObject({ value: "97.0", unit: "%", detail: "-1.5 pt", tone: "fail" });
  expect(deferred).toMatchObject({ value: "2.0", detail: "20 deferrals" });
  expect(deferred?.tone).toBeUndefined();
  expect(returned).toMatchObject({ value: "1.0", detail: "+0.5 pt", tone: "fail" });
  expect(delivered?.spark).toEqual([100, 80]);
  expect(sent?.spark).toEqual([10, 10]);
  const better = metrics(stats(counts(1000, 10, 2), counts(1000, 10, 5)));
  expect(better[1]?.tone).toBe("ok");
  expect(better[3]?.tone).toBe("ok");
});

test("metrics of an empty window show no rate, change or trend", () => {
  const empty = metrics(stats(counts(0, 0, 0), counts(0, 0, 0)));
  expect(empty.map((m) => m.value)).toEqual(["0", "-", "-", "-"]);
  expect(empty.every((m) => m.detail === undefined && m.spark.length === 0)).toBe(true);
});

test("bucket labels are UTC and unique within 7 days", () => {
  expect(bucketLabel("2026-11-30T14:05:00Z", "1h")).toBe("14:05");
  expect(bucketLabel("2026-11-30T14:00:00Z", "24h")).toBe("14:00");
  expect(bucketLabel("2026-11-28T06:00:00Z", "7d")).toBe("11-28 06:00");
});

test("replies read as code and cause", () => {
  expect(replyCode({ code: 451, enhanced_code: "4.7.1" })).toBe("451 4.7.1");
  expect(replyCode({ code: 421 })).toBe("421");
  expect(replyCause({ code: 250, enhanced_code: "2.0.0", count: 1 })).toBe("Accepted");
  expect(replyCause({ code: 550, category: "recipient_unknown", count: 1 })).toBe(
    "Mailbox does not exist",
  );
  expect(replyCause({ code: 421, count: 1 })).toBe("Cause not stated");
});

test("queue ages read in the largest units", () => {
  expect(formatAge(42)).toBe("42s");
  expect(formatAge(192)).toBe("3m");
  expect(formatAge(7500)).toBe("2h 05m");
  expect(formatAge(100_800)).toBe("1d 4h");
});

test("a source names its kind and the shares it delivered and returned", () => {
  const src = (sent: number) => ({
    source: {
      type: "api_key" as const,
      id: "00000006-0000-7000-8000-0000000000a1",
      name: "smtp-relay-01",
    },
    sent,
    delivered: Math.round(sent * 0.987),
    deferred: 0,
    returned: Math.round(sent * 0.008),
  });
  expect(sourceLine(src(1000))).toBe("API key, 98.7% delivered, 0.8% returned");
  expect(sourceLine(src(0))).toBe("API key");
});

const queue = (total: number, rows: Partial<QueueSnapshot["mailboxes"][number]>[] = []) =>
  ({
    computed_at: "2026-11-30T14:37:12Z",
    total,
    never_attempted: 0,
    retrying: total,
    oldest_seconds: total ? 15_420 : 0,
    expiring_24h: 0,
    age_buckets: [],
    mailboxes: rows.map((r, k) => ({
      mailbox: { id: `p${k}`, label: `Mailbox ${k}` },
      total: 1,
      counts: [1],
      rate_per_minute: 0,
      ...r,
    })),
  }) as QueueSnapshot;

const deferring = (id: string, name: string, severity: "warn" | "fail" = "warn"): Finding => ({
  id: `fnd_${id}`,
  severity,
  code: "mailbox_deferring",
  title: `${name} is deferring`,
  detail: "",
  subject: { type: "mailbox", id, name },
  first_seen_at: "2026-11-30T12:00:00Z",
});

test("the sentence says all clear when nothing waits and no mailbox defers", () => {
  expect(mailStatus([], queue(0))).toEqual({
    status: "ok",
    title: "All clear.",
    detail: "Mail leaves as it arrives.",
  });
});

test("the sentence says mail is leaving with what waits when no mailbox defers", () => {
  expect(mailStatus([], queue(3))).toEqual({
    status: "ok",
    title: "Mail is leaving.",
    detail: "3 messages wait, the oldest for 4h 17m.",
  });
});

test("the sentence names the mailboxes that defer, and a setup finding does not count", () => {
  const setup = {
    ...deferring("00000001-0000-7000-8000-0000000000d0", "example.com"),
    subject: { type: "domain", id: "00000001-0000-7000-8000-0000000000d0", name: "example.com" },
  };
  expect(mailStatus([deferring("outlook", "Outlook.com"), setup], queue(24))).toEqual({
    status: "warn",
    title: "Mail is leaving, except to Outlook.com.",
    detail: "24 messages wait, the oldest for 4h 17m.",
  });
  expect(
    mailStatus(
      [deferring("outlook", "Outlook.com"), deferring("yahoo", "Yahoo", "fail")],
      queue(1),
    ),
  ).toMatchObject({
    status: "fail",
    title: "Mail is leaving, except to Outlook.com and Yahoo.",
    detail: "1 message waits, the oldest for 4h 17m.",
  });
});

test("the sentence names a paused queue once, beside the mailboxes that defer", () => {
  const paused = queue(5, [
    { mailbox: { id: "gmail", label: "Gmail" }, paused_at: "2026-11-30T14:00:00Z" },
    {
      mailbox: { id: "outlook", label: "Outlook.com" },
      paused_at: "2026-11-30T14:00:00Z",
    },
  ]);
  expect(mailStatus([], paused).title).toBe("Mail is leaving; Gmail and Outlook.com are paused.");
  expect(mailStatus([deferring("outlook", "Outlook.com")], paused)).toMatchObject({
    status: "warn",
    title: "Mail is leaving, except to Outlook.com; Gmail is paused.",
  });
});
