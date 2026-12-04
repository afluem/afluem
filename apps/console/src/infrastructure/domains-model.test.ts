import { expect, test } from "vitest";
import { domainIssue, domainsSummary, RECORD_GROUPS } from "./domains-model.ts";

const rec = (kind: string, state: string, severity: string) =>
  ({ kind, state, severity }) as Parameters<typeof domainIssue>[0]["dns_records"][number];

test("a failing domain names the records that stop mail or bounces", () => {
  expect(
    domainIssue({
      name: "example.com",
      status: "failing",
      dns_records: [
        rec("spf", "verified", "ok"),
        rec("return_path", "mismatch", "fail"),
        rec("dmarc", "missing", "warn"),
      ],
    }),
  ).toEqual({
    tone: "fail",
    title: "Return-Path for example.com is not set up as this instance needs.",
    text: "A wrong record here stops mail or bounces. Publish the value below, then check the DNS again.",
  });
});

test("a domain that needs attention names what costs deliverability, and a pending one says what to do", () => {
  const warn = domainIssue({
    name: "example.org",
    status: "attention",
    dns_records: [rec("dmarc", "missing", "warn"), rec("tls_rpt", "mismatch", "warn")],
  });
  expect(warn?.tone).toBe("warn");
  expect(warn?.title).toBe(
    "DMARC and TLS reports for example.org are not set up as this instance needs.",
  );
  expect(domainIssue({ name: "news.example.com", status: "pending", dns_records: [] })?.tone).toBe(
    "info",
  );
  expect(
    domainIssue({
      name: "example.net",
      status: "verified",
      dns_records: [rec("spf", "verified", "ok")],
    }),
  ).toBeNull();
});

test("every record kind sits in one group, and the summary counts what needs a fix", () => {
  const kinds = RECORD_GROUPS.flatMap((g) => g.kinds);
  expect(new Set(kinds).size).toBe(kinds.length);
  expect(kinds).toHaveLength(9);
  expect(domainsSummary(["failing", "attention", "pending", "verified"])).toBe(
    "4 domains, 2 need a fix",
  );
  expect(domainsSummary(["failing"])).toBe("1 domain, 1 needs a fix");
  expect(domainsSummary(["verified", "verified"])).toBe("2 domains");
});
