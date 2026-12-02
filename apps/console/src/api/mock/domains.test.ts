import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { checkDomain, getDomain, listDomains } from "./domains.ts";

const NOW = new Date("2026-11-30T14:37:12Z");

test("lists failing domains first, then attention, pending and verified", () => {
  const { data } = listDomains(NOW);
  expect(data.map((d) => [d.name, d.status])).toEqual([
    ["example.com", "failing"],
    ["example.net", "attention"],
    ["example.org", "attention"],
    ["news.example.com", "pending"],
  ]);
  expect(data[0]).not.toHaveProperty("dns_records");
});

test("a record that differs shows what DNS returned, and a missing DMARC only warns", () => {
  const com = getDomain("dom_01", NOW);
  const rp = com.dns_records.find((r) => r.kind === "return_path");
  expect(rp).toMatchObject({
    state: "mismatch",
    severity: "fail",
    type: "CNAME",
    host: "bounce",
    found: "bounce.example.net",
  });
  const org = getDomain("dom_02", NOW);
  expect(org.dns_records.find((r) => r.kind === "dmarc")).toMatchObject({
    state: "missing",
    severity: "warn",
  });
  expect(org.last_check?.queries.find((q) => q.kind === "dmarc")?.answer).toBe("NXDOMAIN");
});

test("a domain outside the hostname's organization authorizes its DMARC reports", () => {
  const net = getDomain("dom_03", NOW);
  expect(net.dns_records.find((r) => r.kind === "dmarc_report")).toMatchObject({
    state: "missing",
    severity: "warn",
    type: "TXT",
    host: "example.net._report._dmarc.mail.example.com.",
    expected: "v=DMARC1",
  });
  expect(net.last_check?.queries.find((q) => q.kind === "dmarc_report")?.question).toBe(
    "TXT example.net._report._dmarc.mail.example.com",
  );
  expect(getDomain("dom_04", NOW).dns_records.some((r) => r.kind === "dmarc_report")).toBe(false);
});

test("the DKIM key is a 44 character base64 value that does not repeat itself", () => {
  const key =
    getDomain("dom_03", NOW)
      .dns_records.find((r) => r.kind === "dkim")
      ?.expected.split("p=")[1] ?? "";
  expect(key).toMatch(/^[A-Za-z0-9+/]{43}=$/);
  expect(new Set(key).size).toBeGreaterThan(20);
});

test("a pending domain has no check until one runs", () => {
  expect(getDomain("dom_04", NOW).last_check).toBeUndefined();
  const later = new Date(NOW.getTime() + 60_000);
  const checked = checkDomain("dom_04", later);
  expect(checked.checked_at).toBe("2026-11-30T14:38:12Z");
  expect(checked.status).toBe("verified");
  expect(checked.last_check?.queries).toHaveLength(5);
});

test("an unknown domain answers 404", () => {
  expect(() => getDomain("dom_99", NOW)).toThrow(ApiError);
});

test("a domain added by hand is pending, then every record is missing until it is published", async () => {
  const { addDomain } = await import("./domains.ts");
  const d = addDomain("Mail.Acme-Example.com.", NOW);
  expect(d).toMatchObject({ name: "mail.acme-example.com", status: "pending" });
  expect(checkDomain(d.id, NOW).dns_records.map((r) => r.state)).toEqual([
    "missing",
    "missing",
    "missing",
    "missing",
    "missing",
    "missing",
  ]);
  expect(() => addDomain("mail.acme-example.com", NOW)).toThrow(/already/);
  expect(() => addDomain("not a domain", NOW)).toThrow(ApiError);
});

test("each domain has a tracking CNAME at click to the instance's tracking host", () => {
  const net = getDomain("dom_03", NOW);
  expect(net.dns_records.find((r) => r.kind === "tracking")).toMatchObject({
    state: "verified",
    severity: "ok",
    type: "CNAME",
    host: "click",
    expected: "track.mail.example.com",
  });
  expect(net.last_check?.queries.find((q) => q.kind === "tracking")?.question).toBe(
    "CNAME click.example.net",
  );
});

test("a subdomain is added like any domain, and a missing tracking CNAME only warns", async () => {
  const { addDomain } = await import("./domains.ts");
  const d = addDomain("news.example.net", NOW);
  expect(d).toMatchObject({ name: "news.example.net", status: "pending" });
  const checked = checkDomain(d.id, NOW);
  expect(checked.dns_records.find((r) => r.kind === "tracking")).toMatchObject({
    state: "missing",
    severity: "warn",
    host: "click",
  });
  expect(checked.status).toBe("failing");
});
