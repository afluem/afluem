import { ApiError } from "../errors.ts";
import type {
  MetricDimension,
  MetricName,
  ReportCatalog,
  ReportDataset,
  ReportQuery,
  ReportResult,
  ReportRow,
  ReportValues,
  SavedReport,
  SavedReportInput,
  SavedReportList,
  SavedReportUpdate,
} from "../types.ts";
import { type Filters, type Log, select } from "./engine.ts";
import { keyOf, measure } from "./stats.ts";
import { iso, uuidOf } from "./wire.ts";

/** The server's catalog, as GET /v1/reports/catalog answers it. */
export const CATALOG: ReportCatalog = {
  data: [
    {
      name: "deliveries",
      label: "Deliveries",
      description:
        "Delivery events of every message, counted at the time each happened: acceptances, deliveries, deferrals, returns and complaints, with latency, attempts and TLS.",
      granularities: ["5m", "hour", "day", "week", "month"],
      dimensions: [
        {
          name: "mailbox",
          label: "Mailbox",
          description: "Mailbox of the recipient, such as gmail; other for every domain not known.",
        },
        {
          name: "sending_domain",
          label: "Sending domain",
          description: "Domain the message was sent from.",
        },
        {
          name: "source",
          label: "Source",
          description:
            "API key, test send or account email that handed the message in; empty for mail Afluem did not queue.",
        },
        {
          name: "ip_pool",
          label: "IP pool",
          description: "IP pool the message was sent from; empty for mail Afluem did not queue.",
        },
      ],
      metrics: [
        {
          name: "sent",
          label: "Sent",
          description: "Messages accepted for delivery.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "delivered",
          label: "Delivered",
          description: "Deliveries.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "deferred",
          label: "Deferred",
          description: "Deferrals.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "returned",
          label: "Returned",
          description: "Messages returned: bounced or rejected.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "delivered_rate",
          label: "Delivered rate",
          description: "Deliveries divided by sent in the same range.",
          unit: "ratio",
          group: "Rates",
          better: "higher",
        },
        {
          name: "deferred_rate",
          label: "Deferred rate",
          description: "Deferrals divided by sent in the same range.",
          unit: "ratio",
          group: "Rates",
          better: "lower",
        },
        {
          name: "returned_rate",
          label: "Returned rate",
          description: "Returns divided by sent in the same range.",
          unit: "ratio",
          group: "Rates",
          better: "lower",
        },
        {
          name: "delivered_first_attempt",
          label: "Delivered on first attempt",
          description: "Deliveries at the first attempt, among those whose attempt is known.",
          unit: "count",
          group: "Attempts",
        },
        {
          name: "first_attempt_rate",
          label: "First attempt rate",
          description:
            "Deliveries at the first attempt divided by the deliveries whose attempt is known.",
          unit: "ratio",
          group: "Rates",
          better: "higher",
        },
        {
          name: "delivered_tls",
          label: "Delivered over TLS",
          description: "Deliveries over TLS, among those whose attempt is known.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "tls_rate",
          label: "TLS rate",
          description: "Deliveries over TLS divided by the deliveries whose attempt is known.",
          unit: "ratio",
          group: "Rates",
          better: "higher",
        },
        {
          name: "latency_p50",
          label: "Time to deliver, p50",
          description: "Median time from acceptance to delivery.",
          unit: "seconds",
          group: "Time to deliver",
          better: "lower",
        },
        {
          name: "latency_p95",
          label: "Time to deliver, p95",
          description: "95th percentile of the time from acceptance to delivery.",
          unit: "seconds",
          group: "Time to deliver",
          better: "lower",
        },
        {
          name: "deferral_attempts",
          label: "Deferral attempts",
          description: "Attempts answered with a 4xx reply.",
          unit: "count",
          group: "Attempts",
          better: "lower",
        },
        {
          name: "returned_recipient",
          label: "Returned, recipient",
          description: "Returns caused by the recipient: unknown, disabled or full.",
          unit: "count",
          group: "Returned by cause",
          better: "lower",
        },
        {
          name: "returned_policy",
          label: "Returned, policy",
          description: "Returns caused by policy, authentication, security, rate or content.",
          unit: "count",
          group: "Returned by cause",
          better: "lower",
        },
        {
          name: "returned_expired",
          label: "Returned, expired",
          description: "Returns after the queue lifetime ran out.",
          unit: "count",
          group: "Returned by cause",
          better: "lower",
        },
        {
          name: "suppressions_added",
          label: "Suppressions added",
          description: "Recipients the returns and complaints added to the suppression list.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "attempts_1",
          label: "Delivered in 1 attempt",
          description: "Deliveries at the first attempt.",
          unit: "count",
          group: "Attempts",
        },
        {
          name: "attempts_2",
          label: "Delivered in 2 attempts",
          description: "Deliveries at the second attempt.",
          unit: "count",
          group: "Attempts",
        },
        {
          name: "attempts_3_5",
          label: "Delivered in 3 to 5 attempts",
          description: "Deliveries at the third to fifth attempt.",
          unit: "count",
          group: "Attempts",
        },
        {
          name: "attempts_6_plus",
          label: "Delivered in 6 or more attempts",
          description: "Deliveries at the sixth attempt or later.",
          unit: "count",
          group: "Attempts",
          better: "lower",
        },
        {
          name: "latency_under_1s",
          label: "Delivered under 1 s",
          description: "Deliveries within 1 second of acceptance.",
          unit: "count",
          group: "Time to deliver",
        },
        {
          name: "latency_1s_5s",
          label: "Delivered in 1 to 5 s",
          description: "Deliveries between 1 and 5 seconds after acceptance.",
          unit: "count",
          group: "Time to deliver",
        },
        {
          name: "latency_5s_30s",
          label: "Delivered in 5 to 30 s",
          description: "Deliveries between 5 and 30 seconds after acceptance.",
          unit: "count",
          group: "Time to deliver",
        },
        {
          name: "latency_30s_5m",
          label: "Delivered in 30 s to 5 m",
          description: "Deliveries between 30 seconds and 5 minutes after acceptance.",
          unit: "count",
          group: "Time to deliver",
        },
        {
          name: "latency_over_5m",
          label: "Delivered after 5 m",
          description: "Deliveries more than 5 minutes after acceptance.",
          unit: "count",
          group: "Time to deliver",
          better: "lower",
        },
        {
          name: "sending_domains",
          label: "Sending domains",
          description: "Sending domains that sent.",
          unit: "count",
          group: "Volume",
        },
      ],
    },
    {
      name: "replies",
      label: "Replies",
      description:
        "Replies receiving servers gave to delivery attempts, one per attempt, counted at the time each came, by code, enhanced code and the category Afluem sorted it into.",
      granularities: ["5m", "hour", "day", "week", "month"],
      dimensions: [
        {
          name: "mailbox",
          label: "Mailbox",
          description: "Mailbox of the recipient, such as gmail; other for every domain not known.",
        },
        {
          name: "sending_domain",
          label: "Sending domain",
          description: "Domain the message was sent from.",
        },
        {
          name: "code",
          label: "Code",
          description: "SMTP reply code, such as 421; a filter also takes a class, such as 4xx.",
        },
        {
          name: "enhanced",
          label: "Enhanced code",
          description: "Enhanced status code, such as 4.7.0; empty when the server sent none.",
        },
        {
          name: "category",
          label: "Category",
          description:
            "Category of the reply, such as rate_limited or recipient; empty for a success.",
        },
      ],
      metrics: [
        {
          name: "attempts",
          label: "Attempts",
          description: "Attempts answered with the reply.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "deferred_first",
          label: "Returned after a deferral",
          description: "Returns whose message was deferred earlier with the same category.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
      ],
    },
    {
      name: "ips",
      label: "IP addresses",
      description:
        "What each delivery attempt from a sending address ended in, by hour, mailbox and address. An address counts in the pool it is in now.",
      granularities: ["hour", "day", "week", "month"],
      dimensions: [
        {
          name: "ip",
          label: "IP address",
          description: "Public sending address.",
        },
        {
          name: "mailbox",
          label: "Mailbox",
          description: "Mailbox of the recipient, such as gmail; other for every domain not known.",
        },
        {
          name: "ip_pool",
          label: "IP pool",
          description: "IP pool the address is in now.",
        },
      ],
      metrics: [
        {
          name: "attempts",
          label: "Attempts",
          description: "Delivery attempts from the address.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "delivered",
          label: "Delivered",
          description: "Attempts that delivered.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "deferred",
          label: "Deferred",
          description: "Attempts deferred.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "returned",
          label: "Returned",
          description: "Attempts that returned the message.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "delivered_rate",
          label: "Delivered rate",
          description: "Deliveries divided by attempts.",
          unit: "ratio",
          group: "Rates",
          better: "higher",
        },
        {
          name: "deferred_rate",
          label: "Deferred rate",
          description: "Deferrals divided by attempts.",
          unit: "ratio",
          group: "Rates",
          better: "lower",
        },
        {
          name: "returned_rate",
          label: "Returned rate",
          description: "Returns divided by attempts.",
          unit: "ratio",
          group: "Rates",
          better: "lower",
        },
      ],
    },
    {
      name: "dmarc",
      label: "DMARC reports",
      description:
        "DMARC aggregate reports that receiving servers sent about mail from the instance's domains, by the source address that sent it and what DKIM, SPF and the policy decided. A report counts at the last second it covers, so a daily report counts on its day.",
      granularities: ["day", "week", "month"],
      dimensions: [
        {
          name: "sending_domain",
          label: "Sending domain",
          description: "Domain of the published DMARC policy.",
        },
        {
          name: "reporter",
          label: "Reporter",
          description: "Organization that sent the report, such as google.com.",
        },
        {
          name: "source_ip",
          label: "Source address",
          description: "Address the reported mail came from; the instance's or another sender's.",
        },
        {
          name: "disposition",
          label: "Disposition",
          description: "What the receiver did under the policy: none, quarantine or reject.",
        },
        {
          name: "dkim",
          label: "DKIM",
          description: "DKIM result after alignment: pass or fail.",
        },
        {
          name: "spf",
          label: "SPF",
          description: "SPF result after alignment: pass or fail.",
        },
      ],
      metrics: [
        {
          name: "messages",
          label: "Messages",
          description: "Messages the reports counted.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "passed",
          label: "Passed",
          description: "Messages that passed DMARC: aligned DKIM or SPF passed.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "passed_rate",
          label: "Pass rate",
          description: "Messages that passed divided by messages.",
          unit: "ratio",
          group: "Rates",
          better: "higher",
        },
        {
          name: "dkim_passed",
          label: "DKIM passed",
          description: "Messages whose aligned DKIM passed.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "spf_passed",
          label: "SPF passed",
          description: "Messages whose aligned SPF passed.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "quarantined",
          label: "Quarantined",
          description: "Messages the receiver quarantined.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "rejected",
          label: "Rejected",
          description: "Messages the receiver rejected.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
      ],
    },
    {
      name: "tls_reports",
      label: "TLS reports",
      description:
        "SMTP TLS reports (RFC 8460) that sending servers sent about their connections to the instance's MX, by policy. A report counts at the last second it covers, so a daily report counts on its day.",
      granularities: ["day", "week", "month"],
      dimensions: [
        {
          name: "reporter",
          label: "Reporter",
          description: "Organization that sent the report.",
        },
        {
          name: "policy_domain",
          label: "Policy domain",
          description: "Domain whose policy the sessions were checked against.",
        },
        {
          name: "policy_type",
          label: "Policy type",
          description: "Policy type: sts, tlsa or no-policy-found.",
        },
      ],
      metrics: [
        {
          name: "sessions",
          label: "Sessions",
          description: "TLS sessions the reports counted.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "successful",
          label: "Successful",
          description: "Sessions that negotiated TLS under the policy.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "failed",
          label: "Failed",
          description: "Sessions that failed.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "failed_rate",
          label: "Failure rate",
          description: "Failed sessions divided by sessions.",
          unit: "ratio",
          group: "Rates",
          better: "lower",
        },
      ],
    },
    {
      name: "requests",
      label: "Requests",
      description:
        "Requests the instance answered, from the request log, counted every 5 minutes: /v1 with an API key or a console session, MCP tool calls and SMTP submissions. The counters stay AFLUEM_REPORTS_RETENTION, longer than the log itself.",
      granularities: ["5m", "hour", "day", "week", "month"],
      dimensions: [
        {
          name: "request_source",
          label: "Request source",
          description: "Where the request came from: api_key, console, mcp or smtp.",
        },
        {
          name: "operation",
          label: "Operation",
          description: "API operation, MCP tool or SMTP command, such as sendEmail.",
        },
        {
          name: "status",
          label: "Status",
          description:
            "HTTP status or SMTP reply code, such as 429; a filter also takes a class, such as 4xx.",
        },
        {
          name: "actor",
          label: "Actor",
          description:
            "API key, user or MCP client that made the request; empty when it did not authenticate.",
        },
      ],
      metrics: [
        {
          name: "requests",
          label: "Requests",
          description: "Requests answered.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "succeeded",
          label: "Succeeded",
          description: "Requests answered with a 2xx or 3xx status, or an SMTP 2xx or 3xx reply.",
          unit: "count",
          group: "Volume",
        },
        {
          name: "client_errors",
          label: "Client errors",
          description: "Requests refused with a 4xx status or reply.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "server_errors",
          label: "Server errors",
          description: "Requests that failed with a 5xx status or reply.",
          unit: "count",
          group: "Volume",
          better: "lower",
        },
        {
          name: "success_rate",
          label: "Success rate",
          description: "Succeeded divided by requests.",
          unit: "ratio",
          group: "Rates",
          better: "higher",
        },
        {
          name: "duration_avg",
          label: "Average duration",
          description: "Mean time from the request to the answer.",
          unit: "seconds",
          group: "Duration",
          better: "lower",
        },
      ],
    },
    {
      name: "engagement",
      label: "Opens and clicks",
      description:
        "Opens and clicks of the mail of domains with tracking on, counted at the hour each happened. Opens and clicks count every one; a machine's (Apple Mail Privacy Protection, a link scanner, a prefetch) also counts apart, and unique counts the messages a person opened or clicked for the first time.",
      granularities: ["hour", "day", "week", "month"],
      dimensions: [
        {
          name: "sending_domain",
          label: "Sending domain",
          description: "Domain the message was sent from.",
        },
        { name: "source", label: "Source", description: "API key that handed the message in." },
      ],
      metrics: [
        {
          name: "opens",
          label: "Opens",
          description: "Loads of the open pixel, machine ones included.",
          unit: "count",
          group: "Engagement",
        },
        {
          name: "unique_opens",
          label: "Unique opens",
          description: "Messages a person opened for the first time.",
          unit: "count",
          group: "Engagement",
          better: "higher",
        },
        {
          name: "machine_opens",
          label: "Machine opens",
          description: "Opens by Apple Mail Privacy Protection, a scanner or a prefetch.",
          unit: "count",
          group: "Engagement",
        },
        {
          name: "clicks",
          label: "Clicks",
          description: "Clicks on tracked links, machine ones included.",
          unit: "count",
          group: "Engagement",
        },
        {
          name: "unique_clicks",
          label: "Unique clicks",
          description: "Messages a person clicked a link of for the first time.",
          unit: "count",
          group: "Engagement",
          better: "higher",
        },
        {
          name: "machine_clicks",
          label: "Machine clicks",
          description: "Clicks by a link scanner or a prefetch.",
          unit: "count",
          group: "Engagement",
          better: "lower",
        },
        {
          name: "click_to_open_rate",
          label: "Click-to-open rate",
          description: "Unique clicks divided by unique opens.",
          unit: "ratio",
          group: "Rates",
          better: "higher",
        },
      ],
    },
  ],
};

const HOUR = 3600;
const DAY = 24 * HOUR;

const WINDOWS: Record<NonNullable<ReportQuery["window"]>, number> = {
  "1h": HOUR,
  "24h": DAY,
  "7d": 7 * DAY,
  "30d": 30 * DAY,
  "90d": 90 * DAY,
  "365d": 365 * DAY,
};

const SLOTS: Record<NonNullable<ReportQuery["granularity"]>, number> = {
  "5m": 300,
  hour: HOUR,
  day: DAY,
  week: 7 * DAY,
  month: 30 * DAY,
};

/** The coarsest slot each dataset counts by. */
const MIN_SLOT: Record<string, number> = {
  ips: HOUR,
  dmarc: DAY,
  tls_reports: DAY,
  engagement: HOUR,
};

type Value = { key: string; label: string };

const VALUES: Record<string, Value[]> = {
  mailbox: [
    { key: "gmail", label: "Gmail" },
    { key: "outlook", label: "Outlook.com" },
    { key: "yahoo", label: "Yahoo" },
    { key: "icloud", label: "Apple iCloud" },
    { key: "proton", label: "Proton" },
    { key: "other", label: "Other" },
  ],
  sending_domain: [
    { key: "example.com", label: "example.com" },
    { key: "news.example.com", label: "news.example.com" },
  ],
  source: [
    { key: "00000001-0000-7000-8000-0000000000a1", label: "prod-billing" },
    { key: "00000002-0000-7000-8000-0000000000a1", label: "prod-auth" },
  ],
  ip_pool: [
    { key: "default", label: "default" },
    { key: "marketing", label: "marketing" },
  ],
  code: [
    { key: "421", label: "421" },
    { key: "450", label: "450" },
    { key: "550", label: "550" },
  ],
  enhanced: [
    { key: "4.7.0", label: "4.7.0" },
    { key: "5.1.1", label: "5.1.1" },
  ],
  category: [
    { key: "rate_limited", label: "rate_limited" },
    { key: "unknown_user", label: "unknown_user" },
  ],
  ip: [
    { key: "198.51.100.24", label: "198.51.100.24" },
    { key: "198.51.100.25", label: "198.51.100.25" },
  ],
  reporter: [
    { key: "google.com", label: "google.com" },
    { key: "microsoft.com", label: "microsoft.com" },
  ],
  source_ip: [
    { key: "198.51.100.24", label: "198.51.100.24" },
    { key: "203.0.113.9", label: "203.0.113.9" },
  ],
  disposition: [
    { key: "none", label: "none" },
    { key: "quarantine", label: "quarantine" },
  ],
  dkim: [
    { key: "pass", label: "pass" },
    { key: "fail", label: "fail" },
  ],
  spf: [
    { key: "pass", label: "pass" },
    { key: "fail", label: "fail" },
  ],
  policy_domain: [
    { key: "mail.example.com", label: "mail.example.com" },
    { key: "bounce.example.com", label: "bounce.example.com" },
  ],
  policy_type: [
    { key: "sts", label: "sts" },
    { key: "no-policy-found", label: "no-policy-found" },
  ],
  request_source: [
    { key: "api_key", label: "api_key" },
    { key: "smtp", label: "smtp" },
    { key: "console", label: "console" },
    { key: "mcp", label: "mcp" },
  ],
  operation: [
    { key: "sendEmail", label: "sendEmail" },
    { key: "DATA", label: "DATA" },
    { key: "list_domains", label: "list_domains" },
  ],
  status: [
    { key: "202", label: "202" },
    { key: "429", label: "429" },
    { key: "535", label: "535" },
  ],
  actor: [
    { key: "00000001-0000-7000-8000-0000000000a1", label: "prod-billing" },
    { key: "cli_7Kq2mXo9TbR4vWc1nZy8aD", label: "Claude Code" },
    { key: "00000001-0000-7000-8000-0000000000e1", label: "ana@example.com" },
  ],
};

function hash(text: string) {
  let h = 2166136261;
  for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 16777619);
  return (h >>> 0) / 4294967296;
}

function datasetOf(name: string): ReportDataset {
  const ds = CATALOG.data.find((d) => d.name === name);
  if (!ds) {
    throw new ApiError(400, `dataset must be one of ${CATALOG.data.map((d) => d.name).join(", ")}`);
  }
  return ds;
}

/** The server's checks of a definition, without reading counters. */
export function checkDefinition(q: ReportQuery) {
  const ds = datasetOf(q.dataset);
  if (q.metrics.length === 0) throw new ApiError(400, "metrics must name at least one metric");
  for (const m of q.metrics) {
    if (!ds.metrics.some((f) => f.name === m)) {
      throw new ApiError(400, `metric ${m} is not in dataset ${ds.name}`);
    }
  }
  const dims = q.dimensions ?? [];
  if (dims.length > 2) throw new ApiError(400, "a report splits by at most two dimensions");
  for (const d of dims) {
    if (!ds.dimensions.some((f) => f.name === d)) {
      throw new ApiError(400, `dimension ${d} is not in dataset ${ds.name}`);
    }
  }
  const min = MIN_SLOT[ds.name] ?? 300;
  if (q.granularity && SLOTS[q.granularity] < min) {
    throw new ApiError(
      400,
      `dataset ${ds.name} counts by ${min === DAY ? "day" : "hour"}; use ${min === DAY ? "day" : "hour"} or a coarser granularity`,
    );
  }
  if (!q.window && !(q.start && q.end))
    throw new ApiError(400, "a report needs a window, or a start and an end");
  return ds;
}

function values(ds: ReportDataset, metrics: string[], seed: string, scale: number): ReportValues {
  const out: ReportValues = {};
  for (const m of metrics) {
    const unit = ds.metrics.find((f) => f.name === m)?.unit ?? "count";
    const r = hash(`${seed}/${m}`);
    out[m] =
      unit === "ratio"
        ? Math.round((0.8 + r * 0.19) * 1000) / 1000
        : unit === "seconds"
          ? Math.round((1 + r * 29) * 10) / 10
          : Math.round(scale * (0.2 + r));
  }
  return out;
}

function sum(ds: ReportDataset, metrics: string[], rows: ReportValues[]): ReportValues {
  const out: ReportValues = {};
  for (const m of metrics) {
    const unit = ds.metrics.find((f) => f.name === m)?.unit ?? "count";
    const all = rows.map((r) => r[m] ?? 0);
    const total = all.reduce((a, b) => a + b, 0);
    out[m] =
      unit === "count" ? total : all.length ? Math.round((total / all.length) * 1000) / 1000 : null;
  }
  return out;
}

function combos(dims: string[]): Record<string, Value>[] {
  let out: Record<string, Value>[] = [{}];
  for (const d of dims) {
    out = out.flatMap((c) => (VALUES[d] ?? []).map((v) => ({ ...c, [d]: v })));
  }
  return out;
}

/**
 * Runs deliveries over the messages of the log, as the metric pages count them;
 * the log holds 14 days, so a longer window counts those.
 */
function deliveriesReport(
  log: Log,
  q: ReportQuery,
  start: number,
  end: number,
  slots: number[],
  slot: number,
): ReportResult {
  const metrics = q.metrics as MetricName[];
  const dims = (q.dimensions ?? []) as MetricDimension[];
  const span = end - start;
  const compare = q.compare === "previous_period";
  const filters: Filters = {};
  for (const d of ["mailbox", "sending_domain", "source", "ip_pool"] as const) {
    const keep = q.filters?.[d];
    if (keep?.length) filters[d] = keep;
  }
  const limit = q.limit ?? 100;
  const by = (q.sort?.metric ?? metrics[0] ?? "sent") as MetricName;
  const asc = q.sort?.order === "asc";
  const rows: ReportRow[] = [];
  for (const at of slots) {
    const lo = Math.max(at, start);
    const hi = Math.min(at + slot, end);
    const now = select(log, lo, hi, filters);
    const before = compare ? select(log, lo - span, hi - span, filters) : [];
    const groups = new Map<
      string,
      { key: Record<string, Value>; now: number[]; before: number[] }
    >();
    const into = (i: number, side: "now" | "before") => {
      const key: Record<string, Value> = {};
      for (const d of dims) {
        const k = keyOf(log, i, d);
        key[d] = { key: k.id, label: k.label };
      }
      const id = dims.map((d) => key[d]?.key).join("/");
      const g = groups.get(id) ?? { key, now: [], before: [] };
      g[side].push(i);
      groups.set(id, g);
    };
    for (const i of now) into(i, "now");
    for (const i of before) into(i, "before");
    const scored = [...groups.values()]
      .filter((g) => g.now.length > 0)
      .map((g) => ({ g, v: measure(log, g.now, metrics) }))
      .sort((a, b) => ((a.v[by] ?? 0) - (b.v[by] ?? 0)) * (asc ? 1 : -1));
    const time = q.granularity ? { time: iso(at) } : {};
    for (const { g, v } of scored.slice(0, limit)) {
      rows.push({
        ...time,
        dimensions: g.key,
        other: false,
        values: v,
        ...(compare ? { previous: measure(log, g.before, metrics) } : {}),
      });
    }
    const rest = scored.slice(limit);
    if (rest.length > 0) {
      rows.push({
        ...time,
        dimensions: {},
        other: true,
        values: measure(
          log,
          rest.flatMap((s) => s.g.now),
          metrics,
        ),
        ...(compare
          ? {
              previous: measure(
                log,
                rest.flatMap((s) => s.g.before),
                metrics,
              ),
            }
          : {}),
      });
    }
  }
  const all = select(log, start, end, filters);
  return {
    start: iso(start),
    end: iso(end),
    ...(q.granularity ? { granularity: q.granularity } : {}),
    totals: measure(log, all, metrics),
    ...(compare
      ? { previous_totals: measure(log, select(log, start - span, end - span, filters), metrics) }
      : {}),
    rows,
  };
}

/**
 * Runs q: deliveries over the log, as the metric pages count them; the other
 * datasets on generated counters, the same definition answering the same numbers.
 */
export function queryReport(q: ReportQuery, now: number, fresh: boolean, log?: Log): ReportResult {
  const ds = checkDefinition(q);
  const span = q.window
    ? WINDOWS[q.window]
    : (Date.parse(q.end ?? "") - Date.parse(q.start ?? "")) / 1000;
  const end = q.window ? now - (now % 300) : Date.parse(q.end ?? "") / 1000;
  const start = end - span;
  const slot = q.granularity ? SLOTS[q.granularity] : span;
  const slots: number[] = [];
  if (!q.granularity) slots.push(start);
  for (let t = start - (start % slot); q.granularity && t < end && slots.length < 400; t += slot) {
    slots.push(t);
  }
  const compare = q.compare === "previous_period";
  const dims = q.dimensions ?? [];
  const limit = q.limit ?? 100;
  const scale = (slot / HOUR) * 40;
  if (ds.name === "deliveries" && log) return deliveriesReport(log, q, start, end, slots, slot);
  const rows: ReportRow[] = [];
  const kept: ReportValues[] = [];
  for (const at of fresh ? [] : slots) {
    const all = combos(dims).filter((c) =>
      dims.every((d) => {
        const keep = q.filters?.[d];
        return !keep || keep.length === 0 || keep.includes(c[d]?.key ?? "");
      }),
    );
    const scored = all.map((c) => {
      const seed = `${ds.name}/${dims.map((d) => c[d]?.key).join("/")}/${at}`;
      return {
        c,
        v: values(ds, q.metrics, seed, scale),
        p: values(ds, q.metrics, `${seed}/previous`, scale),
      };
    });
    const by = q.sort?.metric ?? q.metrics[0] ?? "";
    const asc = q.sort?.order === "asc";
    scored.sort((a, b) => ((a.v[by] ?? 0) - (b.v[by] ?? 0)) * (asc ? 1 : -1));
    const top = scored.slice(0, limit);
    const rest = scored.slice(limit);
    for (const s of top) {
      kept.push(s.v);
      rows.push({
        ...(q.granularity ? { time: iso(at) } : {}),
        dimensions: Object.fromEntries(dims.map((d) => [d, s.c[d] ?? { key: "", label: "none" }])),
        other: false,
        values: s.v,
        ...(compare ? { previous: s.p } : {}),
      });
    }
    if (rest.length > 0) {
      const v = sum(
        ds,
        q.metrics,
        rest.map((s) => s.v),
      );
      kept.push(v);
      rows.push({
        ...(q.granularity ? { time: iso(at) } : {}),
        dimensions: {},
        other: true,
        values: v,
        ...(compare
          ? {
              previous: sum(
                ds,
                q.metrics,
                rest.map((s) => s.p),
              ),
            }
          : {}),
      });
    }
  }
  const totals = fresh
    ? Object.fromEntries(q.metrics.map((m) => [m, null]))
    : sum(ds, q.metrics, kept);
  return {
    start: iso(start),
    end: iso(end),
    ...(q.granularity ? { granularity: q.granularity } : {}),
    totals,
    ...(compare
      ? {
          previous_totals: sum(
            ds,
            q.metrics,
            rows.map((r) => r.previous ?? {}),
          ),
        }
      : {}),
    rows,
  };
}

const BUILTIN_REPORTS: Omit<SavedReport, "shared" | "builtin" | "editable">[] = [
  {
    id: "00000000-0000-7000-8000-000000000001",
    name: "Deliveries by mailbox",
    description: "What each mailbox did with the mail of the last 7 days, against the 7 before.",
    definition: {
      dataset: "deliveries",
      metrics: ["sent", "delivered_rate", "deferred_rate", "returned_rate", "latency_p95"],
      dimensions: ["mailbox"],
      window: "7d",
      compare: "previous_period",
    },
  },
  {
    id: "00000000-0000-7000-8000-000000000002",
    name: "Returned by cause",
    description: "Returns of the last 30 days by day, split by recipient, policy and expiry.",
    definition: {
      dataset: "deliveries",
      metrics: [
        "returned",
        "returned_recipient",
        "returned_policy",
        "returned_expired",
        "returned_rate",
      ],
      granularity: "day",
      window: "30d",
    },
  },
  {
    id: "00000000-0000-7000-8000-000000000003",
    name: "Deferrals by reply code",
    description: "The 4xx replies of the last 7 days by code and mailbox.",
    definition: {
      dataset: "replies",
      metrics: ["attempts"],
      dimensions: ["code", "mailbox"],
      window: "7d",
      filters: { code: ["4xx"] },
      limit: 20,
    },
  },
  {
    id: "00000000-0000-7000-8000-000000000004",
    name: "TLS by mailbox",
    description: "The share of deliveries over TLS of the last 30 days by mailbox.",
    definition: {
      dataset: "deliveries",
      metrics: ["tls_rate", "delivered_tls"],
      dimensions: ["mailbox"],
      window: "30d",
    },
  },
  {
    id: "00000000-0000-7000-8000-000000000005",
    name: "DMARC pass rate by source",
    description:
      "The addresses that sent mail as the instance's domains in the last 30 days, the least passing first.",
    definition: {
      dataset: "dmarc",
      metrics: ["passed_rate", "messages"],
      dimensions: ["source_ip"],
      window: "30d",
      sort: { metric: "passed_rate", order: "asc" },
    },
  },
];

const BUILTINS: SavedReport[] = BUILTIN_REPORTS.map((r) => ({
  ...r,
  shared: true,
  builtin: true,
  editable: false,
}));

let saved: SavedReport[] = [];
let next = 1;

/** Forgets the reports saved in this session of the mock. */
export function resetSavedReports(seed = true) {
  next = 1;
  saved = seed
    ? [
        {
          id: uuidOf(1, 0, "b"),
          name: "Gmail week",
          description: "Gmail's deliveries by day.",
          definition: {
            dataset: "deliveries",
            metrics: ["sent", "delivered_rate"],
            granularity: "day",
            window: "7d",
            filters: { mailbox: ["gmail"] },
          },
          shared: true,
          builtin: false,
          editable: true,
          author: "Ana Souza",
          created_at: "2026-11-20T12:00:00Z",
          updated_at: "2026-11-20T12:00:00Z",
        },
      ]
    : [];
}
resetSavedReports();

const byName = (a: SavedReport, b: SavedReport) =>
  a.name.toLowerCase().localeCompare(b.name.toLowerCase());

export function listReports(): SavedReportList {
  return { data: [...BUILTINS, ...[...saved].sort(byName)] };
}

export function getReport(id: string): SavedReport {
  const r = [...BUILTINS, ...saved].find((x) => x.id === id);
  if (!r) throw new ApiError(404, "no such report");
  return r;
}

function checkSaved(name: string, description: string, definition: ReportQuery) {
  if (name.trim() === "" || name.length > 100)
    throw new ApiError(400, "name must hold 1 to 100 characters");
  if (description.length > 500) throw new ApiError(400, "description holds at most 500 characters");
  checkDefinition(definition);
}

export function createReport(input: SavedReportInput, now: number): SavedReport {
  const description = input.description ?? "";
  checkSaved(input.name, description, input.definition);
  const r: SavedReport = {
    id: uuidOf(1, next++, "b"),
    name: input.name,
    description,
    definition: input.definition,
    shared: input.shared ?? false,
    builtin: false,
    editable: true,
    author: "Ana Souza",
    created_at: iso(now),
    updated_at: iso(now),
  };
  saved.push(r);
  return r;
}

export function updateReport(id: string, update: SavedReportUpdate, now: number): SavedReport {
  const current = getReport(id);
  if (current.builtin) throw new ApiError(409, "a built-in report does not change; save a copy");
  const r: SavedReport = {
    ...current,
    ...(update.name !== undefined ? { name: update.name } : {}),
    ...(update.description !== undefined ? { description: update.description } : {}),
    ...(update.definition !== undefined ? { definition: update.definition } : {}),
    ...(update.shared !== undefined ? { shared: update.shared } : {}),
    updated_at: iso(now),
  };
  checkSaved(r.name, r.description, r.definition);
  saved = saved.map((x) => (x.id === id ? r : x));
  return r;
}

export function deleteReport(id: string) {
  const current = getReport(id);
  if (current.builtin) throw new ApiError(409, "a built-in report does not change; save a copy");
  saved = saved.filter((x) => x.id !== id);
}
