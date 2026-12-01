interface RuntimeConfig {
  version: string;
  publicUrl: string;
  api?: "server" | "mock";
}

declare global {
  interface Window {
    __AFLUEM__?: RuntimeConfig;
  }
}

/** The values the server writes to /config.js, read at runtime, not at build time. */
export function runtimeConfig(): RuntimeConfig {
  return window.__AFLUEM__ ?? { version: "dev", publicUrl: window.location.origin };
}
