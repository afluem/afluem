import { expect, test } from "vitest";
import type { TlsReport } from "../api/index.ts";
import { parseTlsReportsSearch, reportRows, tlsTotals } from "./tls-reports-model.ts";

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
  });
});

test("only 30d leaves the default window in the URL", () => {
  expect(parseTlsReportsSearch({ window: "30d" })).toEqual({ window: "30d" });
  expect(parseTlsReportsSearch({ window: "7d" })).toEqual({});
  expect(parseTlsReportsSearch({ window: "1h" })).toEqual({});
});
