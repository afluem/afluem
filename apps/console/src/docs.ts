/** Where the documentation lives until the docs site is published: the Mintlify sources in the repository. */
const DOCS_BASE = "https://github.com/afluem/afluem/blob/main/docs";

/** The pages and sections of the documentation the console links to. */
export const DOCS = {
  home: `${DOCS_BASE}/index.mdx`,
  quickstart: `${DOCS_BASE}/quickstart.mdx`,
  sendEmail: `${DOCS_BASE}/quickstart.mdx#send-an-email`,
  smtp: `${DOCS_BASE}/quickstart.mdx#take-mail-over-smtp`,
  mcp: `${DOCS_BASE}/quickstart.mdx#connect-a-coding-agent`,
  configuration: `${DOCS_BASE}/self-hosting/configuration.mdx`,
  amazonEc2: `${DOCS_BASE}/self-hosting/amazon-ec2.mdx`,
  apiReference: `${DOCS_BASE}/api-reference/openapi.yaml`,
} as const;
