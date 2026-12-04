import {
  DMARC_WINDOWS,
  type DmarcClass,
  type DmarcClassCounts,
  type DmarcFix,
  type DmarcReport,
  type DmarcSource,
  type DmarcWindow,
} from "../api/index.ts";
import { stringifySearch } from "../search.ts";

export const DMARC_PATH = "/infrastructure/dmarc";

export const DMARC_CLASSES: DmarcClass[] = ["compliant", "noncompliant", "threat", "forwarded"];

export type DmarcView = "source" | "domain" | "reporter";
export const DMARC_VIEWS: DmarcView[] = ["source", "domain", "reporter"];

/** The share of a rate under which it reads as failing. */
export const PASSING = 0.98;

export interface DmarcSearch {
  window?: DmarcWindow;
  domain?: string;
  tab?: DmarcClass;
  view?: DmarcView;
}

/** The tab a page opens on: what someone has to fix first. */
export const DEFAULT_TAB: DmarcClass = "noncompliant";

export function parseDmarcSearch(raw: Record<string, unknown>): DmarcSearch {
  const search: DmarcSearch = {};
  if (DMARC_WINDOWS.includes(raw.window as DmarcWindow) && raw.window !== "7d") {
    search.window = raw.window as DmarcWindow;
  }
  if (typeof raw.domain === "string" && raw.domain.trim()) search.domain = raw.domain.trim();
  if (DMARC_CLASSES.includes(raw.tab as DmarcClass) && raw.tab !== DEFAULT_TAB) {
    search.tab = raw.tab as DmarcClass;
  }
  if (DMARC_VIEWS.includes(raw.view as DmarcView) && raw.view !== "source") {
    search.view = raw.view as DmarcView;
  }
  return search;
}

/** The defaults and an empty domain leave the URL. */
export function changeDmarcSearch(current: DmarcSearch, changes: Partial<DmarcSearch>) {
  const next: DmarcSearch = { ...current, ...changes };
  if (!next.window || next.window === "7d") delete next.window;
  if (!next.domain) delete next.domain;
  if (!next.tab || next.tab === DEFAULT_TAB) delete next.tab;
  if (!next.view || next.view === "source") delete next.view;
  return next;
}

export const dmarcHref = (search: DmarcSearch) => `${DMARC_PATH}${stringifySearch({ ...search })}`;

export const share = (part: number, whole: number) => (whole > 0 ? part / whole : null);

export const CLASS_LABEL: Record<DmarcClass, string> = {
  compliant: "Compliant",
  noncompliant: "Non-compliant",
  threat: "Threat",
  forwarded: "Forwarded",
};

/** What each tab lists, in one line under the tabs. */
export const CLASS_HELP: Record<DmarcClass, string> = {
  compliant: "Mail that passed DMARC: DKIM or SPF passed and aligned with the From domain.",
  noncompliant: "This instance or a known sender failed DMARC: a setting to fix.",
  threat:
    "A source no sender in the catalog matches failed DMARC: likely someone using the domain.",
  forwarded:
    "Mail that failed DMARC with evidence it was forwarded: the receiver says so, or the instance signed it and a mailbox provider passed it on.",
};

export const INSTANCE_NAME = "Afluem";

/** The addresses of one sender for one domain: the rows a tab lists, each opening to its addresses. */
export interface SourceGroup {
  key: string;
  domainId: string;
  domain: string;
  kind: "ours" | "known" | "unknown";
  /** The sender's name, the instance, or the address's reverse DNS name or address. */
  name: string;
  /** The line under the name. */
  detail: string;
  sources: DmarcSource[];
  classes: DmarcClassCounts;
  messages: number;
  dkimPassed: number;
  spfPassed: number;
  reporters: number;
  /** The fix of most of its non-compliant mail. */
  fix?: DmarcFix;
}

const zero = (): DmarcClassCounts => ({ compliant: 0, forwarded: 0, noncompliant: 0, threat: 0 });

/** The domain a reverse DNS name sits under, by its last two labels: "sendgrid.net". */
export const ptrDomain = (ptr: string) => ptr.split(".").slice(-2).join(".");

/** Puts the instance's addresses together, a known sender's addresses together, and each unknown address alone, per domain. */
export function groupSources(sources: DmarcSource[]): SourceGroup[] {
  const groups = new Map<string, SourceGroup>();
  const fixes = new Map<string, Map<DmarcFix, number>>();
  for (const s of sources) {
    const kind = s.ours ? "ours" : s.sender ? "known" : "unknown";
    const who =
      kind === "ours"
        ? "instance"
        : kind === "known"
          ? `sender:${s.sender?.id}`
          : `ip:${s.source_ip}`;
    const key = `${s.domain_id}|${who}`;
    let g = groups.get(key);
    if (!g) {
      const name =
        kind === "ours"
          ? INSTANCE_NAME
          : (s.sender?.name ?? (s.ptr && s.ptr_confirmed ? s.ptr : s.source_ip));
      const detail =
        kind === "ours"
          ? "Sends from the instance's addresses"
          : kind === "known"
            ? `Known sender ${s.ptr ? ptrDomain(s.ptr) : ""}`.trim()
            : "Unknown, no sender in the catalog";
      g = {
        key,
        domainId: s.domain_id,
        domain: s.domain,
        kind,
        name,
        detail,
        sources: [],
        classes: zero(),
        messages: 0,
        dkimPassed: 0,
        spfPassed: 0,
        reporters: 0,
      };
      groups.set(key, g);
      fixes.set(key, new Map());
    }
    g.sources.push(s);
    for (const c of DMARC_CLASSES) g.classes[c] += s.classes[c];
    g.messages += s.messages;
    g.dkimPassed += s.dkim_passed;
    g.spfPassed += s.spf_passed;
    g.reporters = Math.max(g.reporters, s.reporters);
    if (s.fix) {
      const f = fixes.get(key) as Map<DmarcFix, number>;
      f.set(s.fix, (f.get(s.fix) ?? 0) + s.classes.noncompliant);
    }
  }
  for (const g of groups.values()) {
    let best: [DmarcFix, number] | undefined;
    for (const entry of fixes.get(g.key) ?? []) {
      if (!best || entry[1] > best[1]) best = entry;
    }
    if (best) g.fix = best[0];
    g.sources.sort((a, b) => b.messages - a.messages || a.source_ip.localeCompare(b.source_ip));
  }
  return [...groups.values()];
}

/** The groups with mail in a class, the most of it first. */
export function groupsIn(groups: SourceGroup[], tab: DmarcClass) {
  return groups
    .filter((g) => g.classes[tab] > 0)
    .sort((a, b) => b.classes[tab] - a.classes[tab] || a.name.localeCompare(b.name));
}

/** How many groups each tab lists. */
export function tabCounts(groups: SourceGroup[]): Record<DmarcClass, number> {
  const out = { compliant: 0, forwarded: 0, noncompliant: 0, threat: 0 };
  for (const g of groups) for (const c of DMARC_CLASSES) if (g.classes[c] > 0) out[c] += 1;
  return out;
}

export interface RankedRow {
  label: string;
  messages: number;
  passed: number;
  mono: boolean;
}

/** Messages and passing messages by sending source, by domain or by reporter, the most first. */
export function rankBy(
  view: DmarcView,
  groups: SourceGroup[],
  reports: DmarcReport[],
): RankedRow[] {
  const rows = new Map<string, RankedRow>();
  const add = (label: string, messages: number, passed: number, mono: boolean) => {
    const r = rows.get(label) ?? { label, messages: 0, passed: 0, mono };
    r.messages += messages;
    r.passed += passed;
    rows.set(label, r);
  };
  if (view === "reporter") {
    for (const r of reports) add(r.org_name, r.messages, r.passed, false);
  } else {
    for (const g of groups) {
      if (view === "domain") add(g.domain, g.messages, g.classes.compliant, true);
      else add(g.name, g.messages, g.classes.compliant, g.kind === "unknown");
    }
  }
  return [...rows.values()].sort(
    (a, b) => b.messages - a.messages || a.label.localeCompare(b.label),
  );
}

/** A pass rate's tone: neutral at PASSING and above, warn above half, fail under it. */
export function rateTone(rate: number | null): "neutral" | "warn" | "fail" {
  if (rate === null || rate >= PASSING) return "neutral";
  return rate >= 0.5 ? "warn" : "fail";
}

/** What to change so a group's non-compliant mail passes, in a sentence. */
export function fixText(fix: DmarcFix, g: SourceGroup): string {
  switch (fix) {
    case "instance":
      return `This instance's own mail failed DMARC. Check the DKIM and Return-Path records of ${g.domain} on its page.`;
    case "workspace_dkim":
      return `Google signs this mail only with its default gappssmtp.com key, which never aligns with ${g.domain}. Turn on DKIM for ${g.domain} in the Google Workspace Admin console.`;
    case "microsoft_auth":
      return `Microsoft 365 sends this mail without a signature of ${g.domain}. Set up DKIM for ${g.domain} in Microsoft 365 and include spf.protection.outlook.com in its SPF record.`;
    case "sender":
      return `${g.name} sends this mail without DKIM or SPF aligned with ${g.domain}. Authenticate ${g.domain} in ${g.name} so every message carries DKIM d=${g.domain}.`;
  }
}

export const THREAT_TEXT =
  "No sender in the catalog matches this address's confirmed reverse DNS. If it sends for you, set up DKIM for the domain there; otherwise a quarantine or reject policy stops its mail.";

/** What receivers did with the failing mail of one address. */
export function disposition(s: DmarcSource): { kind: "ok" | "warn"; word: string } {
  const failing = s.messages - s.classes.compliant;
  const held = s.quarantined + s.rejected;
  if (failing <= 0 || held === 0) return { kind: "warn", word: "Delivered" };
  const words = [s.quarantined > 0 ? "quarantined" : "", s.rejected > 0 ? "rejected" : ""]
    .filter(Boolean)
    .join(", ");
  const word = words.charAt(0).toUpperCase() + words.slice(1);
  return held >= failing ? { kind: "ok", word } : { kind: "warn", word: `Partly ${words}` };
}

/** The latest policy each domain published, from the reports, the latest first. */
export function latestPolicies(reports: DmarcReport[]) {
  const out = new Map<string, { domain: string; policy: string }>();
  for (const r of reports)
    if (!out.has(r.domain_id)) out.set(r.domain_id, { domain: r.domain, policy: r.policy });
  return out;
}

/** A domain that publishes p=none while mail from a known sender or an unknown source fails it. */
export function unprotected(groups: SourceGroup[], reports: DmarcReport[]) {
  const policies = latestPolicies(reports);
  const out: { domainId: string; domain: string; failing: string[] }[] = [];
  for (const [domainId, p] of policies) {
    if (p.policy !== "none") continue;
    const failing = groups
      .filter((g) => g.domainId === domainId && g.classes.noncompliant + g.classes.threat > 0)
      .sort(
        (a, b) =>
          b.classes.noncompliant + b.classes.threat - (a.classes.noncompliant + a.classes.threat),
      )
      .map((g) => g.name);
    if (failing.length > 0) out.push({ domainId, domain: p.domain, failing });
  }
  return out;
}

/** The days of a series without today's when nothing reported it yet: receivers send a day's report the day after. */
export function reportedDays<T extends DmarcClassCounts & { day: string }>(
  days: T[],
  today: string,
): T[] {
  const last = days.at(-1);
  if (
    last &&
    last.day === today &&
    last.compliant + last.forwarded + last.noncompliant + last.threat === 0
  ) {
    return days.slice(0, -1);
  }
  return days;
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "2026-11-30" as "Nov 30". */
export function shortDay(day: string) {
  const [, m, d] = day.split("-");
  return `${MONTHS[Number(m) - 1]} ${Number(d)}`;
}
