import { ApiError } from "../errors.ts";
import type { ApiKey, ApiKeyCreated, ApiKeyList } from "../types.ts";

const INITIAL: ApiKey[] = [
  {
    id: "key_05",
    name: "prod-renewals",
    prefix: "afl_r4w8n2kd",
    created_at: "2026-10-14T09:12:00Z",
    last_used_at: "2026-11-30T21:40:00Z",
  },
  {
    id: "key_04",
    name: "prod-lifecycle",
    prefix: "afl_l6c3y7tm",
    created_at: "2026-09-02T15:30:00Z",
    last_used_at: "2026-11-30T21:52:00Z",
  },
  {
    id: "key_03",
    name: "staging-app",
    prefix: "afl_s2g5p9qa",
    created_at: "2026-07-21T11:05:00Z",
    last_used_at: "2026-11-28T16:18:00Z",
  },
  {
    id: "key_02",
    name: "prod-auth",
    prefix: "afl_a7h4t3ue",
    created_at: "2026-05-11T08:47:00Z",
    last_used_at: "2026-11-30T21:55:00Z",
  },
  {
    id: "key_01",
    name: "prod-billing",
    prefix: "afl_b3l9g6vx",
    created_at: "2026-03-03T13:20:00Z",
    last_used_at: "2026-11-30T21:49:00Z",
  },
  {
    id: "key_00",
    name: "legacy-billing",
    prefix: "afl_x5q2m8zc",
    created_at: "2025-11-19T10:00:00Z",
    last_used_at: "2026-03-03T13:41:00Z",
    revoked_at: "2026-03-04T09:00:00Z",
  },
];

const ALPHABET = "abcdefghijklmnopqrstuvwxyz234567";
const SECRET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";

let keys: ApiKey[] = INITIAL.map((k) => ({ ...k }));
let created = 0;

const iso = (seconds: number) =>
  new Date(Math.floor(seconds) * 1000).toISOString().replace(".000Z", "Z");

const random = (alphabet: string, length: number) =>
  Array.from(
    crypto.getRandomValues(new Uint8Array(length)),
    (b) => alphabet[b % alphabet.length],
  ).join("");

export function listApiKeys(): ApiKeyList {
  return { data: keys.map((k) => ({ ...k })) };
}

export function createApiKey(name: string, now: number): ApiKeyCreated {
  const trimmed = name.trim();
  if (!trimmed || [...trimmed].length > 64)
    throw new ApiError(400, "name must be 1 to 64 characters");
  created += 1;
  const prefix = `afl_${random(ALPHABET, 8)}`;
  const key: ApiKey = { id: `key_new_${created}`, name: trimmed, prefix, created_at: iso(now) };
  keys = [key, ...keys];
  return { ...key, key: `${prefix}_${random(SECRET, 43)}` };
}

export function revokeApiKey(id: string, now: number): void {
  const key = keys.find((k) => k.id === id);
  if (!key) throw new ApiError(404, `no API key ${id}`);
  key.revoked_at ??= iso(now);
}

export function resetApiKeys() {
  keys = INITIAL.map((k) => ({ ...k }));
  created = 0;
}
