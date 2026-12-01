import type { StatusKind } from "@afluem/react";
import type {
  Contact,
  ContactField,
  ContactImportSkip,
  ContactOutcome,
  ContactSource,
  ContactStatus,
  SuppressionReason,
} from "../api/index.ts";
import { REASONS } from "../infrastructure/suppressions-model.ts";
import { many, stringifySearch } from "../search.ts";
import { CONTACTS_PATH } from "./messaging-model.ts";

export const CONTACT_IMPORT_PATH = `${CONTACTS_PATH}/import`;

export const contactPath = (id: string) => `${CONTACTS_PATH}/${id}`;

export const contactImportPath = (id: string) => `${CONTACT_IMPORT_PATH}/${id}`;

export const CONTACT_STATUSES: ContactStatus[] = ["subscribed", "unsubscribed", "suppressed"];

export const STATUS_TAB: Record<ContactStatus, string> = {
  subscribed: "Subscribed",
  unsubscribed: "Unsubscribed",
  suppressed: "Suppressed",
};

export const SUPPRESSED_WORD: Record<SuppressionReason, string> = {
  hard_bounce: "Bounced",
  soft_bounce: "Bounced",
  complaint: "Complained",
  unsubscribe: "Unsubscribed",
  manual: "Suppressed",
};

export function contactStatus(c: Pick<Contact, "status" | "suppression_reason">): {
  kind: StatusKind;
  word: string;
  ban: boolean;
} {
  if (c.status === "subscribed") return { kind: "ok", word: "Subscribed", ban: false };
  if (c.status === "unsubscribed") return { kind: "unknown", word: "Unsubscribed", ban: true };
  const reason = c.suppression_reason ?? "manual";
  if (reason === "hard_bounce" || reason === "soft_bounce")
    return { kind: "fail", word: SUPPRESSED_WORD[reason], ban: false };
  if (reason === "complaint") return { kind: "warn", word: SUPPRESSED_WORD[reason], ban: false };
  return { kind: "unknown", word: SUPPRESSED_WORD[reason], ban: true };
}

export const OUTCOME: Record<ContactOutcome, { kind: StatusKind; word: string; ban: boolean }> = {
  delivered: { kind: "ok", word: "Delivered", ban: false },
  opened: { kind: "ok", word: "Opened", ban: false },
  clicked: { kind: "ok", word: "Clicked", ban: false },
  returned: { kind: "fail", word: "Returned", ban: false },
  complained: { kind: "warn", word: "Marked as spam", ban: false },
  unsubscribed: { kind: "unknown", word: "Unsubscribed", ban: true },
};

export function sourceLine(s: ContactSource) {
  if (s.type === "form") return s.name;
  if (s.type === "console") return `Added by ${s.name}`;
  if (s.type === "api") return `API key ${s.name}`;
  return `Import, ${s.name}`;
}

export const FIELD_LABEL: Record<ContactField, string> = {
  email: "Email",
  name: "Name",
  first_name: "First name",
  last_name: "Last name",
  custom: "Custom field",
  ignore: "Leave out",
};

export const CONTACT_FIELDS: ContactField[] = [
  "email",
  "name",
  "first_name",
  "last_name",
  "custom",
  "ignore",
];

export const SKIP_WORD: Record<ContactImportSkip["reason"], string> = {
  duplicate: "Duplicate address",
  invalid_address: "Invalid address",
  empty_address: "Empty address",
};

export interface ContactsSearch {
  q?: string;
  topic?: string;
  status?: ContactStatus;
  reason?: SuppressionReason[];
  page?: number;
}

export function parseContactsSearch(raw: Record<string, unknown>): ContactsSearch {
  const search: ContactsSearch = {};
  const q = typeof raw.q === "string" ? raw.q.trim() : "";
  if (q) search.q = q;
  const topic = typeof raw.topic === "string" ? raw.topic.trim() : "";
  if (topic) search.topic = topic;
  const status = CONTACT_STATUSES.find((s) => s === raw.status);
  if (status) search.status = status;
  const reason = many(raw.reason).filter((r): r is SuppressionReason =>
    REASONS.includes(r as SuppressionReason),
  );
  if (status === "suppressed" && reason.length > 0) search.reason = [...new Set(reason)];
  const page = Number(raw.page);
  if (Number.isInteger(page) && page > 1) search.page = page;
  return search;
}

export function changeContactsSearch(current: ContactsSearch, changes: Partial<ContactsSearch>) {
  const next: ContactsSearch = { ...current, ...changes };
  if (!("page" in changes)) delete next.page;
  if (!next.q) delete next.q;
  if (!next.topic) delete next.topic;
  if (!next.status) delete next.status;
  if (next.status !== "suppressed" || !next.reason?.length) delete next.reason;
  return next;
}

export const contactsHref = (search: ContactsSearch) =>
  `${CONTACTS_PATH}${stringifySearch({ ...search })}`;

export const day = (iso?: string) => (iso ? iso.slice(0, 10) : "-");
