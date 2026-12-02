import { ApiError } from "../errors.ts";
import type {
  DmarcReport,
  DmarcReportList,
  DmarcSource,
  DmarcSourceList,
  DmarcWindow,
  ListDmarcReportsQuery,
  ListDmarcSourcesQuery,
} from "../types.ts";
import { hashText, noise } from "./random.ts";
import { iso } from "./wire.ts";

const DAY = 86_400;

interface Sender {
  domainId: string;
  domain: string;
  ip: string;
  ours: boolean;
  daily: number;
  dkim: number;
  spf: number;
}

/** Who sends as the mock's domains: the instance's addresses, a provider the owner set up, and spoofers. example.org publishes no DMARC record, so no report names it. */
const SENDERS: Sender[] = [
  {
    domainId: "dom_01",
    domain: "example.com",
    ip: "198.51.100.20",
    ours: true,
    daily: 2600,
    dkim: 0.999,
    spf: 0.998,
  },
  {
    domainId: "dom_01",
    domain: "example.com",
    ip: "198.51.100.21",
    ours: true,
    daily: 1300,
    dkim: 1,
    spf: 1,
  },
  {
    domainId: "dom_01",
    domain: "example.com",
    ip: "209.85.220.41",
    ours: false,
    daily: 170,
    dkim: 1,
    spf: 1,
  },
  {
    domainId: "dom_01",
    domain: "example.com",
    ip: "203.0.113.66",
    ours: false,
    daily: 5,
    dkim: 0,
    spf: 0,
  },
  {
    domainId: "dom_03",
    domain: "example.net",
    ip: "198.51.100.23",
    ours: true,
    daily: 600,
    dkim: 1,
    spf: 0.62,
  },
  {
    domainId: "dom_03",
    domain: "example.net",
    ip: "192.0.2.150",
    ours: false,
    daily: 2,
    dkim: 0,
    spf: 0,
  },
];

const ORGS = [
  { name: "google.com", email: "noreply-dmarc-support@google.com", share: 0.6 },
  { name: "Outlook.com", email: "dmarcreport@microsoft.com", share: 0.3 },
  { name: "Yahoo", email: "dmarchelp@yahooinc.com", share: 0.1 },
];

interface Row {
  sender: Sender;
  org: (typeof ORGS)[number];
  end: number;
  messages: number;
  dkim: number;
  spf: number;
  passed: number;
}

/** One row per day, organization and sender over the last 30 days; a day's report ends at midnight UTC. */
function rows(now: number): Row[] {
  const midnight = Math.floor(now / DAY) * DAY;
  const out: Row[] = [];
  for (let d = 0; d < 30; d += 1) {
    const end = midnight - d * DAY;
    for (const org of ORGS) {
      for (const sender of SENDERS) {
        const seed = hashText(`${sender.ip}|${org.name}`) + d * 7919;
        const messages = Math.round(sender.daily * org.share * (0.85 + 0.3 * noise(seed)));
        if (messages === 0) continue;
        const dkim = Math.round(messages * sender.dkim);
        const spf = Math.round(messages * sender.spf);
        out.push({ sender, org, end, messages, dkim, spf, passed: Math.max(dkim, spf) });
      }
    }
  }
  return out;
}

function filter(query: { window?: DmarcWindow; domain?: string; limit?: number }, now: number) {
  if (query.window !== undefined && query.window !== "7d" && query.window !== "30d") {
    throw new ApiError(400, "window must be one of 7d, 30d");
  }
  if (query.limit !== undefined && (query.limit < 1 || query.limit > 500)) {
    throw new ApiError(400, "limit must be between 1 and 500");
  }
  const window: DmarcWindow = query.window ?? "7d";
  const from = now - (window === "30d" ? 30 : 7) * DAY;
  const kept = rows(now).filter(
    (r) => r.end > from && (query.domain === undefined || r.sender.domainId === query.domain),
  );
  return { window, from, kept, limit: query.limit ?? 100 };
}

export function listDmarcSources(
  query: ListDmarcSourcesQuery,
  now: number,
  fresh: boolean,
): DmarcSourceList {
  const { window, from, kept, limit } = filter(query, now);
  const by = new Map<string, DmarcSource & { orgs: Set<string>; seen: number }>();
  for (const r of fresh ? [] : kept) {
    const k = `${r.sender.domainId}|${r.sender.ip}`;
    const s = by.get(k) ?? {
      domain_id: r.sender.domainId,
      domain: r.sender.domain,
      source_ip: r.sender.ip,
      ours: r.sender.ours,
      messages: 0,
      passed: 0,
      dkim_passed: 0,
      spf_passed: 0,
      quarantined: 0,
      rejected: 0,
      reporters: 0,
      last_seen: "",
      orgs: new Set<string>(),
      seen: 0,
    };
    s.messages += r.messages;
    s.passed += r.passed;
    s.dkim_passed += r.dkim;
    s.spf_passed += r.spf;
    s.quarantined += r.messages - r.passed;
    s.orgs.add(r.org.name);
    s.seen = Math.max(s.seen, r.end);
    by.set(k, s);
  }
  const data = [...by.values()]
    .sort((a, b) => b.messages - a.messages || a.domain.localeCompare(b.domain))
    .slice(0, limit)
    .map(({ orgs, seen, ...s }) => ({ ...s, reporters: orgs.size, last_seen: iso(seen) }));
  return { window, from: iso(from), data };
}

export function listDmarcReports(
  query: ListDmarcReportsQuery,
  now: number,
  fresh: boolean,
): DmarcReportList {
  const { window, from, kept, limit } = filter(query, now);
  const by = new Map<string, DmarcReport>();
  for (const r of fresh ? [] : kept) {
    const id = `${r.org.name}|${r.sender.domainId}|${r.end}`;
    const report = by.get(id) ?? {
      id: `dmr_${hashText(id).toString(36)}`,
      domain_id: r.sender.domainId,
      domain: r.sender.domain,
      org_name: r.org.name,
      org_email: r.org.email,
      report_id: String(hashText(`${id}|report`) * 4096 + (r.end % 4096)),
      begin: iso(r.end - DAY),
      end: iso(r.end),
      policy: "quarantine",
      messages: 0,
      passed: 0,
      received_at: iso(r.end + 3600 + Math.round(noise(hashText(id)) * 5 * 3600)),
    };
    report.messages += r.messages;
    report.passed += r.passed;
    by.set(id, report);
  }
  const data = [...by.values()]
    .sort((a, b) => b.end.localeCompare(a.end) || a.org_name.localeCompare(b.org_name))
    .slice(0, limit);
  return { window, from: iso(from), data };
}
