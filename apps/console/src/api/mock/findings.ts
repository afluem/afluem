import type { Finding } from "../types.ts";
import { INCIDENT_SECONDS, OUTLOOK } from "./catalog.ts";
import { type Log, NONE } from "./engine.ts";
import { SEEDED_ACCOUNT } from "./providers.ts";
import { getWebhook } from "./webhooks.ts";

const DAY = 24 * 3600 * 1000;

/** A mailbox that defers more than 1 in 10 attempts over the last hour. */
function providerFinding(log: Log): Finding | null {
  let sent = 0;
  let deferred = 0;
  let recent = 0;
  for (let i = 0; i < log.size; i += 1) {
    if (log.provider[i] !== OUTLOOK) continue;
    const age = log.now - (log.created[i] ?? 0);
    if (age < 600) recent += 1;
    if (age >= 3600) continue;
    sent += 1;
    if (log.firstDeferral[i] !== NONE) deferred += 1;
  }
  if (sent === 0 || deferred / sent < 0.1) return null;
  const since = new Date((log.now - INCIDENT_SECONDS) * 1000);
  const hhmm = since.toISOString().slice(11, 16);
  return {
    id: "fnd_mailbox_outlook",
    severity: "warn",
    code: "mailbox_deferring",
    title: `Outlook.com is deferring 1 in ${Math.round(sent / deferred)} attempts`,
    detail: `421 4.7.28 since ${hhmm}. ${(recent / 10).toFixed(1)} attempts per minute to this mailbox.`,
    subject: { type: "mailbox", id: "outlook", name: "Outlook.com" },
    first_seen_at: since.toISOString(),
  };
}

/** A warning while an endpoint is off because its tries failed; one disabled by hand is not. */
function webhookFindings(log: Log): Finding[] {
  const hook = getWebhook(log, "00000002-0000-7000-a000-000000000a11");
  if (hook.status !== "disabled" || hook.disabled_reason !== "failing") return [];
  return [
    {
      id: "fnd_webhook",
      severity: "warn",
      code: "webhook_disabled",
      title: "The crm.example.net webhook is disabled",
      detail:
        "A message.returned delivery got 404 on 5 tries over 24 hours. Its events are not sent.",
      subject: {
        type: "webhook",
        id: "00000002-0000-7000-a000-000000000a11",
        name: "crm.example.net",
      },
      first_seen_at: hook.disabled_at ?? new Date(log.now * 1000).toISOString(),
    },
  ];
}

export function findings(now: Date, log: Log): Finding[] {
  const ago = (ms: number) => new Date(now.getTime() - ms).toISOString();
  const provider = providerFinding(log);
  return [
    ...(provider ? [provider] : []),
    {
      id: "fnd_return_path",
      severity: "fail",
      code: "return_path_mismatch",
      title: "Return-Path CNAME does not match",
      detail:
        "bounce.example.com points to bounce.example.net. Bounces will not reach this instance.",
      subject: { type: "domain", id: "00000001-0000-7000-8000-0000000000d0", name: "example.com" },
      first_seen_at: ago(3 * 3600 * 1000),
    },
    {
      id: "fnd_ptr",
      severity: "warn",
      code: "ptr_missing",
      title: "203.0.113.25 has no matching PTR",
      detail:
        "The HELO name is mail.example.com; reverse DNS returns nothing. Some receivers defer on this.",
      subject: { type: "ip", id: "ip_02", name: "203.0.113.25" },
      first_seen_at: ago(DAY),
    },
    {
      id: "fnd_dmarc",
      severity: "warn",
      code: "dmarc_missing",
      title: "example.org has no DMARC record",
      detail: "Without DMARC, large receivers apply their own policy.",
      subject: { type: "domain", id: "00000002-0000-7000-8000-0000000000d0", name: "example.org" },
      first_seen_at: ago(2 * DAY),
    },
    {
      id: "fnd_account_sandbox_prv_01_eu-west-1",
      severity: "warn",
      code: "account_sandbox",
      title: `Amazon SES ${SEEDED_ACCOUNT} eu-west-1 is in the Amazon SES sandbox`,
      detail:
        "In the sandbox, Amazon SES delivers only to verified addresses and limits the daily volume.",
      subject: {
        type: "connection",
        id: "00000001-0000-7000-8000-0000000000b1",
        name: `Amazon SES ${SEEDED_ACCOUNT}`,
      },
      first_seen_at: ago(DAY + 21 * 60 * 1000),
    },
    ...webhookFindings(log),
  ];
}
