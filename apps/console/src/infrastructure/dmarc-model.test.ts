import { expect, test } from "vitest";
import type { DmarcSource } from "../api/index.ts";
import {
  changeDmarcSearch,
  disposition,
  dmarcHref,
  fixText,
  groupSources,
  groupsIn,
  parseDmarcSearch,
  rankBy,
  rateTone,
  reportedDays,
  shortDay,
  tabCounts,
  unprotected,
} from "./dmarc-model.ts";

const source = (over: Partial<DmarcSource>): DmarcSource => ({
  domain_id: "00000001-0000-7000-8000-0000000000d0",
  domain: "example.com",
  source_ip: "198.51.100.20",
  ours: true,
  ptr_confirmed: true,
  classes: { compliant: 1000, forwarded: 0, noncompliant: 0, threat: 0 },
  messages: 1000,
  passed: 1000,
  dkim_passed: 1000,
  spf_passed: 1000,
  quarantined: 0,
  rejected: 0,
  reporters: 2,
  last_seen_at: "2026-11-30T00:00:00Z",
  ...over,
});

test("the URL keeps a 30-day window and a domain, and drops the defaults", () => {
  expect(
    parseDmarcSearch({ window: "30d", domain: " 00000001-0000-7000-8000-0000000000d0 " }),
  ).toEqual({
    window: "30d",
    domain: "00000001-0000-7000-8000-0000000000d0",
  });
  expect(parseDmarcSearch({ window: "7d", domain: "" })).toEqual({});
  expect(parseDmarcSearch({ window: "1h" })).toEqual({});
  expect(
    changeDmarcSearch(
      { window: "30d", domain: "00000001-0000-7000-8000-0000000000d0" },
      { window: "7d" },
    ),
  ).toEqual({
    domain: "00000001-0000-7000-8000-0000000000d0",
  });
  expect(
    changeDmarcSearch({ domain: "00000001-0000-7000-8000-0000000000d0" }, { domain: undefined }),
  ).toEqual({});
  expect(dmarcHref({ domain: "00000001-0000-7000-8000-0000000000d0" })).toBe(
    "/infrastructure/dmarc?domain=00000001-0000-7000-8000-0000000000d0",
  );
});

test("the URL keeps the tab and the view, and drops their defaults", () => {
  expect(parseDmarcSearch({ tab: "threat", view: "reporter" })).toEqual({
    tab: "threat",
    view: "reporter",
  });
  expect(parseDmarcSearch({ tab: "noncompliant", view: "source" })).toEqual({});
  expect(parseDmarcSearch({ tab: "spoofed", view: "ip" })).toEqual({});
  expect(changeDmarcSearch({ tab: "threat" }, { tab: "noncompliant" })).toEqual({});
  expect(dmarcHref({ tab: "forwarded" })).toBe("/infrastructure/dmarc?tab=forwarded");
});

const google = { id: "google", name: "Google" };

test("sources group by domain into the instance, each known sender and each unknown address", () => {
  const groups = groupSources([
    source({}),
    source({
      source_ip: "198.51.100.21",
      classes: { compliant: 10, forwarded: 0, noncompliant: 0, threat: 0 },
      messages: 10,
      passed: 10,
      reporters: 3,
    }),
    source({
      source_ip: "209.85.220.41",
      ours: false,
      ptr: "mail-sor-f41.google.com",
      sender: google,
      classes: { compliant: 90, forwarded: 0, noncompliant: 10, threat: 0 },
      messages: 100,
      fix: "workspace_dkim",
    }),
    source({
      source_ip: "209.85.220.69",
      ours: false,
      ptr: "mail-sor-f69.google.com",
      sender: google,
      classes: { compliant: 0, forwarded: 20, noncompliant: 0, threat: 0 },
      messages: 20,
    }),
    source({
      domain_id: "00000003-0000-7000-8000-0000000000d0",
      domain: "example.net",
      source_ip: "209.85.220.42",
      ours: false,
      sender: google,
    }),
    source({
      source_ip: "203.0.113.66",
      ours: false,
      ptr: "host.unknown.example",
      ptr_confirmed: false,
      classes: { compliant: 0, forwarded: 0, noncompliant: 0, threat: 5 },
      messages: 5,
    }),
  ]);
  expect(groups.map((g) => [g.domain, g.name, g.kind])).toEqual([
    ["example.com", "Afluem", "ours"],
    ["example.com", "Google", "known"],
    ["example.net", "Google", "known"],
    ["example.com", "203.0.113.66", "unknown"],
  ]);
  const [ours, workspace, , unknown] = groups;
  expect(ours?.sources.map((s) => s.source_ip)).toEqual(["198.51.100.20", "198.51.100.21"]);
  expect(ours?.reporters).toBe(3);
  expect(workspace).toMatchObject({
    detail: "Known sender google.com",
    messages: 120,
    classes: { compliant: 90, forwarded: 20, noncompliant: 10, threat: 0 },
    fix: "workspace_dkim",
  });
  expect(unknown?.detail).toBe("Unknown, no sender in the catalog");
  expect(groupsIn(groups, "threat").map((g) => g.name)).toEqual(["203.0.113.66"]);
  expect(groupsIn(groups, "compliant").map((g) => g.name)).toEqual(["Afluem", "Google", "Google"]);
  expect(tabCounts(groups)).toEqual({ compliant: 3, forwarded: 1, noncompliant: 1, threat: 1 });
  expect(rankBy("source", groups, []).map((r) => [r.label, r.messages, r.passed])).toEqual([
    ["Google", 1120, 1090],
    ["Afluem", 1010, 1010],
    ["203.0.113.66", 5, 0],
  ]);
  expect(rankBy("domain", groups, []).map((r) => r.label)).toEqual(["example.com", "example.net"]);
});

test("a pass rate reads neutral from 98%, warn from half, and fail under it", () => {
  expect(rateTone(0.98)).toBe("neutral");
  expect(rateTone(null)).toBe("neutral");
  expect(rateTone(0.62)).toBe("warn");
  expect(rateTone(0.12)).toBe("fail");
});

test("what receivers did with an address's failing mail", () => {
  const failing = {
    classes: { compliant: 0, forwarded: 0, noncompliant: 10, threat: 0 },
    messages: 10,
    passed: 0,
  };
  expect(disposition(source({ ...failing }))).toEqual({ kind: "warn", word: "Delivered" });
  expect(disposition(source({ ...failing, quarantined: 10 }))).toEqual({
    kind: "ok",
    word: "Quarantined",
  });
  expect(disposition(source({ ...failing, quarantined: 4, rejected: 6 }))).toEqual({
    kind: "ok",
    word: "Quarantined, rejected",
  });
  expect(disposition(source({ ...failing, rejected: 3 }))).toEqual({
    kind: "warn",
    word: "Partly rejected",
  });
});

test("a domain at p=none with failing senders is named with them, the most failing first", () => {
  const report = (domain_id: string, domain: string, policy: string, end: string) => ({
    id: `${domain_id}-${end}`,
    domain_id,
    domain,
    org_name: "google.com",
    report_id: "1",
    begin: end,
    end,
    policy,
    messages: 1,
    passed: 1,
    received_at: end,
  });
  const groups = groupSources([
    source({
      ours: false,
      sender: google,
      source_ip: "209.85.220.41",
      classes: { compliant: 0, forwarded: 0, noncompliant: 3, threat: 0 },
    }),
    source({
      ours: false,
      source_ip: "203.0.113.66",
      classes: { compliant: 0, forwarded: 0, noncompliant: 0, threat: 9 },
    }),
  ]);
  const reports = [
    report("00000001-0000-7000-8000-0000000000d0", "example.com", "none", "2026-11-30T00:00:00Z"),
    report(
      "00000001-0000-7000-8000-0000000000d0",
      "example.com",
      "quarantine",
      "2026-11-29T00:00:00Z",
    ),
  ];
  expect(unprotected(groups, reports)).toEqual([
    {
      domainId: "00000001-0000-7000-8000-0000000000d0",
      domain: "example.com",
      failing: ["203.0.113.66", "Google"],
    },
  ]);
  expect(unprotected(groups, [reports[1] as (typeof reports)[number]])).toEqual([]);
});

test("fixes name the domain and the sender", () => {
  const [g] = groupSources([source({ ours: false, sender: { id: "sendgrid", name: "SendGrid" } })]);
  if (!g) throw new Error("no group");
  expect(fixText("sender", g)).toContain("Authenticate example.com in SendGrid");
  expect(fixText("workspace_dkim", g)).toContain(
    "Turn on DKIM for example.com in the Google Workspace",
  );
  expect(fixText("microsoft_auth", g)).toContain("spf.protection.outlook.com");
  expect(shortDay("2026-11-05")).toBe("Nov 5");
});

test("the series drops today while nothing reported it", () => {
  const d = (day: string, compliant: number) => ({
    day,
    compliant,
    forwarded: 0,
    noncompliant: 0,
    threat: 0,
  });
  expect(
    reportedDays([d("2026-11-29", 5), d("2026-11-30", 0)], "2026-11-30").map((x) => x.day),
  ).toEqual(["2026-11-29"]);
  expect(reportedDays([d("2026-11-29", 5), d("2026-11-30", 1)], "2026-11-30")).toHaveLength(2);
  expect(reportedDays([d("2026-11-29", 0)], "2026-11-30")).toHaveLength(1);
});
