import { ApiError } from "../errors.ts";
import type { QueueRetry, QueueState } from "../types.ts";
import { PROVIDERS } from "./catalog.ts";

const paused = new Map<string, number>();
const retried = new Map<string, number>();

const iso = (seconds: number) => new Date(seconds * 1000).toISOString().replace(".000Z", "Z");

function provider(id: string) {
  const p = PROVIDERS.find((x) => x.id === id);
  if (!p) throw new ApiError(404, `No provider ${id}.`);
  return { id: p.id, label: p.label };
}

/** When the provider's queue was paused, in seconds, while it is. */
export const pausedAt = (id: string) => paused.get(id);

/** When the provider's queue was last told to try now, in seconds. */
export const retriedAt = (id: string) => retried.get(id);

export function pauseQueue(id: string, now: number): QueueState {
  const p = provider(id);
  if (!paused.has(id)) paused.set(id, now);
  return { provider: p, paused_at: iso(paused.get(id) ?? now) };
}

export function resumeQueue(id: string): QueueState {
  const p = provider(id);
  paused.delete(id);
  return { provider: p };
}

export function retryQueue(id: string, now: number, waiting: number): QueueRetry {
  const p = provider(id);
  if (paused.has(id)) throw new ApiError(409, `The queue for ${p.label} is paused.`);
  retried.set(id, now);
  return { provider: p, retried: waiting };
}
