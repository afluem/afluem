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
  /** How many kinds of failure the range holds: certificate-expired, sts-policy-invalid. */
  failureTypes: number;
}

export function tlsTotals(reports: TlsReport[]): TlsTotals {
  const t: TlsTotals = {
    sessions: 0,
    failed: 0,
    reporters: new Set(reports.map((r) => r.org_name)).size,
    failureTypes: new Set(
      reports.flatMap((r) => r.policies.flatMap((p) => p.failures.map((f) => f.result_type))),
    ).size,
  };
  for (const r of reports) {
    for (const p of r.policies) {
      t.sessions += p.successful + p.failed;
      t.failed += p.failed;
    }
  }
  return t;
}

/** One reporter: every session it reported in the range, how many failed, and its newest report. */
export interface ReporterRow {
  org: string;
  contact?: string;
  sessions: number;
  failed: number;
  last: string;
}

export function reporterRows(reports: TlsReport[]): ReporterRow[] {
  const by = new Map<string, ReporterRow>();
  for (const r of reports) {
    const row = by.get(r.org_name) ?? {
      org: r.org_name,
      contact: r.contact,
      sessions: 0,
      failed: 0,
      last: r.end,
    };
    for (const p of r.policies) {
      row.sessions += p.successful + p.failed;
      row.failed += p.failed;
    }
    if (r.end > row.last) row.last = r.end;
    by.set(r.org_name, row);
  }
  return [...by.values()].sort((a, b) => b.failed - a.failed || b.sessions - a.sessions);
}

/** One kind of failure at one host: the sessions it cost, who saw it and when it last happened. */
export interface FailureRow {
  id: string;
  type: string;
  host: string;
  sendingIp?: string;
  sessions: number;
  reporters: string[];
  last: string;
}

export function failureRows(reports: TlsReport[]): FailureRow[] {
  const by = new Map<string, FailureRow>();
  for (const r of reports) {
    for (const p of r.policies) {
      for (const f of p.failures) {
        const host = f.receiving_mx_hostname ?? p.policy_domain;
        const id = `${f.result_type}|${host}`;
        const row = by.get(id) ?? {
          id,
          type: f.result_type,
          host,
          sendingIp: f.sending_mta_ip,
          sessions: 0,
          reporters: [],
          last: r.end,
        };
        row.sessions += f.failed_session_count;
        if (!row.reporters.includes(r.org_name)) row.reporters.push(r.org_name);
        if (r.end > row.last) row.last = r.end;
        by.set(id, row);
      }
    }
  }
  return [...by.values()].sort((a, b) => b.sessions - a.sessions);
}

const FAILURE_WORDS: Record<string, string> = {
  "certificate-expired": "the certificate had expired",
  "certificate-host-mismatch": "the certificate does not name the host",
  "certificate-not-trusted": "the certificate is not trusted",
  "starttls-not-supported": "the host did not offer STARTTLS",
  "validation-failure": "the certificate did not validate",
  "sts-policy-fetch-error": "the MTA-STS policy could not be fetched",
  "sts-policy-invalid": "the MTA-STS policy is not valid",
  "sts-webpki-invalid": "the MTA-STS policy host has no valid certificate",
  "tlsa-invalid": "the TLSA record is not valid",
  "dnssec-invalid": "DNSSEC did not validate",
  "dane-required": "DANE was required and missing",
};

/** A failure type in words, for the alert: "the certificate had expired". */
export const failureWords = (type: string) => FAILURE_WORDS[type] ?? type;
