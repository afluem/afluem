import { ApiError } from "../errors.ts";
import type {
  CheckStatus,
  DnsRecordCheck,
  DomainDetail,
  DomainList,
  DomainStatus,
  DomainTracking,
  DomainUpdate,
  RecordKind,
  RecordState,
} from "../types.ts";
import { noise } from "./random.ts";
import { iso, uuidOf } from "./wire.ts";

interface MockDomain {
  id: string;
  name: string;
  ageDays: number;
  createdAt?: number;
  found: Partial<Record<RecordKind, string | null>>;
  pending?: boolean;
  added?: boolean;
  tracking: { opens: boolean; clicks: boolean; subdomain: string };
}

const OFF = () => ({ opens: false, clicks: false, subdomain: "click" });

const DOMAINS: MockDomain[] = [
  {
    id: "00000001-0000-7000-8000-0000000000d0",
    name: "example.com",
    ageDays: 210,
    found: { return_path: "bounce.example.net" },
    tracking: { opens: true, clicks: true, subdomain: "click" },
  },
  {
    id: "00000002-0000-7000-8000-0000000000d0",
    name: "example.org",
    ageDays: 96,
    found: { dmarc: null, tracking: null },
    tracking: { opens: true, clicks: false, subdomain: "click" },
  },
  {
    id: "00000003-0000-7000-8000-0000000000d0",
    name: "example.net",
    ageDays: 41,
    found: {},
    tracking: { opens: false, clicks: true, subdomain: "links" },
  },
  {
    id: "00000004-0000-7000-8000-0000000000d0",
    name: "news.example.com",
    ageDays: 0,
    found: {},
    pending: true,
    tracking: OFF(),
  },
];

const KEY_CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

function dkimKey(name: string) {
  let seed = 0;
  for (const c of name) seed = (seed * 31 + c.charCodeAt(0)) % 2_147_483_647;
  const chars = Array.from(
    { length: 43 },
    (_, k) => KEY_CHARS[Math.floor(noise(seed * 7 + k * 104_729) * 64)] ?? "A",
  );
  return `${chars.join("")}=`;
}

function expected(
  name: string,
  subdomain: string,
): Record<RecordKind, { type: "TXT" | "CNAME"; host: string; value: string }> {
  return {
    spf: { type: "TXT", host: "@", value: "v=spf1 include:_spf.mail.example.com -all" },
    dkim: { type: "TXT", host: "afl1._domainkey", value: `v=DKIM1; k=rsa; p=${dkimKey(name)}` },
    dmarc: {
      type: "TXT",
      host: "_dmarc",
      value: "v=DMARC1; p=quarantine; rua=mailto:dmarc@mail.example.com",
    },
    return_path: { type: "CNAME", host: "bounce", value: "mail.example.com" },
    tracking: { type: "CNAME", host: subdomain, value: "track.mail.example.com" },
    mta_sts: { type: "CNAME", host: "_mta-sts.bounce", value: "_mta-sts.mail.example.com" },
    mta_sts_host: { type: "CNAME", host: "mta-sts.bounce", value: "mail.example.com" },
    tls_rpt: { type: "CNAME", host: "_smtp._tls.bounce", value: "_smtp._tls.mail.example.com" },
    dmarc_report: {
      type: "TXT",
      host: `${name}._report._dmarc.mail.example.com.`,
      value: "v=DMARC1",
    },
  };
}

const tracks = (d: MockDomain) => d.tracking.opens || d.tracking.clicks;

/** A domain outside the hostname's organization also authorizes the instance to receive its DMARC reports; the tracking CNAME is asked for only while opens or clicks are tracked. */
function kinds(d: MockDomain): RecordKind[] {
  const base: RecordKind[] = [
    "spf",
    "dkim",
    "dmarc",
    "return_path",
    ...(tracks(d) ? (["tracking"] as const) : []),
    "mta_sts",
    "mta_sts_host",
    "tls_rpt",
  ];
  return d.name === "example.com" || d.name.endsWith(".example.com")
    ? base
    : [...base, "dmarc_report"];
}

/** A missing DMARC or tracking CNAME, or a report authorization or MTA-STS or TLS-RPT CNAME in any state but verified, costs deliverability, reports or TLS to the return path; any other missing or wrong record stops mail or bounces. */
function severity(kind: RecordKind, state: RecordState): CheckStatus {
  if (state === "verified" || state === "pending") return "ok";
  if (["dmarc_report", "mta_sts", "mta_sts_host", "tls_rpt"].includes(kind)) return "warn";
  return (kind === "dmarc" || kind === "tracking") && state === "missing" ? "warn" : "fail";
}

const checkedAt = new Map<string, number>();

function lastChecked(d: MockDomain, now: number) {
  if (d.pending && !checkedAt.has(d.id)) return undefined;
  return checkedAt.get(d.id) ?? Math.floor(now / 900) * 900 + 60;
}

function records(d: MockDomain, checked: boolean): DnsRecordCheck[] {
  const want = expected(d.name, d.tracking.subdomain);
  return kinds(d).map((kind) => {
    const e = want[kind];
    const found = d.found[kind];
    const state: RecordState = !checked
      ? "pending"
      : found === undefined
        ? "verified"
        : found === null
          ? "missing"
          : "mismatch";
    return {
      kind,
      state,
      severity: severity(kind, state),
      type: e.type,
      host: e.host,
      expected: e.value,
      ...(typeof found === "string" ? { found } : {}),
    };
  });
}

/** A tracking CNAME waiting for its first check leaves the domain as it was: tracking is optional. */
function status(list: DnsRecordCheck[]): DomainStatus {
  if (list.some((r) => r.state === "pending" && r.kind !== "tracking")) return "pending";
  if (list.some((r) => r.severity === "fail")) return "failing";
  if (list.some((r) => r.severity === "warn")) return "attention";
  return "verified";
}

const ORDER: Record<DomainStatus, number> = { failing: 0, attention: 1, pending: 2, verified: 3 };

function trackingOf(d: MockDomain, list: DnsRecordCheck[]): DomainTracking {
  const { opens, clicks, subdomain } = d.tracking;
  const record = list.find((r) => r.kind === "tracking");
  return {
    opens,
    clicks,
    subdomain,
    host: `${subdomain}.${d.name}`,
    state: !record ? "off" : record.state === "verified" ? "active" : "pending",
  };
}

function detail(d: MockDomain, now: number): DomainDetail {
  const at = lastChecked(d, now);
  const list = records(d, at !== undefined);
  const fqdn = (host: string) =>
    host === "@" ? d.name : host.endsWith(".") ? host.slice(0, -1) : `${host}.${d.name}`;
  return {
    id: d.id,
    name: d.name,
    status: status(list),
    records: list.map(({ kind, state, severity: s }) => ({ kind, state, severity: s })),
    tracking: trackingOf(d, list),
    ...(at !== undefined ? { checked_at: iso(at) } : {}),
    created_at: iso(d.createdAt ?? now - d.ageDays * 86_400 - 3600),
    dns_records: list,
    ...(at !== undefined
      ? {
          last_check: {
            resolver: "192.0.2.53:53",
            queries: list.map((r, k) => ({
              kind: r.kind,
              question: `${r.type} ${fqdn(r.host)}`,
              answer:
                r.state === "missing"
                  ? "NXDOMAIN"
                  : r.type === "TXT"
                    ? `"${r.found ?? r.expected}"`
                    : (r.found ?? r.expected),
              ms: Math.round((9 + noise(at + k) * 16) * 10) / 10,
            })),
          },
        }
      : {}),
  };
}

const find = (id: string) => {
  const d = DOMAINS.find((x) => x.id === id);
  if (!d) throw new ApiError(404, `No domain ${id}.`);
  return d;
};

export function listDomains(now: Date, seeded = true): DomainList {
  const t = Math.floor(now.getTime() / 1000);
  const data = DOMAINS.filter((d) => seeded || d.added)
    .map((d) => {
      const { dns_records: _records, last_check: _check, ...domain } = detail(d, t);
      return domain;
    })
    .sort((a, b) => ORDER[a.status] - ORDER[b.status] || a.name.localeCompare(b.name));
  return { data };
}

export const getDomain = (id: string, now: Date) =>
  detail(find(id), Math.floor(now.getTime() / 1000));

/** Checks now: the check time moves, and a pending domain gets its first result. */
export function checkDomain(id: string, now: Date) {
  const d = find(id);
  checkedAt.set(d.id, Math.floor(now.getTime() / 1000));
  return detail(d, Math.floor(now.getTime() / 1000));
}

/** Adds a domain with nothing published yet: pending until checked, then every record missing. */
export function addDomain(name: string, now: Date) {
  const domain = name.trim().toLowerCase().replace(/\.$/, "");
  if (!/^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/.test(domain)) {
    throw new ApiError(400, "name must be a domain name, such as mail.example.com.");
  }
  if (DOMAINS.some((d) => d.name === domain))
    throw new ApiError(409, `${domain} is already on this instance.`, { code: "domain_exists" });
  const t = Math.floor(now.getTime() / 1000);
  const d: MockDomain = {
    id: uuidOf(DOMAINS.length + 1, 0xd0),
    name: domain,
    ageDays: 0,
    createdAt: t,
    found: {
      spf: null,
      dkim: null,
      dmarc: null,
      return_path: null,
      tracking: null,
      mta_sts: null,
      mta_sts_host: null,
      tls_rpt: null,
      dmarc_report: null,
    },
    pending: true,
    added: true,
    tracking: OFF(),
  };
  DOMAINS.push(d);
  return detail(d, t);
}

const LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

/** Turns opens and clicks on or off and moves the tracking host; a host turned on or moved waits for its CNAME. */
export function updateDomain(id: string, request: DomainUpdate, now: Date) {
  const d = find(id);
  const t = request.tracking ?? {};
  const subdomain = t.subdomain?.trim().toLowerCase() ?? d.tracking.subdomain;
  if (!LABEL.test(subdomain)) {
    throw new ApiError(
      400,
      "tracking.subdomain must be one DNS label of letters, digits and hyphens, such as click.",
    );
  }
  const was = { on: tracks(d), subdomain: d.tracking.subdomain };
  d.tracking = {
    opens: t.opens ?? d.tracking.opens,
    clicks: t.clicks ?? d.tracking.clicks,
    subdomain,
  };
  if (!was.on || subdomain !== was.subdomain) d.found.tracking = null;
  return detail(d, Math.floor(now.getTime() / 1000));
}
