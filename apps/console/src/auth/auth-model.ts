export const LOGIN_PATH = "/login" as const;
export const SIGNUP_PATH = "/signup" as const;

export const PROVIDER_LABEL = { github: "GitHub", google: "Google" } as const;

export const isAuthPath = (path: string) => path === LOGIN_PATH || path === SIGNUP_PATH;
