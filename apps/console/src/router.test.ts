import { expect, test } from "vitest";
import { pageOf, settingsPageOf, splitHref, viewOf } from "./router.tsx";
import { parseConnectSearch, parseProvidersSearch } from "./settings/providers-model.ts";
import { parseWindow } from "./windows.ts";

test("keeps the query string and hash of design-system links", () => {
  window.history.replaceState(null, "", "/");
  expect(splitHref("/messages?sort=-time&status=bounced#row-4")).toEqual({
    to: "/messages",
    search: { sort: "-time", status: "bounced" },
    hash: "row-4",
    resetScroll: true,
  });
  expect(splitHref("/")).toEqual({ to: "/", search: {}, hash: "", resetScroll: false });
});

test("a link to the page on screen keeps the scroll", () => {
  window.history.replaceState(null, "", "/infrastructure/dmarc?tab=threat");
  expect(splitHref("/infrastructure/dmarc?tab=forwarded").resetScroll).toBe(false);
  expect(splitHref("/infrastructure/domains").resetScroll).toBe(true);
  window.history.replaceState(null, "", "/");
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

test("while Messaging is off, the settings offer no Brand", () => {
  expect(settingsPageOf("/settings/brand")).toBe("");
  expect(settingsPageOf("/settings/instance")).toBe("instance");
});

test("Connect a provider and a connection mark Providers in the settings nav", () => {
  expect(settingsPageOf("/settings/providers")).toBe("providers");
  expect(settingsPageOf("/settings/providers/connect")).toBe("providers");
  expect(settingsPageOf("/settings/providers/prv_01")).toBe("providers");
  expect(settingsPageOf("/settings/sending-limits")).toBe("sending-limits");
  expect(parseConnectSearch({ access: "manual" })).toEqual({ access: "manual" });
  expect(parseConnectSearch({ access: "terraform" })).toEqual({});
  expect(parseConnectSearch({ access: "pulumi" })).toEqual({});
  expect(parseProvidersSearch({ page: "2" })).toEqual({ page: 2 });
  expect(parseProvidersSearch({ page: "0" })).toEqual({});
});
