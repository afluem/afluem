import type { ApiRequest } from "@afluem/react";
import { stringifySearch } from "../search.ts";

/** A path of the API with its query, as the console sends it: "/v1/messages?window=24h&status=deferred". */
export const apiPath = (path: string, query: Record<string, unknown> = {}) =>
  `${path}${stringifySearch(query)}`;

/** A segment of a path, encoded as the API client encodes path parameters. */
export const segment = (value: string) => encodeURIComponent(value);

export const read = (path: string, query?: Record<string, unknown>): ApiRequest => ({
  method: "GET",
  path: apiPath(path, query),
});

export const write = (method: Exclude<ApiRequest["method"], "GET">, path: string): ApiRequest => ({
  method,
  path,
});
