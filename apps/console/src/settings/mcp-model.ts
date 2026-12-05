import { MCP_SETTINGS_PATH } from "./settings-model.ts";

export type McpClientId = "claude-code" | "claude" | "cursor" | "vscode" | "other";

export interface McpStep {
  title: string;
  detail: string;
  code?: { title: string; code: string };
}

export interface McpClientGuide {
  id: McpClientId;
  label: string;
  steps: McpStep[];
}

const SIGN_IN = "Sign in to this instance in the browser that opens and allow access.";

/** The MCP server of the instance the console runs on. */
export const mcpUrl = (origin: string) => `${origin.replace(/\/$/, "")}/mcp`;

/** How each client adds the server and signs in over OAuth; no key or token is ever pasted. */
export function mcpGuides(url: string): McpClientGuide[] {
  return [
    {
      id: "claude-code",
      label: "Claude Code",
      steps: [
        {
          title: "Add the server",
          detail: "Run it in a terminal.",
          code: { title: "Terminal", code: `claude mcp add --transport http afluem ${url}` },
        },
        {
          title: "Sign in",
          detail: `In Claude Code, run /mcp, pick afluem and choose Authenticate. ${SIGN_IN}`,
        },
      ],
    },
    {
      id: "claude",
      label: "Claude",
      steps: [
        {
          title: "Add a custom connector",
          detail:
            "In Settings > Connectors, choose Add custom connector, name it Afluem and paste the URL.",
          code: { title: "Remote MCP server URL", code: url },
        },
        {
          title: "Connect",
          detail: `Choose Connect. ${SIGN_IN} Claude connects from Anthropic's servers, so the URL must be reachable from the internet.`,
        },
      ],
    },
    {
      id: "cursor",
      label: "Cursor",
      steps: [
        {
          title: "Add the server",
          detail: "Add it to the global configuration, or to .cursor/mcp.json in a project.",
          code: {
            title: "~/.cursor/mcp.json",
            code: JSON.stringify({ mcpServers: { afluem: { url } } }, null, 2),
          },
        },
        { title: "Sign in", detail: `In Cursor Settings > MCP, connect afluem. ${SIGN_IN}` },
      ],
    },
    {
      id: "vscode",
      label: "VS Code",
      steps: [
        {
          title: "Add the server",
          detail: "Add it to the workspace.",
          code: {
            title: ".vscode/mcp.json",
            code: JSON.stringify({ servers: { afluem: { type: "http", url } } }, null, 2),
          },
        },
        { title: "Sign in", detail: `Choose Start above afluem in mcp.json. ${SIGN_IN}` },
      ],
    },
    {
      id: "other",
      label: "Other",
      steps: [
        {
          title: "Add the URL",
          detail:
            "A client that speaks Streamable HTTP and OAuth 2.1 with dynamic client registration needs only the URL.",
          code: { title: "MCP server URL", code: url },
        },
        { title: "Sign in", detail: SIGN_IN },
      ],
    },
  ];
}

/** Prompts that read the instance, to test a new connection. */
export const TEST_PROMPTS = [
  "List the sending domains of my Afluem instance and the status of each.",
  "What waits in the delivery queue now, by mailbox provider?",
  "Show the delivery stats of the last 24 hours by provider.",
];

const IDS: McpClientId[] = ["claude-code", "claude", "cursor", "vscode", "other"];

export interface McpSearch {
  client?: McpClientId;
  page?: number;
}

export function parseMcpSearch(raw: Record<string, unknown>): McpSearch {
  const id = IDS.find((c) => c === raw.client && c !== "claude-code");
  const page = Number(raw.page);
  return {
    ...(id ? { client: id } : {}),
    ...(Number.isInteger(page) && page > 1 ? { page } : {}),
  };
}

export const mcpClientHref = (client: McpClientId, scenario?: string) => {
  const query = new URLSearchParams();
  if (client !== "claude-code") query.set("client", client);
  if (scenario) query.set("scenario", scenario);
  const text = query.toString();
  return text ? `${MCP_SETTINGS_PATH}?${text}` : MCP_SETTINGS_PATH;
};
