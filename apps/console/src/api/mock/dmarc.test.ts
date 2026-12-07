import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { getDmarcSeries, listDmarcReports, listDmarcSources } from "./dmarc.ts";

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
    "192.0.2.60",
    "209.85.220.69",
    "203.0.113.66",
    "192.0.2.150",
  ]);
  const spoofer = week.data.find((s) => s.source_ip === "203.0.113.66");
  expect(spoofer).toMatchObject({
    ours: false,
    passed: 0,
    reporters: 3,
    last_seen_at: "2026-11-30T00:00:00Z",
  });
  expect(spoofer?.quarantined).toBe(spoofer?.messages);
  const month = listDmarcSources({ window: "30d" }, NOW, false);
  expect(month.data[0]?.messages ?? 0).toBeGreaterThan((week.data[0]?.messages ?? 0) * 3);
  expect(
    listDmarcSources({ domain: "00000003-0000-7000-8000-0000000000d0" }, NOW, false).data.map(
      (s) => s.domain,
    ),
  ).toEqual(["example.net", "example.net"]);
  expect(listDmarcSources({}, NOW, true).data).toEqual([]);
});

test("reports are one per day, reporter and domain, the latest first", () => {
  const list = listDmarcReports({ limit: 100 }, NOW, false);
  expect(list.data).toHaveLength(7 * 3 * 2);
  expect(list.data[0]).toMatchObject({
    org_name: "google.com",
    end: "2026-11-30T00:00:00Z",
    begin: "2026-11-29T00:00:00Z",
  });
  expect(new Set(list.data.map((r) => r.id)).size).toBe(list.data.length);
  expect(listDmarcReports({ limit: 2 }, NOW, false).data).toHaveLength(2);
});

test("sources split their messages into the DMARC classes, and the totals count every source", () => {
  const week = listDmarcSources({ limit: 1 }, NOW, false);
  const all = listDmarcSources({}, NOW, false);
  expect(week.totals).toEqual(all.totals);
  for (const s of all.data) {
    expect(
      s.classes.compliant + s.classes.forwarded + s.classes.noncompliant + s.classes.threat,
    ).toBe(s.messages);
    expect(s.classes.compliant).toBe(s.passed);
  }
  const workspace = all.data.find((s) => s.source_ip === "209.85.220.41");
  expect(workspace).toMatchObject({
    ptr: "mail-sor-f41.google.com",
    ptr_confirmed: true,
    sender: { id: "google", name: "Google" },
    fix: "workspace_dkim",
  });
  expect(workspace?.classes.noncompliant).toBeGreaterThan(0);
  const unknown = all.data.find((s) => s.source_ip === "192.0.2.150");
  expect(unknown?.sender).toBeUndefined();
  expect(unknown?.ptr_confirmed).toBe(false);
  expect(unknown?.fix).toBeUndefined();
  const threats = listDmarcSources({ class: "threat" }, NOW, false).data;
  expect(threats.map((s) => s.source_ip)).toEqual(["203.0.113.66", "192.0.2.150"]);
  expect(listDmarcSources({ class: "forwarded" }, NOW, false).data.map((s) => s.source_ip)).toEqual(
    ["209.85.220.69"],
  );
  expect(listDmarcSources({}, NOW, true).totals).toEqual({
    compliant: 0,
    forwarded: 0,
    noncompliant: 0,
    threat: 0,
  });
});

test("the series has every day of the window, and its days add up to the totals", () => {
  const series = getDmarcSeries({}, NOW, false);
  expect(series.data.map((d) => d.day)).toEqual([
    "2026-11-23",
    "2026-11-24",
    "2026-11-25",
    "2026-11-26",
    "2026-11-27",
    "2026-11-28",
    "2026-11-29",
    "2026-11-30",
  ]);
  expect(series.data.at(-1)).toEqual({
    day: "2026-11-30",
    compliant: 0,
    forwarded: 0,
    noncompliant: 0,
    threat: 0,
  });
  const sum = { compliant: 0, forwarded: 0, noncompliant: 0, threat: 0 };
  for (const d of series.data) {
    sum.compliant += d.compliant;
    sum.forwarded += d.forwarded;
    sum.noncompliant += d.noncompliant;
    sum.threat += d.threat;
  }
  expect(sum).toEqual(listDmarcSources({}, NOW, false).totals);
  expect(getDmarcSeries({ window: "30d" }, NOW, false).data).toHaveLength(31);
  expect(getDmarcSeries({}, NOW, true).data.every((d) => d.compliant === 0)).toBe(true);
});

test("a window or limit the server refuses is a 400", () => {
  expect(() => listDmarcSources({ class: "spoofed" as "threat" }, NOW, false)).toThrow(ApiError);
  expect(() => getDmarcSeries({ window: "1h" as "7d" }, NOW, false)).toThrow(ApiError);
  expect(() => listDmarcSources({ window: "1h" as "7d" }, NOW, false)).toThrow(ApiError);
  expect(() => listDmarcReports({ limit: 101 }, NOW, false)).toThrow(ApiError);
});
