import { expect, test } from "vitest";
import { many, parseSearch, stringifySearch } from "./search.ts";

test("repeated keys read as arrays and write back repeated", () => {
  const search = parseSearch("?status=deferred&status=returned&window=7d&q=lena%20invoice");
  expect(search).toEqual({ status: ["deferred", "returned"], window: "7d", q: "lena invoice" });
  expect(stringifySearch(search)).toBe("?status=deferred&status=returned&window=7d&q=lena+invoice");
});

test("empty values stay out of the URL", () => {
  expect(stringifySearch({ q: "", status: [], page: undefined, sort: null })).toBe("");
  expect(stringifySearch({ page: 2 })).toBe("?page=2");
});

test("many turns one value or several into a list of strings", () => {
  expect(many("a")).toEqual(["a"]);
  expect(many(["a", "", 3])).toEqual(["a"]);
  expect(many(undefined)).toEqual([]);
});
