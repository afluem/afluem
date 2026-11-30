import { expect, test } from "vitest";
import { splitHref } from "./router.tsx";

test("keeps the query string and hash of design-system links", () => {
  expect(splitHref("/messages?sort=-time&status=bounced#row-4")).toEqual({
    to: "/messages",
    search: { sort: "-time", status: "bounced" },
    hash: "row-4",
  });
  expect(splitHref("/")).toEqual({ to: "/", search: {}, hash: "" });
});
