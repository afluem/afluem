import { runtimeConfig } from "../../runtime.ts";
import { ApiError } from "../errors.ts";
import type { InstanceMtaSts, InstanceSettings, MtaStsMode, SendingLimits } from "../types.ts";
import {
  INCIDENT_SECONDS,
  M365,
  PROVIDERS,
  QUEUE_LIFETIME,
  R,
  REPLIES,
  SOURCES,
} from "./catalog.ts";
import type { Log } from "./engine.ts";
import { spfAddresses } from "./ip-pools.ts";
import { iso } from "./wire.ts";

const DAY = 86_400;
const MB = 1_000_000;

export function instanceSettings(
  log: Log,
  update: boolean,
  now = log.now,
  seeded = true,
): InstanceSettings {
  const addresses = spfAddresses(now, seeded);
  return {
    hostname: "mail.example.com",
    version: runtimeConfig().version,
    ...(update ? { latest_version: "v0.2.0" } : {}),
    started_at: iso(log.now - 6 * DAY - 3 * 3600 - 41 * 60),
    listeners: [
      {
        name: "smtp",
        address: "0.0.0.0",
        port: 25,
        tls: "starttls_optional",
        auth: "none",
        max_message_bytes: 50 * MB,
        state: "listening",
      },
      {
        name: "submission",
        address: "0.0.0.0",
        port: 587,
        tls: "starttls_required",
        auth: "required",
        max_message_bytes: 50 * MB,
        state: "listening",
      },
    ],
    certificate: {
      names: ["mail.example.com"],
      issuer: "Example Issuing CA R3",
      not_after: iso(log.now - (log.now % DAY) + 23 * DAY),
      status: "ok",
    },
    queue: {
      lifetime_seconds: QUEUE_LIFETIME,
      first_retry_seconds: 900,
      max_retry_seconds: 4 * 3600,
    },
    spf: {
      host: "_spf.mail.example.com",
      value: `v=spf1 ${addresses.map((a) => `ip4:${a}`).join(" ")} -all`,
      status: addresses.length > 0 ? "ok" : "warn",
    },
    mta_sts: mtaSts(),
    database: { name: "afluem", size_bytes: 1_840_000_000, status: "ok" },
  };
}

const CONNECTIONS: Record<string, number> = {
  gmail: 20,
  microsoft_365: 10,
  outlook: 10,
  yahoo: 10,
  icloud: 5,
  proton: 5,
  other: 50,
};

const SOURCE_LIMIT: Record<string, number> = { key_01: 3000, smtp_01: 1000 };

/** Each limit with what is using it now, counted from the same log as every other page. */
export function sendingLimits(log: Log): SendingLimits {
  const byProvider = PROVIDERS.map(() => 0);
  const bySource = SOURCES.map(() => 0);
  let lastMinute = 0;
  for (let i = 0; i < log.size; i += 1) {
    const age = log.now - (log.created[i] ?? 0);
    if (age < 0 || age >= 3600) continue;
    bySource[log.source[i] ?? 0] = (bySource[log.source[i] ?? 0] ?? 0) + 1;
    if (age < 60) byProvider[log.provider[i] ?? 0] = (byProvider[log.provider[i] ?? 0] ?? 0) + 1;
    if (age < 60) lastMinute += 1;
  }
  const throttled = REPLIES[R.rateLimited];
  const providers = PROVIDERS.map((p, k) => {
    const connections = CONNECTIONS[p.id] ?? 10;
    const sent = byProvider[k] ?? 0;
    return {
      provider: { id: p.id, label: p.label },
      connections,
      ...(p.limitPerMinute ? { messages_per_minute: p.limitPerMinute } : {}),
      connections_in_use: Math.min(connections, Math.ceil(sent / 2)),
      sent_last_minute: sent,
      ...(k === M365 && throttled
        ? {
            backoff: {
              messages_per_minute: Math.max(1, Math.floor((p.limitPerMinute ?? 4) / 2)),
              since: iso(log.now - INCIDENT_SECONDS),
              reply: {
                code: throttled.code,
                enhanced_code: throttled.enhanced,
                ...(throttled.category ? { category: throttled.category } : {}),
              },
            },
          }
        : {}),
    };
  });
  return {
    instance: {
      messages_per_second: 50,
      connections: 200,
      rate_last_minute: Math.round((lastMinute / 60) * 10) / 10,
      connections_in_use: providers.reduce((n, p) => n + p.connections_in_use, 0),
    },
    providers,
    sources: SOURCES.map((s, k) => ({
      source: { type: s.type, id: s.id, name: s.name },
      ...(SOURCE_LIMIT[s.id] ? { messages_per_hour: SOURCE_LIMIT[s.id] } : {}),
      sent_last_hour: bySource[k] ?? 0,
    })),
  };
}

const POLICY_IDS: Record<MtaStsMode, string> = {
  testing: "3f9c2a7d41b0e6c85d12",
  enforce: "8b41e0c6a95d27f3104e",
};

let mtaStsMode: MtaStsMode = "testing";

/** The inbound's MTA-STS policy and the hostname's records; the id follows the mode. */
export function mtaSts(): InstanceMtaSts {
  const id = POLICY_IDS[mtaStsMode];
  return {
    mode: mtaStsMode,
    id,
    records: [
      { type: "MX", host: "mail.example.com", value: "10 mail.example.com" },
      { type: "CNAME", host: "mta-sts.mail.example.com", value: "mail.example.com" },
      { type: "TXT", host: "_mta-sts.mail.example.com", value: `v=STSv1; id=${id}` },
      {
        type: "TXT",
        host: "_smtp._tls.mail.example.com",
        value: "v=TLSRPTv1; rua=mailto:tlsrpt@mail.example.com",
      },
    ],
  };
}

export function updateMtaStsSettings(mode: MtaStsMode): InstanceMtaSts {
  if (mode !== "testing" && mode !== "enforce") {
    throw new ApiError(400, "mode must be one of testing, enforce");
  }
  mtaStsMode = mode;
  return mtaSts();
}

export function resetMtaSts() {
  mtaStsMode = "testing";
}
