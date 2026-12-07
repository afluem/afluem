import { ApiError } from "../errors.ts";
import type {
  DmarcClass,
  DmarcClassCounts,
  DmarcFix,
  DmarcReport,
  DmarcReportList,
  DmarcSender,
  DmarcSeries,
  DmarcSource,
  DmarcSourceList,
  DmarcWindow,
  GetDmarcSeriesQuery,
  ListDmarcReportsQuery,
  ListDmarcSourcesQuery,
} from "../types.ts";
import { hashText, noise } from "./random.ts";
import { checkLimit, iso, pageOf, uuidOf } from "./wire.ts";

const DAY = 86_400;

interface Sender {
  domainId: string;
  domain: string;
  ip: string;
  ours: boolean;
  daily: number;
  dkim: number;
  spf: number;
  /** The reverse DNS name and whether it resolves back to the address. */
  ptr?: string;
  confirmed?: boolean;
  sender?: DmarcSender;
  /** The class of the mail that fails DMARC, as the server's evidence puts it. */
  failing: Exclude<DmarcClass, "compliant">;
  fix?: DmarcFix;
}

/** Who sends as the mock's domains: the instance's addresses, a provider the owner set up, one set up wrong, a forwarder, and spoofers. example.org publishes no DMARC record, so no report names it. */
const SENDERS: Sender[] = [
  {
    domainId: "00000001-0000-7000-8000-0000000000d0",
    domain: "example.com",
    ip: "198.51.100.20",
    ours: true,
    daily: 2600,
    dkim: 0.999,
    spf: 0.998,
    ptr: "mta-1.mail.example.com",
    confirmed: true,
    failing: "noncompliant",
    fix: "instance",
  },
  {
    domainId: "00000001-0000-7000-8000-0000000000d0",
    domain: "example.com",
    ip: "198.51.100.21",
    ours: true,
    daily: 1300,
    dkim: 1,
    spf: 1,
    ptr: "mta-2.mail.example.com",
    confirmed: true,
    failing: "noncompliant",
    fix: "instance",
  },
  {
    domainId: "00000001-0000-7000-8000-0000000000d0",
    domain: "example.com",
    ip: "209.85.220.41",
    ours: false,
    daily: 170,
    dkim: 0,
    spf: 0.93,
    ptr: "mail-sor-f41.google.com",
    confirmed: true,
    sender: { id: "google", name: "Google" },
    failing: "noncompliant",
    fix: "workspace_dkim",
  },
  {
    domainId: "00000001-0000-7000-8000-0000000000d0",
    domain: "example.com",
    ip: "192.0.2.60",
    ours: false,
    daily: 90,
    dkim: 0.62,
    spf: 0,
    ptr: "o1.ptr4021.sendgrid.net",
    confirmed: true,
    sender: { id: "sendgrid", name: "SendGrid" },
    failing: "noncompliant",
    fix: "sender",
  },
  {
    domainId: "00000001-0000-7000-8000-0000000000d0",
    domain: "example.com",
    ip: "209.85.220.69",
    ours: false,
    daily: 24,
    dkim: 0,
    spf: 0,
    ptr: "mail-sor-f69.google.com",
    confirmed: true,
    sender: { id: "google", name: "Google" },
    failing: "forwarded",
  },
  {
    domainId: "00000001-0000-7000-8000-0000000000d0",
    domain: "example.com",
    ip: "203.0.113.66",
    ours: false,
    daily: 5,
    dkim: 0,
    spf: 0,
    failing: "threat",
  },
  {
    domainId: "00000003-0000-7000-8000-0000000000d0",
    domain: "example.net",
    ip: "198.51.100.23",
    ours: true,
    daily: 600,
    dkim: 1,
    spf: 0.62,
    ptr: "mta-3.mail.example.com",
    confirmed: true,
    failing: "noncompliant",
    fix: "instance",
  },
  {
    domainId: "00000003-0000-7000-8000-0000000000d0",
    domain: "example.net",
    ip: "192.0.2.150",
    ours: false,
    daily: 2,
    dkim: 0,
    spf: 0,
    ptr: "host150.unknown.example",
    confirmed: false,
    failing: "threat",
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

function filter(query: { window?: DmarcWindow; domain?: string }, now: number) {
  if (query.window !== undefined && query.window !== "7d" && query.window !== "30d") {
    throw new ApiError(400, "window must be one of 7d, 30d");
  }
  const window: DmarcWindow = query.window ?? "7d";
  const from = now - (window === "30d" ? 30 : 7) * DAY;
  const kept = rows(now).filter(
    (r) => r.end > from && (query.domain === undefined || r.sender.domainId === query.domain),
  );
  return { window, from, kept };
}

const CLASSES: DmarcClass[] = ["compliant", "forwarded", "noncompliant", "threat"];

function zero(): DmarcClassCounts {
  return { compliant: 0, forwarded: 0, noncompliant: 0, threat: 0 };
}

/** Adds a row's messages to counts: what passed is compliant, the rest takes the sender's failing class. */
function addRow(c: DmarcClassCounts, r: Row) {
  c.compliant += r.passed;
  c[r.sender.failing] += r.messages - r.passed;
}

export function listDmarcSources(
  query: ListDmarcSourcesQuery,
  now: number,
  fresh: boolean,
): DmarcSourceList {
  const { window, from, kept } = filter(query, now);
  checkLimit(query.limit);
  if (query.class !== undefined && !CLASSES.includes(query.class)) {
    throw new ApiError(400, "class must be one of compliant, forwarded, noncompliant, threat");
  }
  const totals = zero();
  const by = new Map<string, DmarcSource & { orgs: Set<string>; seen: number }>();
  for (const r of fresh ? [] : kept) {
    const k = `${r.sender.domainId}|${r.sender.ip}`;
    const s = by.get(k) ?? {
      domain_id: r.sender.domainId,
      domain: r.sender.domain,
      source_ip: r.sender.ip,
      ours: r.sender.ours,
      ...(r.sender.ptr === undefined ? {} : { ptr: r.sender.ptr }),
      ptr_confirmed: r.sender.confirmed ?? false,
      ...(r.sender.sender === undefined ? {} : { sender: r.sender.sender }),
      classes: zero(),
      messages: 0,
      passed: 0,
      dkim_passed: 0,
      spf_passed: 0,
      quarantined: 0,
      rejected: 0,
      reporters: 0,
      last_seen_at: "",
      orgs: new Set<string>(),
      seen: 0,
    };
    addRow(s.classes, r);
    addRow(totals, r);
    if (r.sender.fix !== undefined && r.messages > r.passed) s.fix = r.sender.fix;
    s.messages += r.messages;
    s.passed += r.passed;
    s.dkim_passed += r.dkim;
    s.spf_passed += r.spf;
    s.quarantined += r.messages - r.passed;
    s.orgs.add(r.org.name);
    s.seen = Math.max(s.seen, r.end);
    by.set(k, s);
  }
  const rank = (s: DmarcSource) =>
    query.class === undefined ? s.messages : s.classes[query.class];
  const data = [...by.values()]
    .filter((s) => rank(s) > 0)
    .sort(
      (a, b) =>
        rank(b) - rank(a) ||
        b.messages - a.messages ||
        a.domain.localeCompare(b.domain) ||
        a.source_ip.localeCompare(b.source_ip),
    );
  const {
    data: page,
    has_more,
    next_cursor,
  } = pageOf(data, query, ({ orgs, seen, ...s }) => ({
    ...s,
    reporters: orgs.size,
    last_seen_at: iso(seen),
  }));
  return {
    window,
    from: iso(from),
    totals,
    data: page,
    has_more,
    ...(next_cursor ? { next_cursor } : {}),
  };
}

export function getDmarcSeries(
  query: GetDmarcSeriesQuery,
  now: number,
  fresh: boolean,
): DmarcSeries {
  const { window, from, kept } = filter(query, now);
  const days = new Map<string, DmarcClassCounts>();
  for (let day = Math.floor(from / DAY) * DAY; day <= now; day += DAY) {
    days.set(iso(day).slice(0, 10), zero());
  }
  for (const r of fresh ? [] : kept) {
    const counts = days.get(iso(r.end - 1).slice(0, 10));
    if (counts !== undefined) addRow(counts, r);
  }
  return { window, from: iso(from), data: [...days].map(([day, c]) => ({ day, ...c })) };
}

export function listDmarcReports(
  query: ListDmarcReportsQuery,
  now: number,
  fresh: boolean,
): DmarcReportList {
  const { window, from, kept } = filter(query, now);
  checkLimit(query.limit);
  const by = new Map<string, DmarcReport>();
  for (const r of fresh ? [] : kept) {
    const id = `${r.org.name}|${r.sender.domainId}|${r.end}`;
    const report = by.get(id) ?? {
      id: uuidOf(hashText(id), 0xdd),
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
  const sorted = [...by.values()].sort(
    (a, b) => b.end.localeCompare(a.end) || a.org_name.localeCompare(b.org_name),
  );
  const { data, has_more, next_cursor } = pageOf(sorted, query, (r) => r);
  return { window, from: iso(from), data, has_more, ...(next_cursor ? { next_cursor } : {}) };
}
