import { expect, test } from "vitest";
import { ApiError } from "../errors.ts";
import { listTlsReports } from "./tlsrpt.ts";

const NOW = Date.parse("2026-11-30T14:37:12Z") / 1000;

test("lists the latest reports first, each about the hostname and a return path", () => {
  const list = listTlsReports({}, NOW, false);
  expect(list.window).toBe("7d");
  const [latest] = list.data;
  expect(latest).toMatchObject({ org_name: "google.com", begin: "2026-11-29T00:00:00Z" });
  expect(latest?.policies.map((p) => p.policy_domain)).toEqual([
    "mail.example.com",
    "bounce.example.com",
  ]);
  const expired = list.data.find((r) => r.policies.some((p) => p.failed > 0));
  expect(expired?.policies[0]?.failures[0]).toMatchObject({
    result_type: "certificate-expired",
    failed_session_count: 4,
  });
});

test("the window, the limit and a fresh instance", () => {
  expect(listTlsReports({ window: "30d" }, NOW, false).data.length).toBeGreaterThan(
    listTlsReports({}, NOW, false).data.length,
  );
  expect(listTlsReports({ limit: 1 }, NOW, false).data).toHaveLength(1);
  expect(listTlsReports({}, NOW, true).data).toEqual([]);
  expect(() => listTlsReports({ limit: 0 }, NOW, false)).toThrow(ApiError);
});
