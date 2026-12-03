import { DMARC_WINDOWS, type DmarcWindow, type TlsReport } from "../api/index.ts";

export const TLS_REPORTS_PATH = "/infrastructure/tls-reports";

export interface TlsReportsSearch {
  window?: DmarcWindow;
}

export function parseTlsReportsSearch(raw: Record<string, unknown>): TlsReportsSearch {
  if (DMARC_WINDOWS.includes(raw.window as DmarcWindow) && raw.window !== "7d") {
    return { window: raw.window as DmarcWindow };
  }
  return {};
}

/** One row of the table: a report's sessions under one policy. */
export interface TlsReportRow {
  id: string;
  day: string;
  org: string;
  domain: string;
  type: string;
  sessions: number;
  failed: number;
  results: string;
}

export function reportRows(reports: TlsReport[]): TlsReportRow[] {
  return reports.flatMap((r) =>
    r.policies.map((p) => ({
      id: `${r.id}|${p.policy_type}|${p.policy_domain}`,
      day: r.begin.slice(0, 10),
      org: r.org_name,
      domain: p.policy_domain,
      type: p.policy_type,
      sessions: p.successful + p.failed,
      failed: p.failed,
      results: [...new Set(p.failures.map((f) => f.result_type))].join(", "),
    })),
  );
}

export interface TlsTotals {
  sessions: number;
  failed: number;
  reporters: number;
}

export function tlsTotals(reports: TlsReport[]): TlsTotals {
  const t: TlsTotals = {
    sessions: 0,
    failed: 0,
    reporters: new Set(reports.map((r) => r.org_name)).size,
  };
  for (const r of reports) {
    for (const p of r.policies) {
      t.sessions += p.successful + p.failed;
      t.failed += p.failed;
    }
  }
  return t;
}
