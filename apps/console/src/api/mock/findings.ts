import type { Finding } from "../types.ts";
import { INCIDENT_SECONDS, M365, PROVIDERS } from "./catalog.ts";
import { type Log, NONE } from "./engine.ts";
import { SEEDED_ACCOUNT } from "./providers.ts";
import { getWebhook } from "./webhooks.ts";

const DAY = 24 * 3600 * 1000;

/** A provider that defers more than 1 in 10 attempts over the last hour. */
function providerFinding(log: Log): Finding | null {
  let sent = 0;
  let deferred = 0;
  let recent = 0;
  for (let i = 0; i < log.size; i += 1) {
    if (log.provider[i] !== M365) continue;
    const age = log.now - (log.created[i] ?? 0);
    if (age < 600) recent += 1;
    if (age >= 3600) continue;
    sent += 1;
    if (log.firstDeferral[i] !== NONE) deferred += 1;
  }
  if (sent === 0 || deferred / sent < 0.1) return null;
  const since = new Date((log.now - INCIDENT_SECONDS) * 1000);
  const hhmm = since.toISOString().slice(11, 16);
  const limit = PROVIDERS[M365]?.limitPerMinute ?? 0;
  return {
    id: "fnd_provider_m365",
    severity: "warn",
    code: "mailbox_deferring",
    title: `Microsoft 365 is deferring 1 in ${Math.round(sent / deferred)} attempts`,
    detail: `421 4.7.28 since ${hhmm}. ${(recent / 10).toFixed(1)} per minute against a limit of ${limit} for this provider.`,
    subject: { type: "provider", id: "microsoft_365", name: "Microsoft 365" },
    since: since.toISOString(),
  };
}

/** A warning while an endpoint is off because its tries failed; one disabled by hand is not. */
function webhookFindings(log: Log): Finding[] {
  const hook = getWebhook(log, "wh_02");
  if (hook.status !== "disabled" || hook.disabled_reason !== "failing") return [];
  return [
    {
      id: "fnd_webhook",
      severity: "warn",
      code: "webhook_disabled",
      title: "The crm.example.net webhook is disabled",
      detail:
        "A message.returned delivery got 404 on 5 tries over 24 hours. Its events are not sent.",
      subject: { type: "webhook", id: "wh_02", name: "crm.example.net" },
      since: hook.disabled_at ?? new Date(log.now * 1000).toISOString(),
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
    {
      id: "fnd_account_sandbox_prv_01_eu-west-1",
      severity: "warn",
      code: "account_sandbox",
      title: `Amazon SES ${SEEDED_ACCOUNT} eu-west-1 is in the Amazon SES sandbox`,
      detail:
        "In the sandbox, Amazon SES delivers only to verified addresses and limits the daily volume.",
      subject: { type: "connection", id: "prv_01", name: `Amazon SES ${SEEDED_ACCOUNT}` },
      since: ago(DAY + 21 * 60 * 1000),
    },
    ...webhookFindings(log),
  ];
}
