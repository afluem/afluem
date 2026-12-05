/** The documentation this instance serves under /docs/, built from docs/ into the binary. */
const DOCS_BASE = "/docs";

/** The pages and sections of the documentation the console links to. */
export const DOCS = {
  home: `${DOCS_BASE}/`,
  quickstart: `${DOCS_BASE}/quickstart/`,
  sendEmail: `${DOCS_BASE}/quickstart/#send-an-email`,
  smtp: `${DOCS_BASE}/quickstart/#take-mail-over-smtp`,
  mcp: `${DOCS_BASE}/quickstart/#connect-a-coding-agent`,
  configuration: `${DOCS_BASE}/self-hosting/configuration/`,
  amazonEc2: `${DOCS_BASE}/self-hosting/amazon-ec2/`,
  apiReference: `${DOCS_BASE}/api-reference/`,
} as const;
