import { expect, test } from "vitest";
import { splitHref } from "./router.tsx";
import { parseWindow } from "./windows.ts";

test("keeps the query string and hash of design-system links", () => {
  expect(splitHref("/messages?sort=-time&status=bounced#row-4")).toEqual({
    to: "/messages",
    search: { sort: "-time", status: "bounced" },
    hash: "row-4",
  });
  expect(splitHref("/")).toEqual({ to: "/", search: {}, hash: "" });
});

test("reads the Overview window from the URL, 24h when absent or unknown", () => {
  expect(parseWindow("7d")).toBe("7d");
  expect(parseWindow("1h")).toBe("1h");
  expect(parseWindow(undefined)).toBe("24h");
  expect(parseWindow("30d")).toBe("24h");
});
