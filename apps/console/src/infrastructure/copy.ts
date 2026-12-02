import type { ReplyCategory, SourceType, StatsWindow } from "../api/index.ts";
import { ApiError } from "../api/index.ts";

export const WINDOW_LABEL: Record<StatsWindow, string> = {
  "1h": "Last hour",
  "24h": "Last 24 hours",
  "7d": "Last 7 days",
};

export const BUCKET_LABEL: Record<StatsWindow, string> = {
  "1h": "5 minutes",
  "24h": "hour",
  "7d": "6 hours",
};

export const SOURCE_TYPE_LABEL: Record<SourceType, string> = {
  api_key: "API key",
  smtp_credential: "SMTP credential",
  journey: "Journey",
  newsletter: "Newsletter",
  test: "Send test",
  account: "Account email",
};

/** Journeys and newsletters are named by people, so their names stay in sans. */
export const namedByPeople = (type: SourceType) => type === "journey" || type === "newsletter";

export const REPLY_CATEGORY_LABEL: Record<ReplyCategory, string> = {
  recipient_unknown: "Mailbox does not exist",
  domain_unknown: "Domain does not exist",
  mailbox_disabled: "Mailbox disabled",
  mailbox_full: "Mailbox full",
  message_too_large: "Message too large",
  routing: "No route to the receiver",
  expired: "Queue lifetime ran out",
  server: "Receiving server error",
  protocol: "Protocol error",
  content: "Content rejected",
  policy: "Receiver policy",
  owner_changed: "Mailbox owner changed",
  sender_authentication: "Sender authentication failed",
  sender_address: "Sender address rejected",
  transport_security: "Transport security required",
  rate_limited: "Rate limited by receiver",
  unknown: "Cause not stated",
};

export const LISTENER_LABEL = {
  smtp: "SMTP",
  submission: "Submission",
  submissions: "Submissions",
} as const;

/** The description of a page that did not load: nothing changed, what the API answered, and why. */
export const failure = (error: unknown) =>
  `Nothing was changed. ${error instanceof ApiError ? `The API answered ${error.status}: ` : ""}${error instanceof Error ? error.message : ""}`;
