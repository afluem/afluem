import type { StatusKind } from "@afluem/react";
import type {
  DeliveryBucket,
  DeliveryStats,
  Finding,
  OutcomeCounts,
  QueueSnapshot,
  ReplyStats,
  SourceStats,
  StatsWindow,
} from "../api/index.ts";
import { REPLY_CATEGORY_LABEL, SOURCE_TYPE_LABEL } from "./copy.ts";
import { formatCount } from "./metric-model.ts";

/** A share of sent as a percentage with one decimal, or undefined when nothing was sent. */
export function rate(part: number, sent: number): number | undefined {
  return sent === 0 ? undefined : (part / sent) * 100;
}

export const formatRate = (value: number | undefined) =>
  value === undefined ? "-" : value.toFixed(1);

const signed = (value: number, digits: number) => {
  const text = Math.abs(value).toFixed(digits);
  if (Number(text) === 0) return text;
  return `${value > 0 ? "+" : "-"}${text}`;
};

/** The change of a count against the previous window: "+6.2%". */
export function countChange(current: number, previous: number): string | undefined {
  if (previous === 0) return undefined;
  return `${signed(((current - previous) / previous) * 100, 1)}%`;
}

/** The change of a rate against the previous window, in percentage points: "+0.4 pt". */
export function rateChange(current?: number, previous?: number) {
  if (current === undefined || previous === undefined) return undefined;
  const delta = Number((current - previous).toFixed(1));
  return { text: `${signed(delta, 1)} pt`, delta };
}

export type Outcome = "delivered" | "deferred" | "returned";

export interface MetricModel {
  id: "sent" | Outcome;
  label: string;
  value: string;
  unit?: string;
  detail?: string;
  tone?: "ok" | "fail";
  spark: number[];
}

const bucketRate = (b: DeliveryBucket, outcome: Outcome) => rate(b[outcome], b.sent) ?? 0;

function rateMetric(
  outcome: Outcome,
  label: string,
  totals: OutcomeCounts,
  previous: OutcomeCounts,
  buckets: DeliveryBucket[],
  better: "up" | "down",
): MetricModel {
  const current = rate(totals[outcome], totals.sent);
  const change = rateChange(current, rate(previous[outcome], previous.sent));
  const tone =
    !change || change.delta === 0
      ? undefined
      : change.delta > 0 === (better === "up")
        ? "ok"
        : "fail";
  return {
    id: outcome,
    label,
    value: formatRate(current),
    unit: current === undefined ? undefined : "%",
    detail: change?.text,
    tone,
    spark: buckets.map((b) => bucketRate(b, outcome)),
  };
}

/** The four numbers at the top of the Overview, from one DeliveryStats. */
export function metrics(stats: DeliveryStats): MetricModel[] {
  const { totals, previous } = stats;
  const buckets = totals.sent === 0 ? [] : stats.buckets;
  return [
    {
      id: "sent",
      label: "Sent",
      value: formatCount(totals.sent),
      detail: countChange(totals.sent, previous.sent),
      spark: buckets.map((b) => b.sent),
    },
    rateMetric("delivered", "Delivered", totals, previous, buckets, "up"),
    {
      ...rateMetric("deferred", "Deferred", totals, previous, buckets, "down"),
      detail:
        totals.deferred === 0
          ? undefined
          : `${formatCount(totals.deferred)} ${totals.deferred === 1 ? "deferral" : "deferrals"}`,
      tone: undefined,
    },
    rateMetric("returned", "Returned", totals, previous, buckets, "down"),
  ];
}

const pad = (n: number) => String(n).padStart(2, "0");

/** The axis label of a bucket, in UTC: the time for 1h and 24h, the day and time for 7d. Unique within a window. */
export function bucketLabel(start: string, window: StatsWindow) {
  const date = new Date(start);
  const time = `${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())}`;
  if (window === "7d") return `${pad(date.getUTCMonth() + 1)}-${pad(date.getUTCDate())} ${time}`;
  return time;
}

/** The head of a bucket's tooltip, in UTC: "Nov 30, 14:00". */
export function bucketTitle(start: string) {
  const date = new Date(start);
  const day = date.toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
  return `${day}, ${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())}`;
}

/** Bars between axis labels, so the axis shows four to six of them. */
export const AXIS_EVERY: Record<StatsWindow, number> = { "1h": 2, "24h": 4, "7d": 4 };

export const replyCode = (r: { code: number; enhanced_code?: string }) =>
  r.enhanced_code ? `${r.code} ${r.enhanced_code}` : String(r.code);

export function replyCause(r: ReplyStats) {
  if (r.code < 400) return "Accepted";
  return REPLY_CATEGORY_LABEL[r.category ?? "unknown"];
}

/** "3m", "2h 05m", "1d 4h": how long the oldest queued message has waited. */
export function formatAge(seconds: number) {
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ${pad(minutes % 60)}m`;
  return `${Math.floor(hours / 24)}d ${hours % 24}h`;
}

/** The line under a source: its kind and what share of its mail was delivered and returned. */
export function sourceLine(s: SourceStats): string {
  const kind = SOURCE_TYPE_LABEL[s.source.type];
  if (s.sent === 0) return kind;
  return `${kind}, ${formatRate(rate(s.delivered, s.sent))}% delivered, ${formatRate(rate(s.returned, s.sent))}% returned`;
}

/** "A", "A and B", "A, B and C". */
function names(list: string[]) {
  if (list.length <= 1) return list.join("");
  return `${list.slice(0, -1).join(", ")} and ${list.at(-1)}`;
}

export interface MailStatus {
  status: StatusKind;
  title: string;
  detail: string;
}

/**
 * The sentence at the top of the overview: whether mail leaves, except to the providers that
 * defer it or are paused, and what waits in the queue.
 */
export function mailStatus(findings: Finding[], queue: QueueSnapshot): MailStatus {
  const deferring = findings.filter((f) => f.subject.type === "provider");
  const named = new Set(deferring.map((f) => f.subject.id));
  const paused = queue.providers
    .filter((row) => row.paused_at && !named.has(row.provider.id))
    .map((row) => row.provider.label);
  const detail =
    queue.total === 0
      ? "Nothing is waiting."
      : `${formatCount(queue.total)} ${queue.total === 1 ? "message waits" : "messages wait"}, the oldest for ${formatAge(queue.oldest_seconds)}.`;
  if (deferring.length === 0 && paused.length === 0) {
    return queue.total === 0
      ? { status: "ok", title: "All clear.", detail: "Mail leaves as it arrives." }
      : { status: "ok", title: "Mail is leaving.", detail };
  }
  const except = deferring.length
    ? `, except to ${names(deferring.map((f) => f.subject.name))}`
    : "";
  const hold = paused.length
    ? `; ${names(paused)} ${paused.length === 1 ? "is" : "are"} paused`
    : "";
  return {
    status: deferring.some((f) => f.severity === "fail") ? "fail" : "warn",
    title: `Mail is leaving${except}${hold}.`,
    detail,
  };
}
