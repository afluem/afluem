import { runtimeConfig } from "../runtime.ts";
import { createHttpApi } from "./http.ts";
import { mockApi } from "./mock/index.ts";
import { currentScenario } from "./scenario.ts";
import type { Api } from "./types.ts";

export { ApiError } from "./errors.ts";
export { createHttpApi } from "./http.ts";
export { currentScenario, SCENARIOS, type Scenario } from "./scenario.ts";
export * from "./types.ts";

export type ApiSource = "server" | "mock";

export function apiSource(
  search = window.location.search,
  configured = runtimeConfig().api,
  dev = import.meta.env.DEV,
): ApiSource {
  if (!dev) return configured === "mock" ? "mock" : "server";
  if (currentScenario(search)) return "mock";
  const asked = new URLSearchParams(search).get("api");
  return asked === "server" ? "server" : "mock";
}

export function createApi(source: ApiSource, server: Api = createHttpApi()): Api {
  return source === "mock" ? mockApi : server;
}

export const api: Api = createApi(apiSource());
