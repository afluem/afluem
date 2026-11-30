import { QueryClient, queryOptions } from "@tanstack/react-query";
import { api } from "./api.ts";

/** The API answered with an error status. */
export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

/** One client for the app and its tests, so both retry the same way. */
export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: (failures, error) => !(error instanceof ApiError) && failures < 1,
        retryDelay: 500,
      },
    },
  });
}

export const healthQuery = queryOptions({
  queryKey: ["health"],
  queryFn: async () => {
    const { data, error, response } = await api.GET("/v1/health");
    if (data) return data;
    const detail =
      typeof error === "object" && error !== null ? (error.detail ?? error.title) : undefined;
    throw new ApiError(response.status, detail || response.statusText || "Request failed");
  },
});
