import { localToUtc } from "../../time-zones.ts";
import type { ContactOutcome, Suppression } from "../types.ts";
import type { Person } from "./people.ts";
import { noise } from "./random.ts";

const DAY = 86_400_000;
const HOUR = 3_600_000;

export const SEGMENT = "Active in 90 days";

const ENGAGED = 0.78;

export function hashText(text: string) {
  let h = 0;
  for (let k = 0; k < text.length; k += 1) h = (Math.imul(h, 31) + text.charCodeAt(k)) | 0;
  return h >>> 0;
}

/**
 * Whether a contact is in "Active in 90 days" at a time: added in the 90 days before it,
 * with an outcome on record, or one of the engaged contacts, fixed per contact.
 */
export function inSegment(p: Person, at: number) {
  const created = Date.parse(p.created_at);
  if (p.outcomes !== undefined || (created <= at && at - created <= 90 * DAY)) return true;
  return noise(hashText(`${p.id}|active`)) < ENGAGED;
}

export interface NewsletterProvider {
  id: string;
  label: string;
  weight: number;
  o: number;
  c: number;
}

/** The mailbox providers of the workspace's contacts, with how each opens and clicks. */
export const PROVIDERS: NewsletterProvider[] = [
  { id: "gmail", label: "Gmail", weight: 6920, o: 1.059, c: 1.097 },
  { id: "outlook", label: "Outlook.com", weight: 2110, o: 0.841, c: 0.778 },
  { id: "yahoo", label: "Yahoo", weight: 1960, o: 0.9, c: 0.9 },
  { id: "microsoft_365", label: "Microsoft 365", weight: 1840, o: 0.912, c: 1.167 },
  { id: "other", label: "Other", weight: 1398, o: 0.85, c: 0.8 },
  { id: "icloud", label: "Apple iCloud", weight: 1220, o: 1.246, c: 0.847 },
];

const TOTAL_WEIGHT = PROVIDERS.reduce((sum, p) => sum + p.weight, 0);

/** The provider of an address, the same for every send to it. */
export function providerOf(email: string): NewsletterProvider {
  let at = noise(hashText(`${email}|mx`)) * TOTAL_WEIGHT;
  for (const p of PROVIDERS) {
    at -= p.weight;
    if (at < 0) return p;
  }
  return PROVIDERS[PROVIDERS.length - 1] as NewsletterProvider;
}

/** A sent newsletter as the deliveries read it. */
export interface SentNewsletter {
  id: string;
  name: string;
  subject: string;
  from: string;
  topic: string;
  send_at: string;
  local_time?: boolean;
  segment?: string;
  delivered_rate: number;
  opened_rate: number;
  clicked_rate: number;
  unsubscribed_rate: number;
}

/** When the newsletter leaves for a contact: send_at, or its clock time in the contact's zone. */
export function sendTimeOf(
  p: Pick<Person, "time_zone">,
  n: Pick<SentNewsletter, "send_at" | "local_time">,
) {
  const at = Date.parse(n.send_at);
  return n.local_time ? localToUtc(at, p.time_zone ?? "UTC") : at;
}

/** Hours after the send at which people first open, then a tail after the first day. */
const SHAPE = [
  120, 104, 68, 48, 36, 32, 34, 38, 30, 24, 20, 16, 14, 12, 10, 9, 10, 14, 18, 20, 16, 12, 9, 7,
];
const TAIL = 0.16;
const SHAPE_TOTAL = SHAPE.reduce((a, b) => a + b, 0);

export function openDelay(r1: number, r2: number) {
  if (r1 >= 1 - TAIL) return DAY + Math.floor(r2 * 5 * DAY);
  let at = (r1 / (1 - TAIL)) * SHAPE_TOTAL;
  for (let h = 0; h < SHAPE.length; h += 1) {
    at -= SHAPE[h] ?? 0;
    if (at < 0) return h * HOUR + Math.floor(r2 * HOUR);
  }
  return 23 * HOUR;
}

export interface Delivery {
  outcome: ContactOutcome;
  /** When the instance accepted the message. */
  accepted: number;
  /** When the outcome happened. */
  at: number;
  opened_at?: number;
  provider: NewsletterProvider;
}

/**
 * What one sent newsletter did for one contact, as of now: absent when the contact did not get
 * it (added later, off the topic, suppressed before, outside the segment, or not sent yet).
 */
export function deliveryOf(
  p: Person,
  n: SentNewsletter,
  record: Suppression | undefined,
  now: number,
): Delivery | undefined {
  const sent = sendTimeOf(p, n);
  if (sent > now || sent <= Date.parse(p.created_at)) return undefined;
  const left = p.left.find((l) => l.topic === n.topic);
  const held =
    p.topics.includes(n.topic) || (left !== undefined && sent <= Date.parse(left.left_at));
  if (!held) return undefined;
  if (record && Date.parse(record.occurred_at) < sent) return undefined;
  if (n.segment && !inSegment(p, sent)) return undefined;
  const r = (salt: number) => noise(hashText(`${p.id}|${n.id}|${salt}`));
  const provider = providerOf(p.email);
  const accepted = sent + Math.floor(r(1) * 15 * 60_000);
  const delivered = accepted + 1_000 + Math.floor(r(2) * 9_000);
  const fixed = p.outcomes?.[n.id];
  if (fixed === "returned") return { outcome: fixed, accepted, at: delivered, provider };
  if (fixed === "complained") {
    const at = record ? Date.parse(record.occurred_at) : delivered + 3 * HOUR;
    return { outcome: fixed, accepted, at: Math.max(at, delivered), provider };
  }
  if (fixed === "unsubscribed") {
    const at = left ? Date.parse(left.left_at) : delivered + HOUR;
    return { outcome: fixed, accepted, at: Math.max(at, delivered), provider };
  }
  const roll = r(0);
  const opens = Math.min(1, n.opened_rate * provider.o);
  const clicks = Math.min(opens, n.clicked_rate * provider.c);
  if (roll >= opens) return { outcome: "delivered", accepted, at: delivered, provider };
  const opened = delivered + openDelay(r(3), r(4));
  if (opened > now) return { outcome: "delivered", accepted, at: delivered, provider };
  if (roll < clicks) {
    const clicked = opened + 20_000 + Math.floor(r(5) * 600_000);
    if (clicked <= now)
      return { outcome: "clicked", accepted, at: clicked, opened_at: opened, provider };
  }
  return { outcome: "opened", accepted, at: opened, opened_at: opened, provider };
}
