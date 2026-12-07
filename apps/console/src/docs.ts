/** The documentation this instance serves under /docs/, built from docs/ into the binary. */
export const DOCS_BASE = "/docs";

const doc = (page: string, anchor?: string) =>
  `${DOCS_BASE}/${page ? `${page}/` : ""}${anchor ? `#${anchor}` : ""}`;

/** The pages and sections of the documentation the console links to. */
export const DOCS = {
  home: doc(""),
  quickstart: doc("quickstart"),
  sendEmail: doc("guides/send-email"),
  smtp: doc("guides/smtp"),
  mcp: doc("quickstart", "connect-a-coding-agent"),
  configuration: doc("self-hosting/configuration"),
  amazonEc2: doc("self-hosting/amazon-ec2"),
  apiReference: doc("api-reference"),
  errors: doc("guides/errors"),
  compatibility: doc("guides/compatibility"),
  migrateFromResend: doc("guides/migrate-from-resend"),
  migrateFromPostmark: doc("guides/migrate-from-postmark"),
  migrateFromSendgrid: doc("guides/migrate-from-sendgrid"),
  migrateFromMailgun: doc("guides/migrate-from-mailgun"),
  tracking: doc("guides/tracking"),
  console: doc("console"),
  setUpSending: doc("console/overview", "set-up-sending"),
  setupToFix: doc("console/overview", "setup-to-fix"),
  domainRecords: doc("console/domains", "records"),
  spfRecord: doc("console/settings/instance", "spf-record"),
  createKey: doc("console/settings/api-keys", "create-a-key"),
} as const;

/** The docs page of each console page, by the page id of the sidebar or of Settings. */
export const PAGE_DOCS: Record<string, string> = {
  overview: doc("console/overview"),
  messages: doc("console/messages"),
  queues: doc("console/queues"),
  metrics: doc("console/metrics"),
  dmarc: doc("console/dmarc"),
  "tls-reports": doc("console/tls-reports"),
  reports: doc("console/reports"),
  domains: doc("console/domains"),
  ips: doc("console/ips"),
  suppressions: doc("console/suppressions"),
  webhooks: doc("console/webhooks"),
  developers: doc("console/developers"),
  instance: doc("console/settings/instance"),
  "sending-limits": doc("console/settings/sending-limits"),
  providers: doc("console/settings/providers"),
  "api-keys": doc("console/settings/api-keys"),
  mcp: doc("console/settings/mcp"),
  "sign-up": doc("console/settings/sign-up"),
};

/** The docs of a console page; a page without its own falls back to the console's. */
export const docsOf = (page: string) => PAGE_DOCS[page] ?? DOCS.console;

/** A docs link as the footer prints it: /docs/console/overview. */
export const docsLabel = (href: string) => href.replace(/\/(#.*)?$/, "");
