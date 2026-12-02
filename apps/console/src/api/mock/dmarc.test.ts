import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { listDmarcReports, listDmarcSources } from "./dmarc.ts";

const NOW = Date.parse("2026-11-30T14:37:12Z") / 1000;

test("sources add up the reports of the window, the most messages first", () => {
  const week = listDmarcSources({}, NOW, false);
  expect(week.window).toBe("7d");
  expect(week.from).toBe("2026-11-23T14:37:12Z");
  expect(week.data.map((s) => s.source_ip)).toEqual([
    "198.51.100.20",
    "198.51.100.21",
    "198.51.100.23",
    "209.85.220.41",
    "203.0.113.66",
    "192.0.2.150",
  ]);
  const spoofer = week.data.find((s) => s.source_ip === "203.0.113.66");
  expect(spoofer).toMatchObject({
    ours: false,
    passed: 0,
    reporters: 3,
    last_seen: "2026-11-30T00:00:00Z",
  });
  expect(spoofer?.quarantined).toBe(spoofer?.messages);
  const month = listDmarcSources({ window: "30d" }, NOW, false);
  expect(month.data[0]?.messages ?? 0).toBeGreaterThan((week.data[0]?.messages ?? 0) * 3);
  expect(listDmarcSources({ domain: "dom_03" }, NOW, false).data.map((s) => s.domain)).toEqual([
    "example.net",
    "example.net",
  ]);
  expect(listDmarcSources({}, NOW, true).data).toEqual([]);
});

test("reports are one per day, reporter and domain, the latest first", () => {
  const list = listDmarcReports({ limit: 500 }, NOW, false);
  expect(list.data).toHaveLength(7 * 3 * 2);
  expect(list.data[0]).toMatchObject({
    org_name: "google.com",
    end: "2026-11-30T00:00:00Z",
    begin: "2026-11-29T00:00:00Z",
  });
  expect(new Set(list.data.map((r) => r.id)).size).toBe(list.data.length);
  expect(listDmarcReports({ limit: 2 }, NOW, false).data).toHaveLength(2);
});

test("a window or limit the server refuses is a 400", () => {
  expect(() => listDmarcSources({ window: "1h" as "7d" }, NOW, false)).toThrow(ApiError);
  expect(() => listDmarcReports({ limit: 501 }, NOW, false)).toThrow(ApiError);
});
