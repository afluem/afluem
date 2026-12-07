import type { StatusKind } from "@afluem/react";
import type {
  DomainDetail,
  DomainStatus,
  DomainTrackingState,
  RecordKind,
  RecordState,
} from "../api/index.ts";

export const DOMAINS_PATH = "/infrastructure/domains";

export const domainPath = (id: string) => `${DOMAINS_PATH}/${id}`;

export const DOMAIN_STATUS: Record<DomainStatus, { kind: StatusKind; word: string }> = {
  verified: { kind: "ok", word: "Verified" },
  attention: { kind: "warn", word: "Needs attention" },
  failing: { kind: "fail", word: "Failing" },
  pending: { kind: "info", word: "Pending" },
};

export const RECORD_LABEL: Record<RecordKind, string> = {
  spf: "SPF",
  dkim: "DKIM",
  dmarc: "DMARC",
  return_path: "Return-Path",
  tracking: "Tracking",
  mta_sts: "MTA-STS",
  mta_sts_host: "MTA-STS host",
  tls_rpt: "TLS reports",
  dmarc_report: "DMARC reports",
};

export const RECORD_WORD: Record<RecordState, string> = {
  verified: "Verified",
  missing: "Missing",
  mismatch: "Mismatch",
  pending: "Pending",
};

/** What each record does for the domain, in one line under its name. */
export const RECORD_PURPOSE: Record<RecordKind, string> = {
  spf: "Lists the servers allowed to send for the domain",
  dkim: "The public key receivers use to verify each signature",
  dmarc: "Tells receivers what to do with mail that fails, and where to report",
  return_path: "Where receivers send bounces",
  tracking: "The host of tracked links and the open pixel",
  mta_sts: "Asks senders of bounces and reports to use TLS",
  mta_sts_host: "Serves the MTA-STS policy",
  tls_rpt: "Where senders report TLS failures",
  dmarc_report: "Lets this instance receive the domain's DMARC reports",
};

/** The records of a domain's page in three groups, each with what it is for. */
export const RECORD_GROUPS: { title: string; description: string; kinds: RecordKind[] }[] = [
  {
    title: "Authentication",
    description: "Receivers check these to trust that mail from this domain is yours.",
    kinds: ["spf", "dkim", "dmarc"],
  },
  {
    title: "Bounces and links",
    description: "Bring bounces and clicks back to this instance.",
    kinds: ["return_path", "tracking"],
  },
  {
    title: "Inbound security and reports",
    description: "Protect mail sent to the bounce host and collect reports.",
    kinds: ["mta_sts", "mta_sts_host", "tls_rpt", "dmarc_report"],
  },
];

const join = (words: string[]) =>
  words.length < 2 ? (words[0] ?? "") : `${words.slice(0, -1).join(", ")} and ${words.at(-1)}`;

export interface DomainIssue {
  tone: "fail" | "warn" | "info";
  title: string;
  text: string;
}

/** What a domain's page opens with: the records that are wrong and what that costs, or what to do first; none when it is verified. */
export function domainIssue(d: {
  name: string;
  status: DomainStatus;
  dns_records: { kind: RecordKind; state: RecordState; severity: string }[];
}): DomainIssue | null {
  if (d.status === "pending") {
    return {
      tone: "info",
      title: "Publish these records at your DNS provider.",
      text: "Each record shows what to publish. Then check the DNS again.",
    };
  }
  const wrong = (severity: string) =>
    d.dns_records
      .filter((r) => r.severity === severity && (r.state === "missing" || r.state === "mismatch"))
      .map((r) => RECORD_LABEL[r.kind]);
  const labels = wrong(d.status === "failing" ? "fail" : "warn");
  if (labels.length === 0) return null;
  const verb = labels.length > 1 ? "are" : "is";
  if (d.status === "failing") {
    return {
      tone: "fail",
      title: `${join(labels)} for ${d.name} ${verb} not set up as this instance needs.`,
      text: "A wrong record here stops mail or bounces. Publish the value below, then check the DNS again.",
    };
  }
  return {
    tone: "warn",
    title: `${join(labels)} for ${d.name} ${verb} not set up as this instance needs.`,
    text: "Mail still goes out, but this costs deliverability, reports or TLS. Publish the value below, then check the DNS again.",
  };
}

/** How many domains need a fix, for the line under the title. */
export function domainsSummary(statuses: DomainStatus[]) {
  const fix = statuses.filter((s) => s === "failing" || s === "attention").length;
  const word = statuses.length === 1 ? "domain" : "domains";
  return fix > 0
    ? `${statuses.length} ${word}, ${fix} ${fix === 1 ? "needs" : "need"} a fix`
    : `${statuses.length} ${word}`;
}

/** The word and tone of each tracking state. */
export const TRACKING_STATE: Record<
  DomainTrackingState,
  { word: string; kind: "ok" | "warn" | "info" }
> = {
  off: { word: "Off", kind: "info" },
  pending: { word: "Waiting for DNS", kind: "warn" },
  active: { word: "Active", kind: "ok" },
};

/** What tracking does now for the domain, and what to do next. */
export function trackingNote(d: DomainDetail): string {
  const t = d.tracking;
  switch (t.state) {
    case "off":
      return "Mail goes out as written. Turn on opens or clicks, then publish the Tracking CNAME it asks for.";
    case "pending":
      return `Mail goes out untracked until ${t.host} is a CNAME to the instance's track host. Publish the Tracking record, then check DNS.`;
    case "active":
      return `Links and the image load from https://${t.host}. Opens and clicks show on each message and in Reports, and reach the message.opened and message.clicked webhooks.`;
  }
}
