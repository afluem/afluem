import { ApiError } from "../errors.ts";

export const iso = (seconds: number) =>
  new Date(seconds * 1000).toISOString().replace(".000Z", "Z");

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

/** A UUIDv7-shaped mock id that carries two numbers, as the server's ids are UUIDs. */
export const uuidOf = (a: number, b: number, variant: "8" | "9" | "a" | "b" = "8") =>
  `${a.toString(16).padStart(8, "0")}-0000-7000-${variant}000-${b.toString(16).padStart(12, "0")}`;

/** The two numbers of a uuidOf id of the variant, or undefined. */
export function numbersOf(id: string, variant: "8" | "9" | "a" | "b" = "8") {
  const match = new RegExp(`^([0-9a-f]{8})-0000-7000-${variant}000-([0-9a-f]{12})$`).exec(id);
  if (!match) return undefined;
  return [Number.parseInt(match[1] ?? "", 16), Number.parseInt(match[2] ?? "", 16)] as const;
}
