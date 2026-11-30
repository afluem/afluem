import { runtimeConfig } from "../../runtime.ts";
import type { Instance } from "../types.ts";

export function instance({
  queued,
  oldest,
  update,
}: {
  queued: number;
  oldest: number;
  update: boolean;
}): Instance {
  const { version } = runtimeConfig();
  return {
    hostname: "mail.example.com",
    version,
    ...(update ? { latest_version: "v0.2.0" } : {}),
    listeners: [
      { name: "smtp", port: 25, state: "listening" },
      { name: "submission", port: 587, state: "listening" },
    ],
    queue: {
      messages: queued,
      oldest_seconds: oldest,
      status: oldest > 3 * 3600 ? "warn" : "ok",
    },
    disk: { used_ratio: 0.38, status: "ok" },
  };
}
