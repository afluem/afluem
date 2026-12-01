import { ApiError } from "../errors.ts";

export const iso = (seconds: number) =>
  new Date(seconds * 1000).toISOString().replace(".000Z", "Z");

export const isoOf = (ms: number) => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");

export const isoMs = (seconds: number) => new Date(Math.round(seconds * 1000)).toISOString();

export function checkLimit(limit = 25) {
  if (limit < 1 || limit > 100) throw new ApiError(400, "limit must be between 1 and 100");
  return limit;
}

export function pageOf<T, R>(
  rows: readonly T[],
  query: { cursor?: string; limit?: number },
  map: (row: T) => R,
) {
  const offset = Number(query.cursor?.replace(/^o/, "") ?? 0) || 0;
  const limit = query.limit ?? 25;
  const has_more = offset + limit < rows.length;
  return {
    data: rows.slice(offset, offset + limit).map(map),
    total: rows.length,
    has_more,
    ...(has_more ? { next_cursor: `o${offset + limit}` } : {}),
  };
}

/** The limit up to which the server counts a list of messages and a position in it. */
export const MESSAGE_COUNT_CAP = 10_000;

/** A page of messages with its total counted up to the cap, as the server answers. */
export function messagePage<T, R>(
  rows: readonly T[],
  query: { cursor?: string; limit?: number },
  map: (row: T) => R,
) {
  const page = pageOf(rows, query, map);
  return {
    ...page,
    total: Math.min(rows.length, MESSAGE_COUNT_CAP),
    total_capped: rows.length > MESSAGE_COUNT_CAP,
  };
}

/** Where a message sits in its list, counted up to the cap, as the server answers. */
export function neighborsAt(at: number, total: number, previous?: string, next?: string) {
  const capped = at + 1 > MESSAGE_COUNT_CAP + 1 || total > MESSAGE_COUNT_CAP;
  return {
    position: Math.min(at + 1, MESSAGE_COUNT_CAP + 1),
    total: Math.min(total, MESSAGE_COUNT_CAP),
    capped,
    ...(previous ? { previous_id: previous } : {}),
    ...(next ? { next_id: next } : {}),
  };
}

export function personSearch(q: string | undefined) {
  const text = (q ?? "").trim().toLowerCase();
  return (p: { email: string; name?: string }) =>
    !text || p.email.includes(text) || p.name?.toLowerCase().includes(text) === true;
}
