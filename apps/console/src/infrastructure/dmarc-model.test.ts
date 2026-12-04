import { expect, test } from "vitest";
import type { DmarcSource } from "../api/index.ts";
import { changeDmarcSearch, dmarcHref, parseDmarcSearch, totals, verdict } from "./dmarc-model.ts";

const source = (over: Partial<DmarcSource>): DmarcSource => ({
  domain_id: "dom_01",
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
  last_seen: "2026-11-30T00:00:00Z",
  ...over,
});

test("the URL keeps a 30-day window and a domain, and drops the defaults", () => {
  expect(parseDmarcSearch({ window: "30d", domain: " dom_01 " })).toEqual({
    window: "30d",
    domain: "dom_01",
  });
  expect(parseDmarcSearch({ window: "7d", domain: "" })).toEqual({});
  expect(parseDmarcSearch({ window: "1h" })).toEqual({});
  expect(changeDmarcSearch({ window: "30d", domain: "dom_01" }, { window: "7d" })).toEqual({
    domain: "dom_01",
  });
  expect(changeDmarcSearch({ domain: "dom_01" }, { domain: undefined })).toEqual({});
  expect(dmarcHref({ domain: "dom_01" })).toBe("/infrastructure/dmarc?domain=dom_01");
});

test("a source passes from 98% of its messages; failing is a fault for the instance and a warning for others", () => {
  expect(verdict(source({ passed: 980 }))).toEqual({ kind: "ok", word: "Passes" });
  expect(verdict(source({ passed: 979 }))).toEqual({ kind: "fail", word: "Fails" });
  expect(verdict(source({ ours: false, passed: 0 }))).toEqual({ kind: "warn", word: "Fails" });
  expect(verdict(source({ ours: false }))).toEqual({ kind: "ok", word: "Passes" });
  expect(verdict(source({ messages: 0, passed: 0 }))).toEqual({ kind: "ok", word: "Passes" });
});

test("totals count the messages and the other sources that fail", () => {
  expect(
    totals([
      source({}),
      source({ ours: false, messages: 10, passed: 10 }),
      source({ ours: false, messages: 5, passed: 0 }),
    ]),
  ).toEqual({ messages: 1015, passed: 1010, others: 2, failingOthers: 1 });
});
