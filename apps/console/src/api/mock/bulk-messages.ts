import type { ListMessagesQuery, Message, MessageDetail, MessageList } from "../types.ts";
import { IPS, QUEUE_LIFETIME, R, REPLIES } from "./catalog.ts";
import { headersOf, transcript } from "./message-detail.ts";
import { hashText, noise } from "./random.ts";
import { isoOf, pageOf } from "./wire.ts";

const BULK = IPS.filter((ip) => ip.pool === "bulk");

export const domainOf = (address: string) => address.split("@")[1] ?? "example.net";

function ipFor(id: string) {
  let r = noise(hashText(`${id}|ip`));
  for (const ip of BULK) {
    if (r < ip.share) return ip.address;
    r -= ip.share;
  }
  return BULK[BULK.length - 1]?.address ?? "203.0.113.26";
}

export function bulkMessage(
  m: Pick<Message, "id" | "from" | "to" | "subject" | "source" | "provider">,
  accepted: number,
  returned: boolean,
): Message {
  const reply = REPLIES[returned ? R.unknownUser : R.ok];
  return {
    id: m.id,
    created_at: isoOf(accepted),
    from: m.from,
    to: m.to,
    subject: m.subject,
    source: m.source,
    provider: m.provider,
    ip_pool: "bulk",
    status: returned ? "returned" : "delivered",
    ...(reply ? { last_reply: { code: reply.code, enhanced_code: reply.enhanced } } : {}),
    attempts: 1,
  };
}

export type BulkFilters = Pick<
  ListMessagesQuery,
  "q" | "status" | "source" | "provider" | "sending_domain" | "ip_pool" | "ip" | "sort"
>;

export function matchBulk<T>(rows: T[], toMessage: (row: T) => Message, query: BulkFilters): T[] {
  const terms = (query.q ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  const keep = (values: string[] | undefined, value: string) =>
    !values?.length || values.includes(value);
  const matched = rows.filter((row) => {
    const m = toMessage(row);
    if (!keep(query.status, m.status)) return false;
    if (!keep(query.source, m.source?.id ?? "")) return false;
    if (!keep(query.provider, m.provider.id)) return false;
    if (!keep(query.sending_domain, domainOf(m.from))) return false;
    if (!keep(query.ip_pool, m.ip_pool ?? "")) return false;
    if (!keep(query.ip, ipFor(m.id))) return false;
    if (terms.length === 0) return true;
    const text = `${m.to} ${m.subject} ${m.id}`.toLowerCase();
    return terms.every((t) => text.includes(t));
  });
  if (query.sort === "created_at") matched.reverse();
  return matched;
}

export function bulkList<T>(
  rows: T[],
  toMessage: (row: T) => Message,
  from: number,
  to: number,
  query: ListMessagesQuery,
): MessageList {
  return {
    window: query.window ?? "24h",
    from: isoOf(from),
    to: isoOf(Math.ceil(to / 1000) * 1000),
    ...pageOf(rows, query, toMessage),
  };
}

export function bulkDetail(
  message: Message,
  accepted: number,
  size: [number, number],
  source: string,
  ids: string[] | undefined,
): MessageDetail {
  const { id, from, to } = message;
  const domain = domainOf(from);
  const host = `mx1.${domainOf(to)}:25`;
  const ip = ipFor(id);
  const reply = message.status === "returned" ? R.unknownUser : R.ok;
  const r = (salt: number) => noise(hashText(`${id}|${salt}`));
  const envelope = `bounce+${id.toLowerCase()}@${domain}`;
  const session = transcript(r, host, ip, true, envelope, to, reply);
  const started = accepted + 200;
  const meta = REPLIES[reply];
  const messageId = `<${id.toLowerCase()}@${domain}>`;
  const detail: MessageDetail = {
    ...message,
    message_id: messageId,
    size_bytes: Math.round(size[0] + r(90) * size[1]),
    ip,
    dkim_domain: domain,
    expires_at: isoOf(accepted + QUEUE_LIFETIME * 1000),
    finished_at: new Date(started + session.duration).toISOString(),
    headers: headersOf({
      from,
      to,
      subject: message.subject,
      date: new Date(accepted).toUTCString().replace("GMT", "+0000"),
      messageId,
      domain,
      unsubscribe: `https://${domain}/u/${id.toLowerCase()}`,
      source,
    }),
    sessions: [
      {
        number: 1,
        started_at: new Date(started).toISOString(),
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
  const at = ids?.indexOf(id) ?? -1;
  if (ids && at >= 0) {
    const before = ids[at - 1];
    const after = ids[at + 1];
    detail.neighbors = {
      position: at + 1,
      total: ids.length,
      ...(before ? { previous_id: before } : {}),
      ...(after ? { next_id: after } : {}),
    };
  }
  return detail;
}
