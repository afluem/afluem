import type { StatusKind } from "@afluem/react";
import type { IpAddress, IpDetail, IpPool, Node } from "../api/index.ts";
import { stamp } from "./messages-model.ts";
import { formatCount, formatPercent } from "./metric-model.ts";

export const IPS_PATH = "/infrastructure/ips";

export const ipPath = (address: string) => `${IPS_PATH}/${address}`;

type Step = NonNullable<IpAddress["provisioning"]>[number];

export const STEP: Record<Step["step"], string> = {
  allocate: "Allocate address",
  reverse_dns: "Set reverse DNS",
  spf: "Add to SPF",
  blocklists: "Check blocklists",
  warmup: "Start warm-up",
};

export function ipState(ip: IpAddress): { kind: StatusKind; word: string } {
  if (ip.state === "paused") return { kind: "unknown", word: "Paused" };
  if (ip.state === "provisioning") return { kind: "info", word: "Provisioning" };
  if (ip.ptr_state === "missing") return { kind: "warn", word: "No PTR" };
  if (ip.ptr_state === "mismatch") return { kind: "warn", word: "PTR mismatch" };
  if (ip.state === "warming") return { kind: "info", word: "Warming" };
  return { kind: "ok", word: "Active" };
}

/** Whether the address needs the operator: its reverse DNS is wrong once it sends. */
export const needsFix = (ip: IpAddress) =>
  ip.state !== "provisioning" && ip.ptr_state !== "matches";

/** The line under an address: its PTR and what it sent, or where its setup stands. */
export function ipLine(ip: IpAddress): string {
  if (ip.state === "provisioning") {
    const steps = ip.provisioning ?? [];
    const at = steps.findIndex((s) => s.state !== "done");
    const step = steps[at];
    return step
      ? `Provisioning, step ${at + 1} of ${steps.length}: ${STEP[step.step].charAt(0).toLowerCase()}${STEP[step.step].slice(1)}`
      : "Provisioning";
  }
  const parts = ip.ptr ? [ip.ptr] : [];
  if (ip.paused_at) {
    parts.push(`paused ${stamp(ip.paused_at).slice(0, 11)} UTC`);
    if (ip.pause_reason) parts.push(ip.pause_reason);
    return parts.join(", ");
  }
  if (ip.warmup) {
    parts.push(
      `day ${ip.warmup.day} of ${ip.warmup.days}`,
      `${formatCount(ip.sent_24h)} of ${formatCount(ip.warmup.daily_limit)} today`,
    );
    return parts.join(", ");
  }
  parts.push(`${formatCount(ip.sent_24h)} sent, 24h`);
  if (ip.sent_24h > 0 && ip.deferred_rate_24h !== undefined)
    parts.push(`${formatPercent(ip.deferred_rate_24h)}% deferred`);
  return parts.join(", ");
}

/** The line under a pool's name: the sources that send through it. */
export const poolLine = (pool: IpPool) =>
  pool.sources.length > 0
    ? `Sends for ${pool.sources.map((s) => s.name).join(", ")}`
    : "No source sends through this pool";

/** Whether a pool can go: it holds no address, no source sends through it, and it is not the default. */
export const deletable = (pool: IpPool) =>
  pool.ips.length === 0 && pool.sources.length === 0 && pool.name !== "default";

export function ipsSummary(pools: IpPool[]): string {
  const ips = pools.flatMap((p) => p.ips);
  const fix = ips.filter(needsFix).length;
  const plural = (n: number, one: string, many: string) =>
    `${formatCount(n)} ${n === 1 ? one : many}`;
  const head = `${plural(ips.length, "IP", "IPs")} in ${plural(pools.length, "pool", "pools")}`;
  return fix === 0 ? head : `${head}, ${fix} ${fix === 1 ? "needs" : "need"} a fix`;
}

/** The last day of the warm-up, counted from the newest day on record. */
export function warmupEnds(d: IpDetail): string | undefined {
  const last = d.warmup_days?.at(-1);
  if (!d.warmup || !last) return undefined;
  const end = new Date(`${last.date}T00:00:00Z`);
  end.setUTCDate(end.getUTCDate() + d.warmup.days - last.day);
  return end.toISOString().slice(0, 10);
}

/** The settings a node delivers with, in one line. */
export function nodeSettingsLine(n: Node): string {
  const s = n.settings;
  const rate = s.messages_per_second
    ? `${formatCount(s.messages_per_second)}/s shared`
    : "no rate limit";
  const mailbox = s.sessions_per_mailbox
    ? `${s.sessions_per_mailbox} per mailbox`
    : "each mailbox's own sessions";
  return `Batch ${s.batch}, ${rate}, ${mailbox}, ${s.sessions_per_domain} per other domain`;
}

/** Whether the node that owns an address delivers now: absent until a node claims it. */
export function nodeOf(ip: IpAddress, nodes: Node[] | undefined) {
  if (!ip.node) return { kind: "unknown" as StatusKind, word: "No node yet" };
  const node = nodes?.find((n) => n.id === ip.node);
  if (!node) return { kind: "unknown" as StatusKind, word: ip.node };
  return node.live
    ? { kind: "ok" as StatusKind, word: `${node.id}, live` }
    : {
        kind: "fail" as StatusKind,
        word: `${node.id}, last seen ${stamp(node.last_seen_at).slice(0, 11)} UTC`,
      };
}
