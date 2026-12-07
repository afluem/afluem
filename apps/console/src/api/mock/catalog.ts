import type { ReplyCategory, SourceType } from "../types.ts";

interface MockSource {
  type: SourceType;
  id: string;
  name: string;
  from: string;
  domain: string;
  pool: string;
  subjects: string[];
  weight: number;
  returnFactor: number;
  marketing?: boolean;
}

export const SOURCES: MockSource[] = [
  {
    type: "api_key",
    id: "00000001-0000-7000-8000-0000000000a1",
    name: "prod-billing",
    from: "billing@example.com",
    domain: "example.com",
    pool: "transactional",
    subjects: ["Invoice 2026-{n}", "Payment received", "Your receipt from Acme"],
    weight: 62,
    returnFactor: 0.7,
  },
  {
    type: "api_key",
    id: "00000006-0000-7000-8000-0000000000a1",
    name: "smtp-relay-01",
    from: "alerts@example.org",
    domain: "example.org",
    pool: "bulk",
    subjects: ["Weekly digest", "Backup finished on db-{n}", "Disk usage above 80% on app-{n}"],
    weight: 11,
    returnFactor: 3,
  },
  {
    type: "api_key",
    id: "00000004-0000-7000-8000-0000000000a1",
    name: "prod-lifecycle",
    from: "hello@example.com",
    domain: "example.com",
    pool: "bulk",
    subjects: ["Welcome to Acme, {name}", "Three things to set up first", "Your first week"],
    weight: 9,
    returnFactor: 2.2,
    marketing: true,
  },
  {
    type: "api_key",
    id: "00000005-0000-7000-8000-0000000000a1",
    name: "prod-renewals",
    from: "hello@example.com",
    domain: "example.com",
    pool: "bulk",
    subjects: ["Your renewal is in 7 days", "Your plan renews tomorrow"],
    weight: 8,
    returnFactor: 0.8,
    marketing: true,
  },
  {
    type: "api_key",
    id: "00000002-0000-7000-8000-0000000000a1",
    name: "prod-auth",
    from: "security@example.com",
    domain: "example.com",
    pool: "transactional",
    subjects: ["Password reset", "Your sign-in code is {n}", "New sign-in from Firefox"],
    weight: 7,
    returnFactor: 0.3,
  },
  {
    type: "api_key",
    id: "00000003-0000-7000-8000-0000000000a1",
    name: "staging-app",
    from: "staging@example.net",
    domain: "example.net",
    pool: "transactional",
    subjects: ["[staging] Test message {n}"],
    weight: 3,
    returnFactor: 1,
  },
];

interface MockProvider {
  id: string;
  label: string;
  domains: string[];
  weight: number;
  deferBase: number;
  latency: number;
}

export const PROVIDERS: MockProvider[] = [
  {
    id: "gmail",
    label: "Gmail",
    domains: ["gmail.com", "googlemail.com"],
    weight: 39,
    deferBase: 0.012,
    latency: 0.9,
  },
  {
    id: "outlook",
    label: "Outlook.com",
    domains: ["outlook.com", "hotmail.com", "live.com", "msn.com"],
    weight: 17,
    deferBase: 0.02,
    latency: 1.6,
  },
  {
    id: "yahoo",
    label: "Yahoo",
    domains: ["yahoo.com", "ymail.com", "rocketmail.com"],
    weight: 8,
    deferBase: 0.025,
    latency: 1.2,
  },
  {
    id: "icloud",
    label: "Apple iCloud",
    domains: ["icloud.com", "me.com", "mac.com"],
    weight: 5,
    deferBase: 0.01,
    latency: 0.8,
  },
  {
    id: "proton",
    label: "Proton",
    domains: ["proton.me", "protonmail.com", "pm.me"],
    weight: 2,
    deferBase: 0.01,
    latency: 0.7,
  },
  { id: "other", label: "Other", domains: [], weight: 29, deferBase: 0.04, latency: 1.8 },
];

export const OUTLOOK = PROVIDERS.findIndex((p) => p.id === "outlook");
export const GMAIL = PROVIDERS.findIndex((p) => p.id === "gmail");
export const OTHER = PROVIDERS.findIndex((p) => p.id === "other");

interface MockReply {
  code: number;
  enhanced: string;
  category?: ReplyCategory;
  text: string;
}

export const REPLIES: MockReply[] = [
  { code: 250, enhanced: "2.0.0", text: "250 2.0.0 OK: queued as <id>" },
  {
    code: 421,
    enhanced: "4.7.28",
    category: "rate_limited",
    text: "421 4.7.28 Server busy, try again later from [203.0.113.25]",
  },
  {
    code: 451,
    enhanced: "4.7.1",
    category: "policy",
    text: "451 4.7.1 Greylisted, please try again in 300 seconds",
  },
  {
    code: 452,
    enhanced: "4.2.2",
    category: "mailbox_full",
    text: "452 4.2.2 The mailbox of <recipient> is out of storage space",
  },
  {
    code: 421,
    enhanced: "4.7.26",
    category: "sender_authentication",
    text: "421 4.7.26 Unauthenticated mail from example.org is rate limited until DMARC passes",
  },
  {
    code: 421,
    enhanced: "4.4.1",
    category: "server",
    text: "421 4.4.1 connect timed out after 10s on port 25 to mx.example.net",
  },
  {
    code: 550,
    enhanced: "5.1.1",
    category: "recipient_unknown",
    text: "550 5.1.1 The email account <recipient> does not exist",
  },
  {
    code: 550,
    enhanced: "5.7.26",
    category: "sender_authentication",
    text: "550 5.7.26 Unauthenticated mail from example.org is not accepted due to its DMARC policy",
  },
  {
    code: 554,
    enhanced: "5.7.1",
    category: "policy",
    text: "554 5.7.1 Service unavailable; client host [203.0.113.25] blocked",
  },
  {
    code: 552,
    enhanced: "5.2.2",
    category: "mailbox_full",
    text: "552 5.2.2 The mailbox of <recipient> is full",
  },
  {
    code: 554,
    enhanced: "5.4.7",
    category: "expired",
    text: "554 5.4.7 Delivery time expired after 5 days; last reply 421 4.7.0 try again later",
  },
];

export const R = {
  ok: 0,
  rateLimited: 1,
  greylisted: 2,
  mailboxFull4: 3,
  auth4: 4,
  timeout: 5,
  unknownUser: 6,
  auth5: 7,
  blocked: 8,
  mailboxFull5: 9,
  expired: 10,
} as const;

export const NAMES = [
  "lena",
  "kim",
  "joao",
  "mia",
  "rafael",
  "ana",
  "tiago",
  "noor",
  "sven",
  "ines",
  "omar",
  "yuki",
  "lucas",
  "priya",
  "hana",
  "marta",
  "ole",
  "zoe",
  "ravi",
  "elif",
  "ops",
  "team",
  "billing",
  "support",
  "hello",
  "admin",
  "it",
  "finance",
];

export const RECIPIENT_DOMAINS = ["example.com", "example.net", "example.org"];

export const AGE_BUCKETS = [
  { label: "5m", min_seconds: 0, max_seconds: 300 },
  { label: "10m", min_seconds: 300, max_seconds: 600 },
  { label: "20m", min_seconds: 600, max_seconds: 1200 },
  { label: "40m", min_seconds: 1200, max_seconds: 2400 },
  { label: "80m", min_seconds: 2400, max_seconds: 4800 },
  { label: "160m", min_seconds: 4800, max_seconds: 9600 },
  { label: "320m", min_seconds: 9600, max_seconds: 19200 },
  { label: "640m+", min_seconds: 19200 },
];

export const QUEUE_LIFETIME = 5 * 24 * 3600;
export const INCIDENT_SECONDS = 4.5 * 3600;

export interface MockIp {
  address: string;
  pool: string;
  ptr?: string;
  share: number;
  warmup?: { day: number; days: number; daily_limit: number };
  /** When the instance started provisioning an address added from the console, in seconds. */
  addedAt?: number;
  /** Adopted from an Elastic IP the instance did not allocate: only its owner releases it. */
  adopted?: boolean;
}

/** The most a new address may send on each day of its warm-up, as AFLUEM_WARMUP_SCHEDULE defaults. */
export const WARMUP = [
  50, 100, 500, 1_000, 5_000, 10_000, 20_000, 40_000, 70_000, 100_000, 150_000, 250_000, 400_000,
  600_000, 1_000_000, 2_000_000, 4_000_000,
];

/** The addresses of each pool and the share of the pool's mail each one sends. */
export const IPS: MockIp[] = [
  { address: "203.0.113.24", pool: "transactional", ptr: "mail1.example.com", share: 0.45 },
  { address: "203.0.113.25", pool: "transactional", share: 0.55 },
  { address: "203.0.113.26", pool: "bulk", ptr: "mail2.example.com", share: 0.85 },
  {
    address: "203.0.113.27",
    pool: "bulk",
    ptr: "mail3.example.com",
    share: 0.15,
    warmup: { day: 9, days: WARMUP.length, daily_limit: 70_000 },
  },
];
