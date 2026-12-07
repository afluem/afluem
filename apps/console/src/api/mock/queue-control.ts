import { ApiError } from "../errors.ts";
import type { QueueRetry, QueueState } from "../types.ts";
import { PROVIDERS } from "./catalog.ts";
import { iso } from "./wire.ts";

const paused = new Map<string, number>();
const retried = new Map<string, number>();

function mailbox(id: string) {
  const p = PROVIDERS.find((x) => x.id === id);
  if (!p) throw new ApiError(404, `no mailbox ${id}`);
  return { id: p.id, label: p.label };
}

/** When the mailbox's queue was paused, in seconds, while it is. */
export const pausedAt = (id: string) => paused.get(id);

/** When the mailbox's queue was last told to try now, in seconds. */
export const retriedAt = (id: string) => retried.get(id);

export function pauseQueue(id: string, now: number): QueueState {
  const p = mailbox(id);
  if (!paused.has(id)) paused.set(id, now);
  return { mailbox: p, paused_at: iso(paused.get(id) ?? now) };
}

export function resumeQueue(id: string): QueueState {
  const p = mailbox(id);
  paused.delete(id);
  return { mailbox: p };
}

export function retryQueue(id: string, now: number, waiting: number): QueueRetry {
  const p = mailbox(id);
  if (paused.has(id))
    throw new ApiError(409, `${p.label} is paused; resume it to retry its mail`, {
      code: "queue_paused",
    });
  retried.set(id, now);
  return { mailbox: p, retried: waiting };
}
