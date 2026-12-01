import { ApiError } from "../errors.ts";
import type {
  GetMessageQuery,
  ListMessagesQuery,
  Message,
  MessageDetail,
  MessageList,
} from "../types.ts";
import { IPS, QUEUE_LIFETIME, R, REPLIES } from "./catalog.ts";
import { hashText } from "./deliveries.ts";
import type { Log } from "./engine.ts";
import { type JourneyMail, journeyIds, journeyMails } from "./journeys.ts";
import { transcript } from "./message-detail.ts";
import { noise } from "./random.ts";

const isoOf = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");
const isoMs = (ms: number) => new Date(ms).toISOString();
const BULK = IPS.filter((ip) => ip.pool === "bulk");

const domainOf = (address: string) => address.split("@")[1] ?? "example.net";

function ipFor(id: string) {
  let r = noise(hashText(`${id}|ip`));
  for (const ip of BULK) {
    if (r < ip.share) return ip.address;
    r -= ip.share;
  }
  return BULK[BULK.length - 1]?.address ?? "203.0.113.26";
}

function toMessage(m: JourneyMail): Message {
  const reply = REPLIES[R.ok];
  const first = m.person.name?.split(" ")[0] ?? "there";
  return {
    id: m.id,
    created_at: isoOf(Math.floor(m.mail.accepted / 1000) * 1000),
    from: m.step.email?.from ?? "hello@example.net",
    to: m.person.email,
    subject: (m.step.email?.subject ?? "").replaceAll("{first_name}", first),
    source: { type: "journey", id: m.journey.id, name: m.journey.name },
    provider: { id: m.mail.provider.id, label: m.mail.provider.label },
    ip_pool: "bulk",
    status: "delivered",
    ...(reply ? { last_reply: { code: reply.code, enhanced_code: reply.enhanced } } : {}),
    attempts: 1,
  };
}

type Filters = Pick<
  ListMessagesQuery,
  "q" | "status" | "source" | "provider" | "sending_domain" | "ip_pool" | "ip" | "sort"
>;

function matched(log: Log, id: string, query: Filters) {
  const terms = (query.q ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  const keep = (values: string[] | undefined, value: string) =>
    !values?.length || values.includes(value);
  const rows = journeyMails(log, id).filter((mail) => {
    const m = toMessage(mail);
    if (!keep(query.status, m.status)) return false;
    if (!keep(query.source, m.source.id)) return false;
    if (!keep(query.provider, m.provider.id)) return false;
    if (!keep(query.sending_domain, domainOf(m.from))) return false;
    if (!keep(query.ip_pool, m.ip_pool)) return false;
    if (!keep(query.ip, ipFor(m.id))) return false;
    if (terms.length === 0) return true;
    const text = `${m.to} ${m.subject} ${m.id}`.toLowerCase();
    return terms.every((t) => text.includes(t));
  });
  if (query.sort === "created_at") rows.reverse();
  return rows;
}

function known(id: string) {
  if (!journeyIds().includes(id)) throw new ApiError(404, `No journey ${id} has sent an email.`);
}

/** Every email of one journey, whatever the window: from and to bound its first and last. */
export function listJourneyMessages(log: Log, query: ListMessagesQuery): MessageList {
  const id = query.journey ?? "";
  known(id);
  const rows = matched(log, id, query);
  const all = journeyMails(log, id);
  let from = Number.POSITIVE_INFINITY;
  let to = Number.NEGATIVE_INFINITY;
  for (const m of all) {
    from = Math.min(from, m.mail.accepted);
    to = Math.max(to, m.mail.accepted + 1000);
  }
  if (all.length === 0) {
    from = log.now * 1000;
    to = from;
  }
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const limit = query.limit ?? 25;
  const has_more = offset + limit < rows.length;
  return {
    window: query.window ?? "24h",
    from: isoOf(Math.floor(from / 1000) * 1000),
    to: isoOf(Math.ceil(to / 1000) * 1000),
    data: rows.slice(offset, offset + limit).map(toMessage),
    total: rows.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
  };
}

const ID = /^msg_JN(\d+)S(\d+)X([0-9A-Z]+)$/;

export const isJourneyMessage = (id: string) => ID.test(id);

/** One email of a journey, with its session and, within that journey, its neighbors. */
export function journeyMessageDetail(log: Log, id: string, query: GetMessageQuery): MessageDetail {
  const match = ID.exec(id);
  const journey = `jrn_${match?.[1] ?? ""}`;
  const mail = journeyIds().includes(journey)
    ? journeyMails(log, journey).find((m) => m.id === id)
    : undefined;
  if (!mail) throw new ApiError(404, `No message ${id}.`);
  const message = toMessage(mail);
  const domain = domainOf(message.from);
  const to = mail.person.email;
  const host = `mx1.${domainOf(to)}:25`;
  const ip = ipFor(id);
  const reply = R.ok;
  const r = (salt: number) => noise(hashText(`${id}|${salt}`));
  const envelope = `bounce+${id.toLowerCase()}@${domain}`;
  const session = transcript(r, host, ip, true, envelope, to, reply);
  const started = mail.mail.accepted + 200;
  const meta = REPLIES[reply];
  const messageId = `<${id.toLowerCase()}@${domain}>`;
  const detail: MessageDetail = {
    ...message,
    message_id: messageId,
    size_bytes: Math.round(24_000 + r(90) * 12_000),
    ip,
    dkim_domain: domain,
    expires_at: isoOf(Math.floor(mail.mail.accepted / 1000) * 1000 + QUEUE_LIFETIME * 1000),
    finished_at: isoMs(started + session.duration),
    headers: [
      { name: "From", value: message.from },
      { name: "To", value: to },
      { name: "Subject", value: message.subject },
      {
        name: "Date",
        value: new Date(mail.mail.accepted).toUTCString().replace("GMT", "+0000"),
      },
      { name: "Message-ID", value: messageId },
      { name: "MIME-Version", value: "1.0" },
      { name: "Content-Type", value: 'multipart/alternative; boundary="afl-boundary"' },
      {
        name: "DKIM-Signature",
        value: `v=1; a=rsa-sha256; c=relaxed/relaxed; d=${domain}; s=afl1; h=from:to:subject:date:message-id`,
      },
      { name: "List-Unsubscribe", value: `<https://${domain}/u/${id.toLowerCase()}>` },
      { name: "List-Unsubscribe-Post", value: "List-Unsubscribe=One-Click" },
      { name: "X-Afluem-Source", value: `journey ${mail.journey.name}` },
    ],
    sessions: [
      {
        number: 1,
        started_at: isoMs(started),
        mx: host,
        ip,
        tls: "TLS 1.3",
        ...(meta
          ? {
              reply: {
                code: meta.code,
                enhanced_code: meta.enhanced,
                ...(meta.category ? { category: meta.category } : {}),
              },
            }
          : {}),
        reply_text: meta?.text ?? "",
        duration_ms: Math.round(session.duration),
        transcript: session.lines,
      },
    ],
  };
  if (query.journey === journey) {
    const rows = matched(log, journey, query);
    const at = rows.findIndex((m) => m.id === id);
    if (at >= 0) {
      const before = rows[at - 1];
      const after = rows[at + 1];
      detail.neighbors = {
        position: at + 1,
        total: rows.length,
        ...(before ? { previous_id: before.id } : {}),
        ...(after ? { next_id: after.id } : {}),
      };
    }
  }
  return detail;
}
