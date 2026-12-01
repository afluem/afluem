import { expect, test } from "vitest";
import { pageOf, splitHref, viewOf } from "./router.tsx";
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

test("the sidebar marks Metrics on every metric tab", () => {
  expect(pageOf("/infrastructure/metrics/delivered")).toBe("metrics");
  expect(pageOf("/infrastructure/metrics")).toBe("metrics");
  expect(pageOf("/infrastructure/queues")).toBe("queues");
  expect(pageOf("/infrastructure/overview")).toBe("overview");
  expect(pageOf("/elsewhere")).toBe("");
});

test("Messaging pages open their view, and a newsletter marks Newsletters", () => {
  expect(viewOf("/messaging/newsletters")).toBe("messaging");
  expect(viewOf("/messaging")).toBe("messaging");
  expect(viewOf("/infrastructure/overview")).toBe("infrastructure");
  expect(viewOf("/messagingx")).toBe("infrastructure");
  expect(pageOf("/messaging/newsletters/nl_01/checks")).toBe("newsletters");
  expect(pageOf("/messaging/newsletters/new")).toBe("newsletters");
  expect(pageOf("/messaging/review")).toBe("review");
  expect(pageOf("/messaging/topics")).toBe("topics");
});
