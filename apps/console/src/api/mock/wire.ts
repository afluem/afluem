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

export function personSearch(q: string | undefined) {
  const text = (q ?? "").trim().toLowerCase();
  return (p: { email: string; name?: string }) =>
    !text || p.email.includes(text) || p.name?.toLowerCase().includes(text) === true;
}
