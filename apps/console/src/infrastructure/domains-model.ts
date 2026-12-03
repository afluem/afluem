import type { StatusKind } from "@afluem/react";
import type { DomainStatus, RecordKind, RecordState } from "../api/index.ts";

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
