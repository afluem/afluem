import type { OAuthConsentAnswer } from "../api/index.ts";

/** The console page where a person allows or denies an OAuth client; /oauth/authorize sends the browser here. */
export const CONSENT_PATH = "/authorize" as const;

const RETURN_KEY = "afluem.return";

export type ConsentRequest = Omit<OAuthConsentAnswer, "allow">;

export type ConsentSearch = { error: string } | { request: ConsentRequest } | { missing: true };

const text = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);

/** The authorization request /oauth/authorize checked and passed on, or the error it found. */
export function parseConsentSearch(raw: Record<string, unknown>): ConsentSearch {
  const error = text(raw.error);
  if (error) return { error };
  const clientId = text(raw.client_id);
  const redirectUri = text(raw.redirect_uri);
  const challenge = text(raw.code_challenge);
  if (!clientId || !redirectUri || !challenge || raw.code_challenge_method !== "S256")
    return { missing: true };
  const optional = Object.fromEntries(
    (["scope", "resource", "state"] as const).flatMap((k) => {
      const v = text(raw[k]);
      return v ? [[k, v]] : [];
    }),
  );
  return {
    request: {
      client_id: clientId,
      redirect_uri: redirectUri,
      code_challenge: challenge,
      code_challenge_method: "S256",
      ...optional,
    },
  };
}

/** Where the browser returns, shown before it is sent there: the host, or the scheme of an app. */
export function returnsTo(redirectUri: string): string {
  try {
    const u = new URL(redirectUri);
    return u.host || `${u.protocol}//`;
  } catch {
    return redirectUri;
  }
}

/** Keeps the consent page to come back to after Log in, for this tab only. */
export function rememberReturn(href: string, storage: Storage = sessionStorage) {
  if (href.startsWith(`${CONSENT_PATH}?`)) storage.setItem(RETURN_KEY, href);
}

/** The consent page kept before Log in, once; anything else kept there is dropped. */
export function takeReturn(storage: Storage = sessionStorage): string | undefined {
  const href = storage.getItem(RETURN_KEY);
  storage.removeItem(RETURN_KEY);
  return href?.startsWith(`${CONSENT_PATH}?`) ? href : undefined;
}
