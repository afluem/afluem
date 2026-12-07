import { expect, test } from "vitest";
import {
  change,
  changeMetricSearch,
  fromFormTime,
  messagesHref,
  parseMetricSearch,
  toFormTime,
} from "./metric-model.ts";

test("reads a metric page URL and drops what the contract does not accept", () => {
  expect(parseMetricSearch({})).toEqual({ window: "24h" });
  expect(
    parseMetricSearch({
      window: "7d",
      mailbox: ["gmail", "gmail", "yahoo"],
      source: "00000001-0000-7000-8000-0000000000a1",
      compare: "off",
      by: "source",
      start: "2026-11-24T06:00:00Z",
      end: "2026-11-30T14:00:00Z",
    }),
  ).toEqual({
    window: "7d",
    mailbox: ["gmail", "yahoo"],
    source: ["00000001-0000-7000-8000-0000000000a1"],
    compare: "off",
    by: "source",
    start: "2026-11-24T06:00:00Z",
    end: "2026-11-30T14:00:00Z",
  });
  expect(
    parseMetricSearch({ by: "time", compare: "on", start: "yesterday", end: "today" }),
  ).toEqual({ window: "24h" });
});

test("a preset window replaces a fixed range, and empty filters leave the URL", () => {
  const current = {
    window: "24h" as const,
    start: "2026-11-24T06:00:00Z",
    end: "2026-11-30T14:00:00Z",
    mailbox: ["gmail"],
  };
  expect(changeMetricSearch(current, { window: "7d" })).toEqual({
    window: "7d",
    mailbox: ["gmail"],
  });
  expect(changeMetricSearch(current, { mailbox: undefined })).toEqual({
    window: "24h",
    start: "2026-11-24T06:00:00Z",
    end: "2026-11-30T14:00:00Z",
  });
});

test("Messages opens with the same range and filters", () => {
  expect(messagesHref({ window: "7d", mailbox: ["gmail"] }, "returned")).toBe(
    "/infrastructure/messages?window=7d&status=returned&mailbox=gmail",
  );
  expect(
    messagesHref({ window: "24h", start: "2026-11-24T06:00:00Z", end: "2026-11-25T06:00:00Z" }),
  ).toBe("/infrastructure/messages?start=2026-11-24T06%3A00%3A00Z&end=2026-11-25T06%3A00%3A00Z");
});

test("changes are points for rates and percent for counts", () => {
  expect(change(0.985, 0.988, "pt")).toBeCloseTo(-0.3);
  expect(change(13_756, 13_994, "%")).toBeCloseTo(-1.7, 1);
  expect(change(5, 0, "%")).toBeNull();
  expect(change(null, 0.5, "pt")).toBeNull();
});

test("the range form and the URL write the same minute", () => {
  expect(toFormTime("2026-11-24T06:00:00Z")).toBe("2026-11-24 06:00");
  expect(fromFormTime("2026-11-24 06:00")).toBe("2026-11-24T06:00:00Z");
});
