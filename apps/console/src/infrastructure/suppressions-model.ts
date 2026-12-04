import type { SuppressionReason } from "../api/index.ts";
import { many } from "../search.ts";

export const SUPPRESSIONS_PATH = "/infrastructure/suppressions";

export const suppressionPath = (recipient: string) => `${SUPPRESSIONS_PATH}/${recipient}`;

export const REASONS: SuppressionReason[] = [
  "hard_bounce",
  "soft_bounce",
  "complaint",
  "unsubscribe",
  "manual",
];

export const REASON_WORD: Record<SuppressionReason, string> = {
  hard_bounce: "Hard bounce",
  soft_bounce: "Soft bounce",
  complaint: "Complaint",
  unsubscribe: "Unsubscribed",
  manual: "Added by hand",
};

export interface SuppressionsSearch {
  q?: string;
  reason?: SuppressionReason[];
  page?: number;
}

export function parseSuppressionsSearch(raw: Record<string, unknown>): SuppressionsSearch {
  const search: SuppressionsSearch = {};
  const q = typeof raw.q === "string" ? raw.q.trim() : "";
  if (q) search.q = q;
  const reason = many(raw.reason).filter((r): r is SuppressionReason =>
    REASONS.includes(r as SuppressionReason),
  );
  if (reason.length > 0) search.reason = [...new Set(reason)];
  const page = Number(raw.page);
  if (Number.isInteger(page) && page > 1) search.page = page;
  return search;
}

/** A change other than the page starts again from the first page, and empty values leave the URL. */
export function changeSuppressionsSearch(
  current: SuppressionsSearch,
  changes: Partial<SuppressionsSearch>,
) {
  const next: SuppressionsSearch = { ...current, ...changes };
  if (!("page" in changes)) delete next.page;
  if (!next.q) delete next.q;
  if (!next.reason?.length) delete next.reason;
  return next;
}

export const topicLabel = (topic: string) =>
  topic === "*" ? "All mail" : topic === "*marketing" ? "Marketing" : topic;

/** Enhanced status codes (RFC 3463, RFC 7505 for the null MX) a bounce names, in words. */
const DSN: Record<string, string> = {
  "5.1.1": "The mailbox does not exist.",
  "5.1.2": "The receiving domain does not exist.",
  "5.1.3": "The address is not valid.",
  "5.1.6": "The mailbox has moved and left no forwarding address.",
  "5.1.10": "The receiving domain accepts no mail (null MX).",
  "5.2.1": "The mailbox is disabled.",
  "5.2.2": "The mailbox is full.",
  "4.2.2": "The mailbox is full.",
  "5.4.1": "No answer from the receiving host.",
  "5.4.4": "The receiving host could not be found.",
  "5.7.1": "The receiving server refused the message under its policy.",
};

/** What the evidence of a record says, in a sentence, and the code it came from when it has one. */
export function evidenceText(evidence: string | undefined): { text: string; code?: string } {
  if (!evidence) return { text: "No evidence was recorded." };
  if (evidence.startsWith("dsn:")) {
    const code = evidence.slice(4);
    return { text: DSN[code] ?? `The receiving server answered ${code}.`, code };
  }
  if (evidence.startsWith("fbl:")) {
    const type = evidence.slice(4);
    return {
      text: "The recipient reported a message as spam.",
      code: type === "unknown" ? undefined : `${type} report`,
    };
  }
  if (evidence === "List-Unsubscribe-Post") {
    return { text: "The recipient used the one-click unsubscribe link.", code: evidence };
  }
  return { text: evidence };
}
