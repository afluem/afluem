import { ApiError } from "../errors.ts";
import type {
  EngagementEvent,
  GetMessageQuery,
  MessageDetail,
  MessageEngagement,
  Session,
  TranscriptLine,
} from "../types.ts";
import { QUEUE_LIFETIME, R, REPLIES, SOURCES } from "./catalog.ts";
import { DEFERRED, DELIVERED, ipOf, type Log, NONE, RETURNED } from "./engine.ts";
import { findMessage, matchList, nextAttempt, toMessage, words } from "./messages.ts";
import { noise } from "./random.ts";
import { iso, neighborsAt } from "./wire.ts";

const isoMs = (seconds: number) => new Date(seconds * 1000).toISOString();

const date = (seconds: number) => new Date(seconds * 1000).toUTCString().replace("GMT", "+0000");

/** When each session started, oldest first, and when the message finished. */
function schedule(log: Log, i: number) {
  const created = log.created[i] ?? 0;
  const attempts = log.attempts[i] ?? 0;
  const status = log.status[i];
  const latency = log.latency[i] ?? 0;
  const deferred = log.firstDeferral[i] !== NONE;
  const starts: number[] = [];
  if (attempts === 0) return { starts, finished: undefined };
  if (status === DELIVERED && deferred) {
    const span = Math.max(60, latency - 2);
    for (let k = 0; k < attempts; k += 1) {
      starts.push(created + 0.3 + (span * (2 ** k - 1)) / (2 ** (attempts - 1) - 1 || 1));
    }
    return { starts, finished: created + latency };
  }
  if (status === DELIVERED) return { starts: [created + 0.2], finished: created + latency };
  if (log.last[i] === R.expired) {
    for (let k = 0; k < attempts - 1; k += 1) {
      starts.push(created + 0.3 + (QUEUE_LIFETIME * (2 ** k - 1)) / (2 ** (attempts - 1) - 1));
    }
    return { starts, finished: created + QUEUE_LIFETIME };
  }
  for (let k = 0; k < attempts; k += 1) starts.push(created + 0.3 + k * 900);
  const last = starts[starts.length - 1] ?? created;
  return { starts, finished: status === RETURNED ? last + 1 : undefined };
}

export function transcript(
  r: (salt: number) => number,
  host: string,
  ip: string,
  tls: boolean,
  from: string,
  to: string,
  reply: number,
): { lines: TranscriptLine[]; duration: number } {
  const ms = (salt: number, base: number) => Math.round((base + r(salt) * base * 2) * 10) / 10;
  const text = REPLIES[reply]?.text ?? "";
  const lines: TranscriptLine[] = [{ from: "C", text: `connect ${ip} -> ${host}`, ms: ms(1, 20) }];
  if (reply === R.timeout) {
    lines.push({ from: "S", text: "no reply after 10s", ms: 10_000 });
    return { lines, duration: 10_000 + (lines[0]?.ms ?? 0) };
  }
  lines.push({ from: "S", text: `220 ${host.replace(/:25$/, "")} ESMTP`, ms: ms(2, 30) });
  lines.push({ from: "C", text: `EHLO mail.example.com` });
  lines.push({ from: "S", text: `250 ${host.replace(/:25$/, "")}, 6 extensions`, ms: ms(3, 8) });
  if (tls) {
    lines.push({ from: "C", text: "STARTTLS" });
    lines.push({ from: "S", text: "220 2.0.0 Ready to start TLS", ms: ms(4, 5) });
  }
  lines.push({ from: "C", text: `MAIL FROM:<${from}>` });
  lines.push({ from: "S", text: "250 2.1.0 Sender OK", ms: ms(5, 6) });
  lines.push({ from: "C", text: `RCPT TO:<${to}>` });
  if (reply !== R.ok) {
    lines.push({ from: "S", text, ms: ms(6, 8) });
  } else {
    lines.push({ from: "S", text: "250 2.1.5 Recipient OK", ms: ms(6, 6) });
    lines.push({ from: "C", text: "DATA" });
    lines.push({ from: "S", text: "354 Go ahead", ms: ms(7, 4) });
    lines.push({ from: "C", text: "(message, then .)" });
    lines.push({ from: "S", text, ms: ms(8, 120) });
  }
  lines.push({ from: "C", text: "QUIT" });
  return { lines, duration: lines.reduce((n, l) => n + (l.ms ?? 0), 0) };
}

export function headersOf(h: {
  from: string;
  to: string;
  subject: string;
  date: string;
  messageId: string;
  domain: string;
  unsubscribe?: string;
  source: string;
}) {
  return [
    { name: "From", value: h.from },
    { name: "To", value: h.to },
    { name: "Subject", value: h.subject },
    { name: "Date", value: h.date },
    { name: "Message-ID", value: h.messageId },
    { name: "MIME-Version", value: "1.0" },
    { name: "Content-Type", value: 'multipart/alternative; boundary="afl-boundary"' },
    {
      name: "DKIM-Signature",
      value: `v=1; a=rsa-sha256; c=relaxed/relaxed; d=${h.domain}; s=afl1; h=from:to:subject:date:message-id`,
    },
    ...(h.unsubscribe
      ? [
          { name: "List-Unsubscribe", value: `<${h.unsubscribe}>` },
          { name: "List-Unsubscribe-Post", value: "List-Unsubscribe=One-Click" },
        ]
      : []),
    { name: "X-Afluem-Source", value: h.source },
  ];
}

const PERSON =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)";

/** Opens and clicks of a delivered message from example.com, the domain that tracks both: an Apple Mail Privacy Protection fetch soon after delivery for some, then a person's opens and, for some, a click. */
function engagementOf(
  r: (salt: number) => number,
  delivered: number,
  domain: string,
  now: number,
): MessageEngagement | undefined {
  if (r(120) > 0.6) return undefined;
  let events: EngagementEvent[] = [];
  if (r(121) < 0.35) {
    events.push({
      type: "opened",
      occurred_at: isoMs(delivered + 4 + r(122) * 40),
      user_agent: "Mozilla/5.0",
      ip: "17.58.63.12",
      machine: "apple_mpp",
    });
  }
  const opened = delivered + 120 + r(123) * 5_400;
  events.push({
    type: "opened",
    occurred_at: isoMs(opened),
    user_agent: PERSON,
    ip: "198.51.100.24",
  });
  if (r(124) < 0.45) {
    events.push({
      type: "clicked",
      occurred_at: isoMs(opened + 20 + r(125) * 200),
      url: `https://${domain}/account?ref=mail`,
      link: 0,
      user_agent: PERSON,
      ip: "198.51.100.24",
    });
  }
  if (r(126) < 0.3) {
    events.push({
      type: "opened",
      occurred_at: isoMs(opened + 3_600 + r(127) * 30_000),
      user_agent: PERSON,
      ip: "198.51.100.24",
    });
  }
  events = events.filter((e) => Date.parse(e.occurred_at) <= now * 1000);
  if (events.length === 0) return undefined;
  const people = events.filter((e) => !e.machine);
  const firstOf = (type: EngagementEvent["type"]) =>
    people.find((e) => e.type === type)?.occurred_at;
  const openedAt = firstOf("opened");
  const clickedAt = firstOf("clicked");
  return {
    opens: events.filter((e) => e.type === "opened").length,
    clicks: events.filter((e) => e.type === "clicked").length,
    ...(openedAt ? { opened_at: openedAt } : {}),
    ...(clickedAt ? { clicked_at: clickedAt } : {}),
    events: events.reverse(),
  };
}

/** The opens and clicks of the message at i, the same on the list and on its page. */
export function engagementAt(log: Log, i: number): MessageEngagement | undefined {
  const sender = SOURCES[log.source[i] ?? 0]?.domain ?? "example.com";
  const { finished } = schedule(log, i);
  if (log.status[i] !== DELIVERED || finished === undefined || sender !== "example.com") return;
  const r = (salt: number) =>
    noise((log.created[i] ?? 0) * 13 + (log.cellIndex[i] ?? 0) * 7_919 + salt * 65_537);
  return engagementOf(r, finished, sender, log.now);
}

const hasList = (query: GetMessageQuery) =>
  Object.values(query).some((v) => v !== undefined && (!Array.isArray(v) || v.length > 0));

/** One message with its headers, its sessions and, with a list query, its neighbors. */
export function messageDetail(log: Log, id: string, query: GetMessageQuery): MessageDetail {
  const i = findMessage(log, id);
  if (i < 0) throw new ApiError(404, `No message ${id} in the last 14 days.`);
  const { engagement: _, ...message } = toMessage(log, i);
  const source = SOURCES[log.source[i] ?? 0];
  const { to } = words(log, i);
  const r = (salt: number) =>
    noise((log.created[i] ?? 0) * 13 + (log.cellIndex[i] ?? 0) * 7_919 + salt * 65_537);
  const ip = ipOf(log, i);
  const domain = to.split("@")[1] ?? "example.net";
  const envelope = `bounce+${id.toLowerCase()}@${source?.domain ?? "example.com"}`;
  const { starts, finished } = schedule(log, i);
  const first = log.firstDeferral[i] ?? NONE;
  const last = log.last[i] ?? NONE;
  const sessions: Session[] = starts.map((start, k) => {
    const final = k === starts.length - 1;
    const reply =
      final && last !== R.expired && last !== NONE ? last : first === NONE ? last : first;
    const host = `mx${(k % 2) + 1}.${domain}:25`;
    const s = transcript(
      (salt) => r(k * 31 + salt),
      host,
      ip,
      log.tls[i] === 1,
      envelope,
      to,
      reply,
    );
    const meta = REPLIES[reply];
    const next =
      meta &&
      meta.code >= 400 &&
      meta.code < 500 &&
      (!final || log.status[i] === DEFERRED || last === R.expired)
        ? (starts[k + 1] ?? (log.status[i] === DEFERRED ? nextAttempt(log, i) : undefined))
        : undefined;
    return {
      number: k + 1,
      started_at: isoMs(start),
      mx: host,
      ip,
      ...(log.tls[i] === 1 && reply !== R.timeout ? { tls: "TLS 1.3" } : {}),
      ...(meta && reply !== R.timeout
        ? {
            reply: {
              code: meta.code,
              enhanced_code: meta.enhanced,
              ...(meta.category ? { category: meta.category } : {}),
            },
          }
        : {}),
      reply_text: meta?.text ?? "",
      duration_ms: Math.round(s.duration),
      ...(next !== undefined ? { next_attempt_at: isoMs(next) } : {}),
      transcript: s.lines,
    };
  });
  const created = log.created[i] ?? 0;
  const retryAt = log.status[i] === DEFERRED ? nextAttempt(log, i) : undefined;
  const sender = source?.domain ?? "example.com";
  const messageId = `<${id.toLowerCase()}@${sender}>`;
  const detail: MessageDetail = {
    ...message,
    header_message_id: messageId,
    size_bytes: Math.round(8_000 + r(90) * 56_000),
    ip,
    dkim_domain: sender,
    expires_at: iso(created + QUEUE_LIFETIME),
    ...(retryAt !== undefined ? { next_attempt_at: isoMs(retryAt) } : {}),
    ...(finished !== undefined ? { finished_at: isoMs(finished) } : {}),
    headers: headersOf({
      from: source?.from ?? "",
      to,
      subject: message.subject,
      date: date(created),
      messageId,
      domain: sender,
      ...(source?.marketing
        ? { unsubscribe: `https://${source.domain}/u/${id.toLowerCase()}` }
        : {}),
      source: `${source?.type ?? ""} ${source?.name ?? ""}`,
    }),
    sessions,
  };
  const engagement = engagementAt(log, i);
  if (engagement) detail.engagement = engagement;
  if (hasList(query)) {
    const { matched } = matchList(log, query);
    const at = matched.indexOf(i);
    if (at >= 0) {
      const before = matched[at - 1];
      const after = matched[at + 1];
      detail.neighbors = neighborsAt(
        at,
        matched.length,
        before !== undefined ? words(log, before).id : undefined,
        after !== undefined ? words(log, after).id : undefined,
      );
    }
  }
  return detail;
}
