import { ApiError } from "../errors.ts";
import type { MessageDetail, MessageStatus, TestSend, TestSendRequest } from "../types.ts";
import { PROVIDERS, QUEUE_LIFETIME, R, REPLIES } from "./catalog.ts";
import { transcript } from "./message-detail.ts";
import { noise } from "./random.ts";
import { iso } from "./stats.ts";

const POOL_IP: Record<string, string> = { transactional: "203.0.113.24", bulk: "203.0.113.26" };

const sent = new Map<string, MessageDetail>();
let count = 0;

const isoMs = (seconds: number) => new Date(Math.round(seconds * 1000)).toISOString();

/** What the receiver answers: an unknown mailbox returns, Microsoft 365 is still throttling, the rest accept. */
function replyFor(to: string) {
  const [local = "", domain = ""] = to.toLowerCase().split("@");
  if (local.startsWith("nobody") || local.includes("bounce")) return R.unknownUser;
  if (domain.endsWith("onmicrosoft.com")) return R.rateLimited;
  return R.ok;
}

function providerFor(domain: string) {
  const id =
    domain === "gmail.com"
      ? "gmail"
      : domain.endsWith("onmicrosoft.com")
        ? "microsoft_365"
        : "other";
  const p = PROVIDERS.find((x) => x.id === id);
  return { id, label: p?.label ?? "Other" };
}

/** Sends one test, keeps the message it created for this session, and answers with its session. */
export function sendTest(request: TestSendRequest, now: Date): TestSend {
  const to = request.to.trim();
  if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(to))
    throw new ApiError(400, "to must be an email address.");
  const ip = POOL_IP[request.ip_pool];
  if (!ip) throw new ApiError(400, `No IP pool named ${request.ip_pool}.`);
  count += 1;
  const n = count.toString(36).toUpperCase().padStart(3, "0");
  const id = `msg_TEST${n}`;
  const start = now.getTime() / 1000;
  const domain = to.split("@")[1] ?? "";
  const host = `mx.${domain}:25`;
  const reply = replyFor(to);
  const meta = REPLIES[reply];
  const session = transcript(
    (salt) => noise(start + count * 131 + salt * 65_537),
    host,
    ip,
    true,
    request.from,
    to,
    reply,
  );
  const status: MessageStatus =
    !meta || meta.code < 300 ? "delivered" : meta.code < 500 ? "deferred" : "returned";
  const finished = start + session.duration / 1000;
  const next = status === "deferred" ? start + 900 : undefined;
  const replyObject = meta
    ? {
        code: meta.code,
        enhanced_code: meta.enhanced,
        ...(meta.category ? { category: meta.category } : {}),
      }
    : undefined;
  const result: TestSend["session"] = {
    number: 1,
    started_at: isoMs(start),
    mx: host,
    ip,
    tls: "TLS 1.3",
    ...(replyObject ? { reply: replyObject } : {}),
    reply_text: meta?.text ?? "",
    duration_ms: Math.round(session.duration * 10) / 10,
    ...(next !== undefined ? { next_attempt_at: isoMs(next) } : {}),
    transcript: session.lines,
  };
  const fromDomain = request.from.split("@")[1] ?? "mail.example.com";
  sent.set(id, {
    id,
    created_at: isoMs(start),
    from: request.from,
    to,
    subject: "Test from afluem",
    source: { type: "test", id: "test", name: "Send test" },
    provider: providerFor(domain),
    ip_pool: request.ip_pool,
    status,
    ...(replyObject ? { last_reply: replyObject } : {}),
    attempts: 1,
    message_id: `<${id.toLowerCase()}@${fromDomain}>`,
    size_bytes: 3100,
    ip,
    dkim_domain: fromDomain,
    expires_at: iso(Math.floor(start) + QUEUE_LIFETIME),
    ...(next !== undefined ? { next_attempt_at: isoMs(next) } : { finished_at: isoMs(finished) }),
    headers: [
      { name: "From", value: request.from },
      { name: "To", value: to },
      { name: "Subject", value: "Test from afluem" },
      { name: "Message-ID", value: `<${id.toLowerCase()}@${fromDomain}>` },
      { name: "X-Afluem-Source", value: "test" },
    ],
    sessions: [result],
  });
  return { id: `tst_${n}`, message_id: id, status, session: result };
}

/** A message created by Send test in this session, if the id is one. */
export const testMessage = (id: string) => sent.get(id);
