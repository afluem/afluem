import type { SuppressionReason } from "../api/index.ts";
import { many, stringifySearch } from "../search.ts";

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

export const suppressionsHref = (search: SuppressionsSearch) =>
  `${SUPPRESSIONS_PATH}${stringifySearch({ ...search })}`;
