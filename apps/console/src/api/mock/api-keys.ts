import { ApiError } from "../errors.ts";
import type { ApiKey, ApiKeyCreated, ApiKeyList, ApiKeyRequest, ApiKeyUpdate } from "../types.ts";
import { uuidOf } from "./wire.ts";

const INITIAL: ApiKey[] = [
  {
    id: "00000005-0000-7000-8000-0000000000a1",
    name: "prod-renewals",
    prefix: "afl_r4w8n2kd",
    permission: "sending_access",
    messages_per_hour: 20_000,
    created_at: "2026-10-14T09:12:00Z",
    last_used_at: "2026-11-30T21:40:00Z",
  },
  {
    id: "00000004-0000-7000-8000-0000000000a1",
    name: "prod-lifecycle",
    prefix: "afl_l6c3y7tm",
    permission: "full_access",
    created_at: "2026-09-02T15:30:00Z",
    last_used_at: "2026-11-30T21:52:00Z",
  },
  {
    id: "00000003-0000-7000-8000-0000000000a1",
    name: "staging-app",
    prefix: "afl_s2g5p9qa",
    permission: "sending_access",
    created_at: "2026-07-21T11:05:00Z",
    last_used_at: "2026-11-28T16:18:00Z",
  },
  {
    id: "00000002-0000-7000-8000-0000000000a1",
    name: "prod-auth",
    prefix: "afl_a7h4t3ue",
    permission: "sending_access",
    created_at: "2026-05-11T08:47:00Z",
    last_used_at: "2026-11-30T21:55:00Z",
  },
  {
    id: "00000001-0000-7000-8000-0000000000a1",
    name: "prod-billing",
    prefix: "afl_b3l9g6vx",
    permission: "sending_access",
    created_at: "2026-03-03T13:20:00Z",
    last_used_at: "2026-11-30T21:49:00Z",
  },
  {
    id: "00000000-0000-7000-8000-0000000000a1",
    name: "legacy-billing",
    prefix: "afl_x5q2m8zc",
    permission: "sending_access",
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

export function listApiKeys(seeded = true): ApiKeyList {
  const initial = new Set(INITIAL.map((k) => k.id));
  return { data: keys.filter((k) => seeded || !initial.has(k.id)).map((k) => ({ ...k })) };
}

const MAX_PER_HOUR = 100_000_000;

function checkLimit(n: number, lowest: number) {
  if (!Number.isInteger(n) || n < lowest || n > MAX_PER_HOUR)
    throw new ApiError(400, `messages_per_hour must be ${lowest} to ${MAX_PER_HOUR}`);
}

export function createApiKey(request: ApiKeyRequest, now: number): ApiKeyCreated {
  const trimmed = request.name.trim();
  const messagesPerHour = request.messages_per_hour;
  if (!trimmed || [...trimmed].length > 64)
    throw new ApiError(400, "name must be 1 to 64 characters");
  if (messagesPerHour !== undefined) checkLimit(messagesPerHour, 1);
  const permission = request.permission ?? "sending_access";
  if (permission !== "sending_access" && permission !== "full_access")
    throw new ApiError(400, "permission must be sending_access or full_access");
  created += 1;
  const prefix = `afl_${random(ALPHABET, 8)}`;
  const key: ApiKey = {
    id: uuidOf(0x100 + created, 0xa1),
    name: trimmed,
    prefix,
    permission,
    created_at: iso(now),
    ...(messagesPerHour ? { messages_per_hour: messagesPerHour } : {}),
  };
  keys = [key, ...keys];
  return { ...key, key: `${prefix}_${random(SECRET, 43)}` };
}

export function revokeApiKey(id: string, now: number): void {
  const key = keys.find((k) => k.id === id);
  if (!key) throw new ApiError(404, `no API key ${id}`);
  key.revoked_at ??= iso(now);
}

export function updateApiKey(id: string, update: ApiKeyUpdate): ApiKey {
  const key = keys.find((k) => k.id === id);
  if (!key) throw new ApiError(404, `no API key ${id}`);
  checkLimit(update.messages_per_hour, 0);
  if (update.messages_per_hour === 0) delete key.messages_per_hour;
  else key.messages_per_hour = update.messages_per_hour;
  return { ...key };
}

export function resetApiKeys() {
  keys = INITIAL.map((k) => ({ ...k }));
  created = 0;
}
