import createClient from "openapi-fetch";
import type { components, paths } from "./schema.d.ts";

export type { components, paths };
export type Health = components["schemas"]["Health"];
export type Problem = components["schemas"]["Problem"];

/**
 * A typed client for the Afluem API, generated from api/openapi.yaml. It
 * calls the global fetch at request time, so tests can replace it.
 */
export function createAfluemClient(baseUrl = "") {
  return createClient<paths>({ baseUrl, fetch: (request) => globalThis.fetch(request) });
}

export type AfluemClient = ReturnType<typeof createAfluemClient>;
