import { mockApi } from "./mock/index.ts";
import type { Api } from "./types.ts";

export { ApiError } from "./errors.ts";
export { createHttpApi } from "./http.ts";
export { currentScenario, SCENARIOS, type Scenario } from "./scenario.ts";
export * from "./types.ts";

export const api: Api = mockApi;
