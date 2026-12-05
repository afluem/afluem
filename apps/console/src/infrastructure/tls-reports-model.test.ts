import { expect, test } from "vitest";
import type { TlsReport } from "../api/index.ts";
import {
  failureRows,
  failureWords,
  parseTlsReportsSearch,
  reporterRows,
  reportRows,
  tlsTotals,
} from "./tls-reports-model.ts";

const REPORT: TlsReport = {
  id: "r1",
  org_name: "google.com",
  report_id: "g-1",
  begin: "2026-11-29T00:00:00Z",
  end: "2026-11-29T23:59:59Z",
  received_at: "2026-11-30T02:00:00Z",
  policies: [
    {
      policy_type: "sts",
      policy_domain: "mail.example.com",
      successful: 90,
      failed: 3,
      failures: [
        { result_type: "certificate-expired", failed_session_count: 2 },
        { result_type: "certificate-expired", failed_session_count: 1 },
      ],
    },
    {
      policy_type: "sts",
      policy_domain: "bounce.example.com",
      successful: 7,
      failed: 0,
      failures: [],
    },
  ],
};

test("a row per policy, with its sessions and the distinct failure results", () => {
  expect(reportRows([REPORT])).toEqual([
    {
      id: "r1|sts|mail.example.com",
      day: "2026-11-29",
      org: "google.com",
      domain: "mail.example.com",
      type: "sts",
      sessions: 93,
      failed: 3,
      results: "certificate-expired",
    },
    {
      id: "r1|sts|bounce.example.com",
      day: "2026-11-29",
      org: "google.com",
      domain: "bounce.example.com",
      type: "sts",
      sessions: 7,
      failed: 0,
      results: "",
    },
  ]);
  expect(tlsTotals([REPORT, { ...REPORT, id: "r2" }])).toEqual({
    sessions: 200,
    failed: 6,
    reporters: 1,
    failureTypes: 1,
  });
});

test("only 30d leaves the default window in the URL", () => {
  expect(parseTlsReportsSearch({ window: "30d" })).toEqual({ window: "30d" });
  expect(parseTlsReportsSearch({ window: "7d" })).toEqual({});
  expect(parseTlsReportsSearch({ window: "1h" })).toEqual({});
});

const OTHER: TlsReport = {
  ...REPORT,
  id: "r3",
  org_name: "microsoft.com",
  end: "2026-11-30T23:59:59Z",
  policies: [
    {
      policy_type: "sts",
      policy_domain: "mail.example.com",
      successful: 40,
      failed: 1,
      failures: [
        {
          result_type: "certificate-expired",
          receiving_mx_hostname: "mail.example.com",
          sending_mta_ip: "198.51.100.24",
          failed_session_count: 1,
        },
      ],
    },
  ],
};

test("a reporter sums its sessions and failures, the ones with failures first", () => {
  expect(reporterRows([REPORT, OTHER]).map((r) => [r.org, r.sessions, r.failed, r.last])).toEqual([
    ["google.com", 100, 3, "2026-11-29T23:59:59Z"],
    ["microsoft.com", 41, 1, "2026-11-30T23:59:59Z"],
  ]);
});

test("a failure type at one host adds up across reports and names who saw it", () => {
  const rows = failureRows([REPORT, OTHER]);
  expect(rows).toEqual([
    {
      id: "certificate-expired|mail.example.com",
      type: "certificate-expired",
      host: "mail.example.com",
      sendingIp: undefined,
      sessions: 4,
      reporters: ["google.com", "microsoft.com"],
      last: "2026-11-30T23:59:59Z",
    },
  ]);
  expect(failureWords("certificate-expired")).toBe("the certificate had expired");
  expect(failureWords("something-new")).toBe("something-new");
});
