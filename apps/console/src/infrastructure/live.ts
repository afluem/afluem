import { useRef, useState } from "react";

/** Whether a live page keeps refreshing; the LiveState button pauses and resumes it. */
export function useLivePause() {
  const [paused, setPaused] = useState(false);
  return { paused, toggle: () => setPaused((p) => !p), resume: () => setPaused(false) };
}

/**
 * The value as it was when the page paused, so a query another part of the console still
 * refreshes does not move the page; a new `key` (another range, another filter) lets it through.
 */
export function useHeld<T>(value: T, held: boolean, key = ""): T {
  const kept = useRef({ value, key });
  if (!held || kept.current.key !== key || kept.current.value === undefined)
    kept.current = { value, key };
  return kept.current.value;
}

/** The state a `LiveState` shows for the queries of a live page. */
export const liveState = (paused: boolean, error: unknown) =>
  paused ? ("paused" as const) : error ? ("stale" as const) : ("live" as const);

const pad = (n: number) => String(n).padStart(2, "0");

/** "14:32:05", the UTC time of a moment in ms. */
export function clockOf(ms: number) {
  const d = new Date(ms);
  return `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}:${pad(d.getUTCSeconds())}`;
}
