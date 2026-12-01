import { ApiError } from "../errors.ts";
import type {
  GetMessageQuery,
  ListMessagesQuery,
  Message,
  MessageDetail,
  MessageList,
  SourceStats,
} from "../types.ts";
import { type BulkFilters, bulkDetail, bulkList, bulkMessage, matchBulk } from "./bulk-messages.ts";
import type { SentNewsletter } from "./deliveries.ts";
import type { Log } from "./engine.ts";
import { sentNewsletter, sentNewsletters } from "./newsletters.ts";
import { messageIdOf, type RecipientRow, tally } from "./recipients.ts";

function toMessage(n: SentNewsletter, row: RecipientRow): Message {
  const first = row.person.name?.split(" ")[0] ?? "there";
  return bulkMessage(
    {
      id: messageIdOf(n.id, row.person.id),
      from: n.from,
      to: row.person.email,
      subject: n.subject.replaceAll("{first_name}", first),
      source: { type: "newsletter", id: n.id, name: n.name },
      provider: { id: row.d.provider.id, label: row.d.provider.label },
    },
    row.d.accepted,
    row.d.outcome === "returned",
  );
}

function matched(log: Log, n: SentNewsletter, query: BulkFilters) {
  const rows = [...tally(log, n).rows].sort(
    (a, b) => b.d.accepted - a.d.accepted || b.person.id.localeCompare(a.person.id),
  );
  return matchBulk(rows, (row) => toMessage(n, row), query);
}

function find(id: string) {
  const n = sentNewsletter(id);
  if (!n) throw new ApiError(404, `No sent newsletter ${id}.`);
  return n;
}

/** Every message of one newsletter send, whatever the window: from and to bound the send. */
export function listNewsletterMessages(log: Log, query: ListMessagesQuery): MessageList {
  const n = find(query.newsletter ?? "");
  let from = Date.parse(n.send_at);
  let to = from;
  for (const row of tally(log, n).rows) {
    from = Math.min(from, row.d.accepted);
    to = Math.max(to, row.d.accepted + 1000);
  }
  return bulkList(matched(log, n, query), (row) => toMessage(n, row), from, to, query);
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
  const ids =
    query.newsletter === n.id
      ? matched(log, n, query).map((r) => messageIdOf(n.id, r.person.id))
      : undefined;
  return bulkDetail(
    toMessage(n, row),
    row.d.accepted,
    [30_000, 14_000],
    `newsletter ${n.name}`,
    ids,
  );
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
