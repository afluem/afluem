import { ApiError } from "../errors.ts";
import type {
  GetOAuthConsentQuery,
  OAuthConsent,
  OAuthConsentAnswer,
  OAuthRedirect,
} from "../types.ts";

/** The clients the mock knows, as dynamic registration will add them. */
export const OAUTH_CLIENTS = [
  {
    id: "cli_claude_code",
    name: "Claude Code",
    redirect_uris: ["http://127.0.0.1:53682/callback"],
  },
  {
    id: "cli_cursor",
    name: "Cursor",
    redirect_uris: ["cursor://anysphere.cursor-mcp/oauth/callback"],
  },
];

const ISSUER = "http://localhost:8080";

function registered(clientId: string, redirectUri: string) {
  const client = OAUTH_CLIENTS.find((c) => c.id === clientId);
  if (!client) throw new ApiError(400, "this client is not registered with the instance");
  if (!client.redirect_uris.includes(redirectUri))
    throw new ApiError(400, "this redirect URI is not registered for the client");
  return client;
}

export function getOAuthConsent(query: GetOAuthConsentQuery): OAuthConsent {
  const client = registered(query.client_id, query.redirect_uri);
  return {
    client_id: client.id,
    client_name: client.name,
    redirect_uri: query.redirect_uri,
    scope: "mcp",
  };
}

export function answerOAuthConsent(answer: OAuthConsentAnswer): OAuthRedirect {
  registered(answer.client_id, answer.redirect_uri);
  const url = new URL(answer.redirect_uri);
  if (answer.allow) url.searchParams.set("code", "mock-code");
  else {
    url.searchParams.set("error", "access_denied");
    url.searchParams.set("error_description", "the person denied access");
  }
  if (answer.state) url.searchParams.set("state", answer.state);
  url.searchParams.set("iss", ISSUER);
  return { redirect_to: url.toString() };
}
