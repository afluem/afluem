import { DOCS } from "../docs.ts";

/** A provider API the instance also serves, so code written for it only changes its base URL and key. */
export interface CompatProvider {
  name: string;
  label: string;
  /** The variable the provider's SDKs read the base URL from. */
  env: string;
  guide: string;
}

/** The providers under /compat/, in the order the server registers them. */
export const COMPAT_PROVIDERS: CompatProvider[] = [
  { name: "resend", label: "Resend", env: "RESEND_BASE_URL", guide: DOCS.migrateFromResend },
  { name: "postmark", label: "Postmark", env: "requestHost", guide: DOCS.migrateFromPostmark },
  { name: "sendgrid", label: "SendGrid", env: "baseUrl", guide: DOCS.migrateFromSendgrid },
  { name: "mailgun", label: "Mailgun", env: "url", guide: DOCS.migrateFromMailgun },
];

export const compatUrl = (origin: string, name: string) =>
  `${origin.replace(/\/$/, "")}/compat/${name}`;
