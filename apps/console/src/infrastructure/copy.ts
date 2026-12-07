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
  test: "Send test",
  account: "Account email",
};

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
  sender_authentication: "Sender authentication failed",
  sender_address: "Sender address rejected",
  transport_security: "Transport security required",
  rate_limited: "Rate limited by receiver",
  unknown: "Cause not stated",
};

export const LISTENER_LABEL = {
  smtp: "SMTP",
  submission: "Submission",
} as const;

/** What the console says for a problem code more precise than its status. */
const CODE_TEXT: Record<string, string> = {
  admin_required: "Only an admin can do this.",
  origin_refused:
    "The instance refused a change sent from another address; open the console at the instance's own URL.",
  signup_closed: "Sign up is closed to this address, or the instance cannot send the code yet.",
  pool_not_found: "No IP pool has this name.",
  pool_name_taken: "Another IP pool already has this name; choose another.",
  pool_not_empty:
    "The pool still has addresses or mail waiting, or is the default pool; move its addresses first.",
  no_live_node:
    "No live delivery node owns an address of this pool; start a node with AFLUEM_MODES including delivery.",
  no_ready_address: "The pool has no address ready to send yet.",
  queue_paused: "This mailbox's queue is paused; resume it, then retry.",
  already_suppressed: "This address already has a record on this topic.",
  domain_exists: "This domain is already on the instance.",
  secret_key_missing: "The instance needs AFLUEM_SECRET_KEY set to do this.",
};

/** How long the API asked to wait, as a sentence. */
export const waitText = (seconds: number) => {
  if (seconds < 60) return `Try again in ${seconds} ${seconds === 1 ? "second" : "seconds"}.`;
  const minutes = Math.ceil(seconds / 60);
  return `Try again in ${minutes} ${minutes === 1 ? "minute" : "minutes"}.`;
};

/** What went wrong in the console's words: the meaning of a known code, else the API's detail, then how long to wait when the API asked. */
export const errorText = (error: unknown) => {
  if (!(error instanceof Error)) return "";
  const code = error instanceof ApiError ? error.code : undefined;
  const text = (code && Object.hasOwn(CODE_TEXT, code) && CODE_TEXT[code]) || error.message;
  if (!(error instanceof ApiError) || error.retryAfter === undefined) return text;
  return `${/[.!?]$/.test(text) ? text : `${text}.`} ${waitText(error.retryAfter)}`;
};

/** The description of a page that did not load: nothing changed, what the API answered, why, and how long to wait. */
export const failure = (error: unknown) =>
  `Nothing was changed. ${error instanceof ApiError ? `The API answered ${error.status}: ` : ""}${errorText(error)}`;
