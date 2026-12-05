import type { ApiKeyPermission, Domain } from "../api/index.ts";

export type SnippetId = "api" | "smtp" | "mcp";

export interface Snippet {
  id: SnippetId;
  label: string;
  title: string;
  code: string;
}

export interface SnippetInput {
  /** The console's origin, where the API and /mcp answer. */
  origin: string;
  /** The instance's hostname, the SMTP host; the origin's host when unknown. */
  hostname?: string;
  domains: Domain[];
  /** The signed-in user's address, the recipient of the first email. */
  to?: string;
  permission: ApiKeyPermission;
}

const SENDING = new Set<Domain["status"]>(["verified", "attention"]);

/** A From address on the instance's best domain: a verified one, then one that sends, then any. */
export function fromAddress(domains: Domain[]): string {
  const domain =
    domains.find((d) => d.status === "verified") ??
    domains.find((d) => SENDING.has(d.status)) ??
    domains[0];
  return `hello@${domain?.name ?? "example.com"}`;
}

/**
 * The ways to use a new key, with the key itself left in $AFLUEM_API_KEY so a copied command
 * carries no secret; MCP only for a key with full access.
 */
export function keySnippets(input: SnippetInput): Snippet[] {
  const from = fromAddress(input.domains);
  const to = input.to ?? "you@example.org";
  const host = input.hostname || new URL(input.origin).hostname;
  const body = [
    "{",
    `    "from": ${JSON.stringify(from)},`,
    `    "to": [${JSON.stringify(to)}],`,
    '    "subject": "Hello from Afluem",',
    '    "text": "It works."',
    "  }",
  ].join("\n");
  const snippets: Snippet[] = [
    {
      id: "api",
      label: "API",
      title: "POST /v1/emails",
      code: [
        `curl ${input.origin}/v1/emails \\`,
        `  -H "Authorization: Bearer $AFLUEM_API_KEY" \\`,
        `  -H "Content-Type: application/json" \\`,
        `  -d '${body}'`,
      ].join("\n"),
    },
    {
      id: "smtp",
      label: "SMTP",
      title: "SMTP submission",
      code: [
        `Host      ${host}`,
        "Port      587",
        "Security  STARTTLS",
        "Username  afluem",
        "Password  $AFLUEM_API_KEY",
      ].join("\n"),
    },
  ];
  if (input.permission === "full_access") {
    snippets.push({
      id: "mcp",
      label: "MCP",
      title: "Claude Code",
      code: [
        "claude mcp add --transport http afluem \\",
        `  ${input.origin}/mcp \\`,
        `  --header "Authorization: Bearer $AFLUEM_API_KEY"`,
      ].join("\n"),
    });
  }
  return snippets;
}
