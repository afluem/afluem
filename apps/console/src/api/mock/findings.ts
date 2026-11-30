import type { Finding } from "../types.ts";

const DAY = 24 * 3600 * 1000;

export function findings(now: Date): Finding[] {
  const ago = (ms: number) => new Date(now.getTime() - ms).toISOString();
  return [
    {
      id: "fnd_return_path",
      severity: "fail",
      code: "return_path_mismatch",
      title: "Return-Path CNAME does not match",
      detail:
        "bounce.example.com points to bounce.example.net. Bounces will not reach this instance.",
      subject: { type: "domain", id: "dom_01", name: "example.com" },
      since: ago(3 * 3600 * 1000),
    },
    {
      id: "fnd_ptr",
      severity: "warn",
      code: "ptr_missing",
      title: "203.0.113.25 has no matching PTR",
      detail:
        "The HELO name is mail.example.com; reverse DNS returns nothing. Some receivers defer on this.",
      subject: { type: "ip", id: "ip_02", name: "203.0.113.25" },
      since: ago(DAY),
    },
    {
      id: "fnd_dmarc",
      severity: "warn",
      code: "dmarc_missing",
      title: "example.org has no DMARC record",
      detail: "Without DMARC, large receivers apply their own policy.",
      subject: { type: "domain", id: "dom_02", name: "example.org" },
      since: ago(2 * DAY),
    },
  ];
}
