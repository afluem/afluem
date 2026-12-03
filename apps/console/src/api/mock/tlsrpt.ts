import { ApiError } from "../errors.ts";
import type { DmarcWindow, ListTlsReportsQuery, TlsReport, TlsReportList } from "../types.ts";
import { iso } from "./wire.ts";

const DAY = 86_400;

interface Org {
  name: string;
  daily: number;
}

/** Senders that report TLS to the instance's inbound; one of them saw the hostname's certificate expired for a day. */
const ORGS: Org[] = [
  { name: "google.com", daily: 140 },
  { name: "microsoft.com", daily: 60 },
];

const EXPIRED_DAY = 3;

function report(org: Org, ago: number, today: number): TlsReport {
  const begin = today - ago * DAY;
  const failed = org.name === "google.com" && ago === EXPIRED_DAY ? 4 : 0;
  return {
    id: `tlr_${org.name.split(".")[0]}_${ago}`,
    org_name: org.name,
    contact: `smtp-tls-reporting@${org.name}`,
    report_id: `${iso(begin).slice(0, 10)}_${org.name}`,
    begin: iso(begin),
    end: iso(begin + DAY - 1),
    received_at: iso(begin + DAY + 7200),
    policies: [
      {
        policy_type: "sts",
        policy_domain: "mail.example.com",
        successful: org.daily - failed,
        failed,
        failures: failed
          ? [
              {
                result_type: "certificate-expired",
                sending_mta_ip: "198.51.100.24",
                receiving_mx_hostname: "mail.example.com",
                failed_session_count: failed,
              },
            ]
          : [],
      },
      {
        policy_type: "sts",
        policy_domain: "bounce.example.com",
        successful: Math.round(org.daily / 10),
        failed: 0,
        failures: [],
      },
    ],
  };
}

export function listTlsReports(
  query: ListTlsReportsQuery,
  now: number,
  fresh: boolean,
): TlsReportList {
  if (query.window !== undefined && query.window !== "7d" && query.window !== "30d") {
    throw new ApiError(400, "window must be one of 7d, 30d");
  }
  if (query.limit !== undefined && (query.limit < 1 || query.limit > 500)) {
    throw new ApiError(400, "limit must be between 1 and 500");
  }
  const window: DmarcWindow = query.window ?? "7d";
  const from = now - (window === "30d" ? 30 : 7) * DAY;
  const today = now - (now % DAY);
  const data: TlsReport[] = [];
  for (let ago = 1; !fresh && ago <= 30; ago++) {
    for (const org of ORGS) {
      const r = report(org, ago, today);
      if (Date.parse(r.end) / 1000 > from) data.push(r);
    }
  }
  return { window, from: iso(from), data: data.slice(0, query.limit ?? 100) };
}
