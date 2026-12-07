import type { StatusKind } from "@afluem/react";
import type { Message, QueueMailboxRow, QueueSnapshot } from "../api/index.ts";
import { stamp } from "./messages-model.ts";
import { formatCount } from "./metric-model.ts";
import { formatAge, replyCode } from "./overview-model.ts";

type QueueAgeBucket = QueueSnapshot["age_buckets"][number];

/** A mailbox's queue as one state: paused, messages waiting, or clear. */
export function queueState(row: QueueMailboxRow): { kind: StatusKind; word: string } {
  if (row.paused_at) return { kind: "warn", word: "Paused" };
  if (row.total > 0) return { kind: "info", word: "Waiting" };
  return { kind: "ok", word: "Clear" };
}

/** The youngest age the oldest waiting message can have: the floor of its age bucket. */
export function oldestFloor(row: QueueMailboxRow, buckets: QueueAgeBucket[]): number | undefined {
  for (let k = row.counts.length - 1; k >= 0; k -= 1)
    if ((row.counts[k] ?? 0) > 0) return buckets[k]?.min_seconds;
  return undefined;
}

/** The line under a mailbox: how much waits for it and since when. */
export function mailboxLine(row: QueueMailboxRow, buckets: QueueAgeBucket[]): string {
  if (row.total === 0) return "Nothing waiting";
  const floor = oldestFloor(row, buckets);
  const waiting = `${formatCount(row.total)} waiting`;
  if (floor) return `${waiting}, oldest over ${formatAge(floor)}`;
  const first = buckets[0]?.max_seconds;
  return floor === 0 && first ? `${waiting}, oldest under ${formatAge(first)}` : waiting;
}

/** What a mailbox takes a minute, over the last 10 minutes. */
export const rateLine = (row: QueueMailboxRow) => `${row.rate_per_minute.toFixed(1)}/min`;

/** The line under a waiting message: how many tries and the last reply, or none yet. */
export function waitingLine(m: Message): string {
  const tries = m.attempts ?? 0;
  if (tries === 0) return "Not attempted yet";
  const last = m.last_reply ? `, last ${replyCode(m.last_reply)}` : "";
  return `${formatCount(tries)} ${tries === 1 ? "attempt" : "attempts"}${last}`;
}

/** When a waiting message is tried next, or that its queue is paused. */
export const nextTry = (m: Message) =>
  m.next_attempt_at ? `Next ${stamp(m.next_attempt_at).slice(6, 11)}` : "Paused";

/** The line under the title: how many messages wait for how many mailboxes. */
export function queueSummary(total: number, mailboxes: number): string {
  if (total === 0) return "Nothing is waiting";
  return `${formatCount(total)} ${total === 1 ? "message waits" : "messages wait"} for ${formatCount(mailboxes)} ${mailboxes === 1 ? "mailbox" : "mailboxes"}`;
}
