import { ApiError } from "../errors.ts";
import type {
  ContactOutcome,
  ListNewsletterRecipientsQuery,
  NewsletterRecipient,
  NewsletterRecipientCounts,
  NewsletterRecipientList,
} from "../types.ts";
import { contactsVersion, everyone, suppressedAddresses } from "./contacts.ts";
import {
  type Delivery,
  deliveryOf,
  inSegment,
  type SentNewsletter,
  sendTimeOf,
} from "./deliveries.ts";
import type { Log } from "./engine.ts";
import type { Person } from "./people.ts";
import { suppressionsVersion } from "./suppressions.ts";

const isoOf = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");

export interface RecipientRow {
  person: Person;
  d: Delivery;
}

export interface Tally {
  rows: RecipientRow[];
  counts: NewsletterRecipientCounts;
  zones: { time_zone: string; count: number }[];
  zoneless: number;
  first: number;
  last: number;
}

export interface Audience {
  subscribers: number;
  suppressed: number;
  outside: number;
  gets: number;
  unnamed: number;
  zones: { time_zone: string; count: number }[];
  zoneless: number;
}

const stateKey = (log: Log) => `${log.now}|${contactsVersion()}|${suppressionsVersion()}`;

const tallies = new Map<string, Tally>();
const audiences = new Map<string, Audience>();

function remember<T>(cache: Map<string, T>, key: string, build: () => T): T {
  const found = cache.get(key);
  if (found) return found;
  if (cache.size > 64) cache.clear();
  const value = build();
  cache.set(key, value);
  return value;
}

function zoneList(people: Person[]) {
  const byZone = new Map<string, number>();
  let zoneless = 0;
  for (const p of people) {
    if (p.time_zone) byZone.set(p.time_zone, (byZone.get(p.time_zone) ?? 0) + 1);
    else zoneless += 1;
  }
  const zones = [...byZone]
    .map(([time_zone, count]) => ({ time_zone, count }))
    .sort((a, b) => b.count - a.count || a.time_zone.localeCompare(b.time_zone));
  return { zones, zoneless };
}

const reached = (outcome: ContactOutcome, wanted: ContactOutcome) =>
  outcome === wanted ||
  (wanted === "delivered" && outcome !== "returned") ||
  (wanted === "opened" && outcome === "clicked");

const OUTCOMES: ContactOutcome[] = [
  "delivered",
  "opened",
  "clicked",
  "returned",
  "complained",
  "unsubscribed",
];

function countsOf(rows: RecipientRow[]): NewsletterRecipientCounts {
  const counts: NewsletterRecipientCounts = {
    all: rows.length,
    delivered: 0,
    opened: 0,
    clicked: 0,
    returned: 0,
    complained: 0,
    unsubscribed: 0,
  };
  for (const { d } of rows) for (const o of OUTCOMES) if (reached(d.outcome, o)) counts[o] += 1;
  return counts;
}

/** Who a sent newsletter reached and what it did for each, from the contacts as they are now. */
export function tally(log: Log, n: SentNewsletter): Tally {
  const key = `${stateKey(log)}|${n.id}|${n.send_at}|${n.local_time ?? false}`;
  return remember(tallies, key, () => {
    const suppressed = suppressedAddresses(log);
    const now = log.now * 1000;
    const rows: RecipientRow[] = [];
    for (const person of everyone()) {
      const d = deliveryOf(person, n, suppressed.get(person.email), now);
      if (d) rows.push({ person, d });
    }
    rows.sort((a, b) => b.d.at - a.d.at || a.person.id.localeCompare(b.person.id));
    const { zones, zoneless } = zoneList(rows.map((r) => r.person));
    let first = Number.POSITIVE_INFINITY;
    let last = Number.NEGATIVE_INFINITY;
    for (const { person } of rows) {
      const sent = sendTimeOf(person, n);
      first = Math.min(first, sent);
      last = Math.max(last, sent);
    }
    const at = Date.parse(n.send_at);
    return {
      rows,
      counts: countsOf(rows),
      zones,
      zoneless,
      first: rows.length ? first : at,
      last: rows.length ? last : at,
    };
  });
}

/**
 * Who a newsletter to a topic gets now: the topic's contacts, less the suppressed, less those
 * outside the segment; the same contacts Contacts counts under the topic.
 */
export function audience(log: Log, topic: string, segment?: string): Audience {
  const key = `${stateKey(log)}|${topic}|${segment ?? ""}`;
  return remember(audiences, key, () => {
    const suppressedMap = suppressedAddresses(log);
    const now = log.now * 1000;
    let subscribers = 0;
    let suppressed = 0;
    let outside = 0;
    let unnamed = 0;
    const gets: Person[] = [];
    for (const p of everyone()) {
      if (!p.topics.includes(topic)) continue;
      subscribers += 1;
      if (suppressedMap.has(p.email)) suppressed += 1;
      else if (segment && !inSegment(p, now)) outside += 1;
      else {
        gets.push(p);
        if (!p.name) unnamed += 1;
      }
    }
    return { subscribers, suppressed, outside, gets: gets.length, unnamed, ...zoneList(gets) };
  });
}

/** The message id of the send to one contact, as Messages lists it. */
export const messageIdOf = (newsletterId: string, contactId: string) =>
  `msg_NL${newsletterId.replace(/\D/g, "")}X${Number(contactId.replace(/\D/g, ""))
    .toString(36)
    .toUpperCase()}`;

function toRecipient(n: SentNewsletter, { person, d }: RecipientRow): NewsletterRecipient {
  return {
    contact_id: person.id,
    email: person.email,
    ...(person.name ? { name: person.name } : {}),
    provider: { id: d.provider.id, label: d.provider.label },
    outcome: d.outcome,
    at: isoOf(Math.floor(d.at / 1000) * 1000),
    message_id: messageIdOf(n.id, person.id),
  };
}

export function listRecipients(
  log: Log,
  n: SentNewsletter,
  query: ListNewsletterRecipientsQuery,
): NewsletterRecipientList {
  const q = (query.q ?? "").trim().toLowerCase();
  const limit = query.limit ?? 25;
  if (limit < 1 || limit > 100) throw new ApiError(400, "limit must be between 1 and 100");
  const searched = tally(log, n).rows.filter(
    (r) => !q || r.person.email.includes(q) || r.person.name?.toLowerCase().includes(q),
  );
  const outcome = query.outcome;
  const matched = outcome ? searched.filter((r) => reached(r.d.outcome, outcome)) : searched;
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const has_more = offset + limit < matched.length;
  return {
    data: matched.slice(offset, offset + limit).map((r) => toRecipient(n, r)),
    total: matched.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
    counts: countsOf(searched),
  };
}
