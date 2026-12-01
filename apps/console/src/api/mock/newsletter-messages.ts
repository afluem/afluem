import { ApiError } from "../errors.ts";
import type {
  GetMessageQuery,
  ListMessagesQuery,
  Message,
  MessageDetail,
  MessageList,
  SourceStats,
} from "../types.ts";
import { IPS, QUEUE_LIFETIME, R, REPLIES } from "./catalog.ts";
import { hashText, type SentNewsletter } from "./deliveries.ts";
import type { Log } from "./engine.ts";
import { transcript } from "./message-detail.ts";
import { sentNewsletter, sentNewsletters } from "./newsletters.ts";
import { noise } from "./random.ts";
import { messageIdOf, type RecipientRow, tally } from "./recipients.ts";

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

function subjectFor(n: SentNewsletter, row: RecipientRow) {
  const first = row.person.name?.split(" ")[0] ?? "there";
  return n.subject.replaceAll("{first_name}", first);
}

function toMessage(n: SentNewsletter, row: RecipientRow): Message {
  const returned = row.d.outcome === "returned";
  const reply = REPLIES[returned ? R.unknownUser : R.ok];
  return {
    id: messageIdOf(n.id, row.person.id),
    created_at: isoOf(Math.floor(row.d.accepted / 1000) * 1000),
    from: n.from,
    to: row.person.email,
    subject: subjectFor(n, row),
    source: { type: "newsletter", id: n.id, name: n.name },
    provider: { id: row.d.provider.id, label: row.d.provider.label },
    ip_pool: "bulk",
    status: returned ? "returned" : "delivered",
    ...(reply ? { last_reply: { code: reply.code, enhanced_code: reply.enhanced } } : {}),
    attempts: 1,
  };
}

type Filters = Pick<
  ListMessagesQuery,
  "q" | "status" | "source" | "provider" | "sending_domain" | "ip_pool" | "ip" | "sort"
>;

function matched(log: Log, n: SentNewsletter, query: Filters) {
  const terms = (query.q ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  const keep = (values: string[] | undefined, value: string) =>
    !values?.length || values.includes(value);
  const rows = tally(log, n).rows.filter((row) => {
    const m = toMessage(n, row);
    if (!keep(query.status, m.status)) return false;
    if (!keep(query.source, m.source.id)) return false;
    if (!keep(query.provider, m.provider.id)) return false;
    if (!keep(query.sending_domain, domainOf(n.from))) return false;
    if (!keep(query.ip_pool, m.ip_pool)) return false;
    if (!keep(query.ip, ipFor(m.id))) return false;
    if (terms.length === 0) return true;
    const text = `${m.to} ${m.subject} ${m.id}`.toLowerCase();
    return terms.every((t) => text.includes(t));
  });
  rows.sort((a, b) => b.d.accepted - a.d.accepted || b.person.id.localeCompare(a.person.id));
  if (query.sort === "created_at") rows.reverse();
  return rows;
}

function find(id: string) {
  const n = sentNewsletter(id);
  if (!n) throw new ApiError(404, `No sent newsletter ${id}.`);
  return n;
}

/** Every message of one newsletter send, whatever the window: from and to bound the send. */
export function listNewsletterMessages(log: Log, query: ListMessagesQuery): MessageList {
  const n = find(query.newsletter ?? "");
  const rows = matched(log, n, query);
  const all = tally(log, n).rows;
  let from = Date.parse(n.send_at);
  let to = from;
  for (const row of all) {
    from = Math.min(from, row.d.accepted);
    to = Math.max(to, row.d.accepted + 1000);
  }
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const limit = query.limit ?? 25;
  const has_more = offset + limit < rows.length;
  return {
    window: query.window ?? "24h",
    from: isoOf(Math.floor(from / 1000) * 1000),
    to: isoOf(Math.ceil(to / 1000) * 1000),
    data: rows.slice(offset, offset + limit).map((row) => toMessage(n, row)),
    total: rows.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
  };
}

const ID = /^msg_NL(\d+)X([0-9A-Z]+)$/;

export const isNewsletterMessage = (id: string) => ID.test(id);

/** One message of a newsletter send, with its session and, within that send, its neighbors. */
export function newsletterMessageDetail(
  log: Log,
  id: string,
  query: GetMessageQuery,
): MessageDetail {
  const match = ID.exec(id);
  const n = sentNewsletter(`nl_${match?.[1] ?? ""}`);
  const row = n ? tally(log, n).rows.find((r) => messageIdOf(n.id, r.person.id) === id) : undefined;
  if (!n || !row) throw new ApiError(404, `No message ${id}.`);
  const message = toMessage(n, row);
  const domain = domainOf(n.from);
  const to = row.person.email;
  const host = `mx1.${domainOf(to)}:25`;
  const ip = ipFor(id);
  const returned = row.d.outcome === "returned";
  const reply = returned ? R.unknownUser : R.ok;
  const r = (salt: number) => noise(hashText(`${id}|${salt}`));
  const envelope = `bounce+${id.toLowerCase()}@${domain}`;
  const session = transcript(r, host, ip, true, envelope, to, reply);
  const started = row.d.accepted + 200;
  const meta = REPLIES[reply];
  const messageId = `<${id.toLowerCase()}@${domain}>`;
  const detail: MessageDetail = {
    ...message,
    message_id: messageId,
    size_bytes: Math.round(30_000 + r(90) * 14_000),
    ip,
    dkim_domain: domain,
    expires_at: isoOf(Math.floor(row.d.accepted / 1000) * 1000 + QUEUE_LIFETIME * 1000),
    finished_at: isoMs(started + session.duration),
    headers: [
      { name: "From", value: n.from },
      { name: "To", value: to },
      { name: "Subject", value: message.subject },
      { name: "Date", value: new Date(row.d.accepted).toUTCString().replace("GMT", "+0000") },
      { name: "Message-ID", value: messageId },
      { name: "MIME-Version", value: "1.0" },
      { name: "Content-Type", value: 'multipart/alternative; boundary="afl-boundary"' },
      {
        name: "DKIM-Signature",
        value: `v=1; a=rsa-sha256; c=relaxed/relaxed; d=${domain}; s=afl1; h=from:to:subject:date:message-id`,
      },
      { name: "List-Unsubscribe", value: `<https://${domain}/u/${id.toLowerCase()}>` },
      { name: "List-Unsubscribe-Post", value: "List-Unsubscribe=One-Click" },
      { name: "X-Afluem-Source", value: `newsletter ${n.name}` },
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
  if (query.newsletter === n.id) {
    const rows = matched(log, n, query);
    const at = rows.indexOf(row);
    if (at >= 0) {
      const before = rows[at - 1];
      const after = rows[at + 1];
      detail.neighbors = {
        position: at + 1,
        total: rows.length,
        ...(before ? { previous_id: messageIdOf(n.id, before.person.id) } : {}),
        ...(after ? { next_id: messageIdOf(n.id, after.person.id) } : {}),
      };
    }
  }
  return detail;
}

/** Each newsletter that sent in a range, as a source: its messages accepted from from to to, in seconds. */
export function newsletterSourceStats(log: Log, from: number, to: number): SourceStats[] {
  const out: SourceStats[] = [];
  for (const n of sentNewsletters()) {
    if (Date.parse(n.send_at) >= to * 1000) continue;
    const counts = { sent: 0, delivered: 0, deferred: 0, returned: 0 };
    for (const { d } of tally(log, n).rows) {
      if (d.accepted < from * 1000 || d.accepted >= to * 1000) continue;
      counts.sent += 1;
      if (d.outcome === "returned") counts.returned += 1;
      else counts.delivered += 1;
    }
    if (counts.sent > 0)
      out.push({ source: { type: "newsletter", id: n.id, name: n.name }, ...counts });
  }
  return out;
}
