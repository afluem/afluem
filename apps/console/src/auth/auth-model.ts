export const LOGIN_PATH = "/login" as const;
export const SIGNUP_PATH = "/signup" as const;

export const PROVIDER_LABEL = { github: "GitHub", google: "Google" } as const;

export const isAuthPath = (path: string) => path === LOGIN_PATH || path === SIGNUP_PATH;

/** What Log in says when a sign-in with GitHub or Google comes back with an error. */
export const OAUTH_ERROR: Record<string, string> = {
  oauth_failed: "The sign-in with the provider did not finish. Try again.",
  no_verified_email:
    "The provider has no verified email for your account. Verify one there and try again.",
  signup_closed: "Your email's domain cannot sign up on this instance. Ask its admin to allow it.",
};

export const parseAuthSearch = (search: Record<string, unknown>): { error?: string } =>
  typeof search.error === "string" ? { error: search.error } : {};
