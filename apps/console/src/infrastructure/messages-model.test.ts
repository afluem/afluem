import { expect, test } from "vitest";
import { changeMessagesSearch, messageTime, parseMessagesSearch } from "./messages-model.ts";

test("reads the Messages URL and drops what the contract does not accept", () => {
  expect(parseMessagesSearch({})).toEqual({ window: "24h" });
  expect(
    parseMessagesSearch({
      window: "7d",
      q: "  invoice ",
      status: ["returned", "bogus", "returned"],
      source: "key_01",
      sort: "created_at",
      page: "3",
    }),
  ).toEqual({
    window: "7d",
    q: "invoice",
    status: ["returned"],
    source: ["key_01"],
    sort: "created_at",
    page: 3,
  });
  expect(parseMessagesSearch({ status: "bogus", page: "1", sort: "subject" })).toEqual({
    window: "24h",
  });
  expect(parseMessagesSearch({ page: "abc" })).toEqual({ window: "24h" });
});

test("a new search, filter, sort or range goes back to the first page", () => {
  const current = { window: "24h" as const, status: ["returned" as const], page: 3 };
  expect(changeMessagesSearch(current, { q: "lena" })).toEqual({
    window: "24h",
    status: ["returned"],
    q: "lena",
  });
  expect(changeMessagesSearch(current, { page: 4 })).toEqual({ ...current, page: 4 });
  expect(changeMessagesSearch(current, { status: undefined, q: "" })).toEqual({ window: "24h" });
});

test("times read in UTC, with the day for 7d", () => {
  expect(messageTime("2026-11-30T14:31:07Z", "24h")).toBe("14:31:07");
  expect(messageTime("2026-11-28T06:05:00Z", "7d")).toBe("11-28 06:05");
});
